package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
)

type Profile struct {
	DisplayName        string `json:"display_name"`
	UserID             string `json:"user_id"`
	Username           string `json:"username"`
	UsernameNormalized string `json:"username_normalized"`
}

type profileRequest struct {
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
}

func normalizeUsername(username string) (string, error) {
	trimmed := strings.TrimSpace(username)
	if len(trimmed) < 3 || len(trimmed) > 32 {
		return "", errors.New("username length must be between 3 and 32")
	}

	normalized := strings.ToLower(trimmed)
	for _, character := range normalized {
		if (character >= 'a' && character <= 'z') ||
			(character >= '0' && character <= '9') ||
			character == '_' {
			continue
		}
		return "", errors.New("username may contain only ASCII letters, digits, and underscores")
	}

	return normalized, nil
}

func (h *Handler) UpdateProfileHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := AuthenticatedUserID(r.Context())
	if !ok {
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()

	var request profileRequest
	if err := decoder.Decode(&request); err != nil {
		http.Error(w, "invalid request payload", http.StatusBadRequest)
		return
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		http.Error(w, "invalid request payload", http.StatusBadRequest)
		return
	}

	usernameNormalized, err := normalizeUsername(request.Username)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	displayName := strings.TrimSpace(request.DisplayName)
	if len([]rune(displayName)) > 80 {
		http.Error(w, "display name must be 80 characters or fewer", http.StatusBadRequest)
		return
	}

	if h.db == nil {
		http.Error(w, "profile storage is unavailable", http.StatusInternalServerError)
		return
	}

	row := h.db.QueryRowContext(
		r.Context(),
		`INSERT INTO profiles (
			user_id,
			username,
			username_normalized,
			display_name
			) VALUES ($1, $2, $3, $4)
			ON CONFLICT (user_id) DO UPDATE
			SET
				username = EXCLUDED.username,
				username_normalized = EXCLUDED.username_normalized,
				display_name = EXCLUDED.display_name,
				updated_at = NOW()
			RETURNING
				user_id,
				username,
				username_normalized,
				display_name
		`,
		userID, strings.TrimSpace(request.Username), usernameNormalized, displayName,
	)

	var profile Profile
	err = row.Scan(
		&profile.UserID,
		&profile.Username,
		&profile.UsernameNormalized,
		&profile.DisplayName,
	)
	if err != nil {
		var pgError *pgconn.PgError
		if errors.As(err, &pgError) && pgError.Code == "23505" {
			http.Error(w, "username is already taken", http.StatusConflict)
			return
		}
		http.Error(w, "could not update profile", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(profile); err != nil {
		return
	}
}

func (h *Handler) FindUsers(w http.ResponseWriter, r *http.Request) {
	username := r.URL.Query().Get("username")
	normalized, err := normalizeUsername(username)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	var profile Profile
	err = h.db.QueryRowContext(
		r.Context(),
		`SELECT user_id, username, username_normalized, display_name
		 FROM profiles
		 WHERE username_normalized = $1`,
		normalized,
	).Scan(
		&profile.UserID,
		&profile.Username,
		&profile.UsernameNormalized,
		&profile.DisplayName,
	)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "user not found", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, "could not find user", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(profile); err != nil {
		return
	}
}
