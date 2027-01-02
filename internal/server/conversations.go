package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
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

type sendMessageRequest struct {
	ClientMessageID string `json:"client_message_id"`
	Body            string `json:"body"`
}

type messageResponse struct {
	ID              string    `json:"id"`
	ConversationID  string    `json:"conversation_id"`
	SenderID        string    `json:"sender_id"`
	ClientMessageID string    `json:"client_message_id"`
	Body            string    `json:"body"`
	CreatedAt       time.Time `json:"created_at"`
}

type messageCursor struct {
	CreatedAt time.Time
	MessageID string
}

type messageHistoryRequest struct {
	Limit  int
	Before *messageCursor
}

func parseMessageHistoryRequest(r *http.Request) (messageHistoryRequest, error) {
	request := messageHistoryRequest{Limit: 50}

	if value := r.URL.Query().Get("limit"); value != "" {
		limit, err := strconv.Atoi(value)
		if err != nil || limit < 1 || limit > 100 {
			return messageHistoryRequest{}, errors.New("limit must be between 1 and 100")
		}
		request.Limit = limit
	}

	if value := r.URL.Query().Get("before"); value != "" {
		parts := strings.Split(value, ",")
		if len(parts) != 2 {
			return messageHistoryRequest{}, errors.New("before must use <RFC3339 timestamp>,<message UUID>")
		}
		createdAt, err := time.Parse(time.RFC3339Nano, parts[0])
		if err != nil {
			return messageHistoryRequest{}, errors.New("before has an invalid timestamp")
		}
		messageID := strings.TrimSpace(parts[1])
		if _, err := uuid.Parse(messageID); err != nil {
			return messageHistoryRequest{}, errors.New("before has an invalid message UUID")
		}
		request.Before = &messageCursor{CreatedAt: createdAt, MessageID: messageID}
	}

	return request, nil
}

