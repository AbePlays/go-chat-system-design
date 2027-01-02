package server

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
)

type directConversationRequest struct {
	UserID string `json:"user_id"`
}

type directConversationResponse struct {
	ConversationID string `json:"conversation_id"`
}

type conversationUser struct {
	UserID      string `json:"user_id"`
	Username    string `json:"username"`
	DisplayName string `json:"display_name"`
}

type conversationSummary struct {
	ConversationID string           `json:"conversation_id"`
	CreatedAt      time.Time        `json:"created_at"`
	OtherUser      conversationUser `json:"other_user"`
}

func (h *Handler) CreateDirectConversationHandler(w http.ResponseWriter, r *http.Request) {
	senderUserID, ok := AuthenticatedUserID(r.Context())
	if !ok {
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()

	var request directConversationRequest
	if err := decoder.Decode(&request); err != nil {
		http.Error(w, "invalid request payload", http.StatusBadRequest)
		return
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		http.Error(w, "invalid request payload", http.StatusBadRequest)
		return
	}

	targetUserID := strings.TrimSpace(request.UserID)
	if targetUserID == "" {
		http.Error(w, "user_id is required", http.StatusBadRequest)
		return
	}
	if targetUserID == senderUserID {
		http.Error(w, "cannot create a direct conversation with yourself", http.StatusBadRequest)
		return
	}
	if _, err := uuid.Parse(targetUserID); err != nil {
		http.Error(w, "invalid user_id", http.StatusBadRequest)
		return
	}
	if _, err := uuid.Parse(senderUserID); err != nil {
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	if h.db == nil {
		http.Error(w, "conversation storage is unavailable", http.StatusInternalServerError)
		return
	}

	tx, err := h.db.BeginTx(r.Context(), nil)
	if err != nil {
		http.Error(w, "could not create direct conversation", http.StatusInternalServerError)
		return
	}
	defer tx.Rollback()

	var targetExists bool
	if err := tx.QueryRowContext(
		r.Context(),
		`SELECT EXISTS (SELECT 1 FROM profiles WHERE user_id = $1)`,
		targetUserID,
	).Scan(&targetExists); err != nil {
		http.Error(w, "could not verify conversation members", http.StatusInternalServerError)
		return
	}
	if !targetExists {
		http.Error(w, "target user not found", http.StatusNotFound)
		return
	}

	var senderExists bool
	if err := tx.QueryRowContext(
		r.Context(),
		`SELECT EXISTS (SELECT 1 FROM profiles WHERE user_id = $1)`,
		senderUserID,
	).Scan(&senderExists); err != nil {
		http.Error(w, "could not verify conversation members", http.StatusInternalServerError)
		return
	}
	if !senderExists {
		http.Error(w, "profile not found", http.StatusNotFound)
		return
	}

	senderUUID, _ := uuid.Parse(senderUserID)
	targetUUID, _ := uuid.Parse(targetUserID)
	userLow := senderUserID
	userHigh := targetUserID
	if compareUUID(senderUUID, targetUUID) > 0 {
		userLow, userHigh = userHigh, userLow
	}

	var conversationID string
	err = tx.QueryRowContext(
		r.Context(),
		`SELECT dc.conversation_id
		 FROM direct_conversations dc
		 JOIN conversations c ON c.id = dc.conversation_id
		 WHERE c.type = 'direct' AND dc.user_low = $1 AND dc.user_high = $2`,
		userLow,
		userHigh,
	).Scan(&conversationID)
	if err != nil && err != sql.ErrNoRows {
		http.Error(w, "could not find direct conversation", http.StatusInternalServerError)
		return
	}

	if err == sql.ErrNoRows {
		err = tx.QueryRowContext(
			r.Context(),
			`INSERT INTO conversations (type, name, created_by)
			 VALUES ('direct', NULL, $1)
			 RETURNING id`,
			senderUserID,
		).Scan(&conversationID)
		if err != nil {
			http.Error(w, "could not create direct conversation", http.StatusInternalServerError)
			return
		}

		if _, err := tx.ExecContext(
			r.Context(),
			`INSERT INTO direct_conversations (conversation_id, user_low, user_high)
			 VALUES ($1, $2, $3)`,
			conversationID,
			userLow,
			userHigh,
		); err != nil {
			http.Error(w, "could not create direct conversation", http.StatusInternalServerError)
			return
		}
	}

	if _, err := tx.ExecContext(
		r.Context(),
		`INSERT INTO conversation_members (conversation_id, user_id)
		 VALUES ($1, $2), ($1, $3)
		 ON CONFLICT (conversation_id, user_id) DO UPDATE
		 SET left_at = NULL`,
		conversationID,
		senderUserID,
		targetUserID,
	); err != nil {
		http.Error(w, "could not add direct conversation members", http.StatusInternalServerError)
		return
	}

	if err := tx.Commit(); err != nil {
		http.Error(w, "could not create direct conversation", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(directConversationResponse{ConversationID: conversationID}); err != nil {
		return
	}
}

func compareUUID(left, right uuid.UUID) int {
	for index := range left {
		if left[index] < right[index] {
			return -1
		}
		if left[index] > right[index] {
			return 1
		}
	}
	return 0
}

func (h *Handler) GetConversations(w http.ResponseWriter, r *http.Request) {
	userID, ok := AuthenticatedUserID(r.Context())
	if !ok {
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	rows, err := h.db.QueryContext(r.Context(), `
		SELECT c.id, c.created_at, other.user_id, other.username, other.display_name
		FROM conversation_members current_member
		JOIN conversations c
			ON c.id = current_member.conversation_id AND c.type = 'direct'
		JOIN conversation_members other_member
			ON other_member.conversation_id = c.id
			AND other_member.left_at IS NULL
			AND other_member.user_id <> current_member.user_id
		JOIN profiles other ON other.user_id = other_member.user_id
		WHERE current_member.user_id = $1 AND current_member.left_at IS NULL
		ORDER BY c.created_at DESC, c.id DESC
	`, userID)
	if err != nil {
		http.Error(w, "could not load conversations", http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	items := make([]conversationSummary, 0)
	for rows.Next() {
		var item conversationSummary
		if err := rows.Scan(
			&item.ConversationID,
			&item.CreatedAt,
			&item.OtherUser.UserID,
			&item.OtherUser.Username,
			&item.OtherUser.DisplayName,
		); err != nil {
			http.Error(w, "could not load conversations", http.StatusInternalServerError)
			return
		}
		items = append(items, item)
	}

	if err := rows.Err(); err != nil {
		http.Error(w, "could not load conversations", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(items); err != nil {
		return
	}
}
