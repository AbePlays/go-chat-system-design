package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

type Profile struct {
	DisplayName        string
	UserID             string
	Username           string
	UsernameNormalized string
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

	_ = userID
	_ = usernameNormalized
	_ = displayName
	http.Error(w, "profile updates are not implemented", http.StatusNotImplemented)
}