func (h *Handler) SendMessage(w http.ResponseWriter, r *http.Request) {
	senderUserID, ok := AuthenticatedUserID(r.Context())
	if !ok {
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	if _, err := uuid.Parse(senderUserID); err != nil {
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	conversationID := r.PathValue("id")
	if _, err := uuid.Parse(conversationID); err != nil {
		http.Error(w, "invalid conversation_id", http.StatusBadRequest)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()

	var request sendMessageRequest
	if err := decoder.Decode(&request); err != nil {
		http.Error(w, "invalid request payload", http.StatusBadRequest)
		return
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		http.Error(w, "invalid request payload", http.StatusBadRequest)
		return
	}

	if _, err := uuid.Parse(request.ClientMessageID); err != nil {
		http.Error(w, "invalid client_message_id", http.StatusBadRequest)
		return
	}

	body := strings.TrimSpace(request.Body)
	bodyLength := len([]rune(body))
	if bodyLength < 1 || bodyLength > 4000 {
		http.Error(w, "message body must be between 1 and 4000 characters", http.StatusBadRequest)
		return
	}

	if h.db == nil {
		http.Error(w, "message storage is unavailable", http.StatusInternalServerError)
		return
	}

	tx, err := h.db.BeginTx(r.Context(), nil)
	if err != nil {
		http.Error(w, "could not send message", http.StatusInternalServerError)
		return
	}
	defer tx.Rollback()

	var activeMember bool
	if err := tx.QueryRowContext(
		r.Context(),
		`SELECT EXISTS (
			SELECT 1
			FROM conversation_members
			WHERE conversation_id = $1 AND user_id = $2 AND left_at IS NULL
		)`,
		conversationID,
		senderUserID,
	).Scan(&activeMember); err != nil {
		http.Error(w, "could not verify conversation membership", http.StatusInternalServerError)
		return
	}
	if !activeMember {
		http.Error(w, "you are not an active member of this conversation", http.StatusForbidden)
		return
	}

	var message messageResponse
	status := http.StatusCreated
	err = tx.QueryRowContext(
		r.Context(),
		`INSERT INTO messages (
			conversation_id,
			sender_id,
			client_message_id,
			body
		) VALUES ($1, $2, $3, $4)
		ON CONFLICT (sender_id, client_message_id) DO NOTHING
		RETURNING id, conversation_id, sender_id, client_message_id, body, created_at`,
		conversationID,
		senderUserID,
		request.ClientMessageID,
		body,
	).Scan(
		&message.ID,
		&message.ConversationID,
		&message.SenderID,
		&message.ClientMessageID,
		&message.Body,
		&message.CreatedAt,
	)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "could not send message", http.StatusInternalServerError)
		return
	}

	if errors.Is(err, sql.ErrNoRows) {
		status = http.StatusOK
		err = tx.QueryRowContext(
			r.Context(),
			`SELECT id, conversation_id, sender_id, client_message_id, body, created_at
			 FROM messages
			 WHERE sender_id = $1 AND client_message_id = $2`,
			senderUserID,
			request.ClientMessageID,
		).Scan(
			&message.ID,
			&message.ConversationID,
			&message.SenderID,
			&message.ClientMessageID,
			&message.Body,
			&message.CreatedAt,
		)
		if err != nil {
			http.Error(w, "could not resolve message retry", http.StatusInternalServerError)
			return
		}
		if message.ConversationID != conversationID || message.Body != body {
			http.Error(w, "client_message_id was already used with different message data", http.StatusConflict)
			return
		}
	}

	if err := tx.Commit(); err != nil {
		http.Error(w, "could not send message", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(message); err != nil {
		return
	}
}

func (h *Handler) GetMessages(w http.ResponseWriter, r *http.Request) {
	userID, ok := AuthenticatedUserID(r.Context())
	if !ok {
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}
	historyRequest, err := parseMessageHistoryRequest(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if _, err := uuid.Parse(userID); err != nil {
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	conversationID := r.PathValue("id")
	if _, err := uuid.Parse(conversationID); err != nil {
		http.Error(w, "invalid conversation_id", http.StatusBadRequest)
		return
	}
	if h.db == nil {
		http.Error(w, "message storage is unavailable", http.StatusInternalServerError)
		return
	}

	var activeMember bool
	if err := h.db.QueryRowContext(
		r.Context(),
		`SELECT EXISTS (
			SELECT 1
			FROM conversation_members
			WHERE conversation_id = $1 AND user_id = $2 AND left_at IS NULL
		)`,
		conversationID,
		userID,
	).Scan(&activeMember); err != nil {
		http.Error(w, "could not verify conversation membership", http.StatusInternalServerError)
		return
	}
	if !activeMember {
		http.Error(w, "you are not an active member of this conversation", http.StatusForbidden)
		return
	}

	var rows *sql.Rows
	if historyRequest.Before == nil {
		rows, err = h.db.QueryContext(
			r.Context(),
			`SELECT id, conversation_id, sender_id, client_message_id, body, created_at
			 FROM messages
			 WHERE conversation_id = $1
			 ORDER BY created_at DESC, id DESC
			 LIMIT $2`,
			conversationID,
			historyRequest.Limit,
		)
	} else {
		rows, err = h.db.QueryContext(
			r.Context(),
			`SELECT id, conversation_id, sender_id, client_message_id, body, created_at
			 FROM messages
			 WHERE conversation_id = $1
			   AND (created_at, id) < ($2, $3)
			 ORDER BY created_at DESC, id DESC
			 LIMIT $4`,
			conversationID,
			historyRequest.Before.CreatedAt,
			historyRequest.Before.MessageID,
			historyRequest.Limit,
		)
	}
	if err != nil {
		http.Error(w, "could not load messages", http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	messages := make([]messageResponse, 0)
	for rows.Next() {
		var message messageResponse
		if err := rows.Scan(
			&message.ID,
			&message.ConversationID,
			&message.SenderID,
			&message.ClientMessageID,
			&message.Body,
			&message.CreatedAt,
		); err != nil {
			http.Error(w, "could not load messages", http.StatusInternalServerError)
			return
		}
		messages = append(messages, message)
	}
	if err := rows.Err(); err != nil {
		http.Error(w, "could not load messages", http.StatusInternalServerError)
		return
	}

	for left, right := 0, len(messages)-1; left < right; left, right = left+1, right-1 {
		messages[left], messages[right] = messages[right], messages[left]
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(messages); err != nil {
		return
	}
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
