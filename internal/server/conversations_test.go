package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
)

func TestCreateDirectConversationHandlerValidation(t *testing.T) {
	handler := &Handler{}

	tests := []struct {
		name       string
		body       string
		target     string
		wantStatus int
	}{
		{name: "malformed JSON", body: `{`, wantStatus: http.StatusBadRequest},
		{name: "unknown field", body: `{"recipient":"user-456"}`, wantStatus: http.StatusBadRequest},
		{name: "missing user ID", body: `{"user_id":" "}`, wantStatus: http.StatusBadRequest},
		{name: "self chat", body: `{"user_id":"00000000-0000-0000-0000-000000000123"}`, wantStatus: http.StatusBadRequest},
		{name: "invalid target UUID", body: `{"user_id":"not-a-uuid"}`, wantStatus: http.StatusBadRequest},
		{name: "valid payload reaches storage", body: `{"user_id":"00000000-0000-0000-0000-000000000456"}`, wantStatus: http.StatusInternalServerError},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/conversations/direct", strings.NewReader(test.body))
			request = request.WithContext(context.WithValue(request.Context(), userIDContextKey{}, "00000000-0000-0000-0000-000000000123"))
			recorder := httptest.NewRecorder()

			handler.CreateDirectConversationHandler(recorder, request)

			if recorder.Code != test.wantStatus {
				t.Fatalf("status = %d, want %d; body: %s", recorder.Code, test.wantStatus, recorder.Body.String())
			}
		})
	}
}

func TestCreateDirectConversationHandlerRequiresUserContext(t *testing.T) {
	handler := &Handler{}
	request := httptest.NewRequest(http.MethodPost, "/conversations/direct", strings.NewReader(`{"user_id":"user-456"}`))
	recorder := httptest.NewRecorder()

	handler.CreateDirectConversationHandler(recorder, request)

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
	}
}

func TestCreateDirectConversationReopensExisting(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("create SQL mock: %v", err)
	}
	defer db.Close()

	sender := "00000000-0000-0000-0000-000000000123"
	target := "00000000-0000-0000-0000-000000000456"
	conversationID := "10000000-0000-0000-0000-000000000001"

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("SELECT EXISTS (SELECT 1 FROM profiles WHERE user_id = $1)")).WithArgs(target).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT EXISTS (SELECT 1 FROM profiles WHERE user_id = $1)")).WithArgs(sender).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT dc.conversation_id")).WithArgs(sender, target).
		WillReturnRows(sqlmock.NewRows([]string{"conversation_id"}).AddRow(conversationID))
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO conversation_members")).WithArgs(conversationID, sender, target).
		WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectCommit()

	handler := &Handler{db: db}
	request := httptest.NewRequest(http.MethodPost, "/conversations/direct", strings.NewReader(`{"user_id":"`+target+`"}`))
	request = request.WithContext(context.WithValue(request.Context(), userIDContextKey{}, sender))
	recorder := httptest.NewRecorder()
	handler.CreateDirectConversationHandler(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	var response directConversationResponse
	if err := json.NewDecoder(recorder.Body).Decode(&response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response.ConversationID != conversationID {
		t.Fatalf("conversation_id = %q, want %q", response.ConversationID, conversationID)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL expectations unmet: %v", err)
	}
}

func TestCreateDirectConversationCreatesNew(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("create SQL mock: %v", err)
	}
	defer db.Close()

	sender := "00000000-0000-0000-0000-000000000123"
	target := "00000000-0000-0000-0000-000000000456"
	conversationID := "10000000-0000-0000-0000-000000000001"

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("SELECT EXISTS (SELECT 1 FROM profiles WHERE user_id = $1)")).WithArgs(target).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT EXISTS (SELECT 1 FROM profiles WHERE user_id = $1)")).WithArgs(sender).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT dc.conversation_id")).WithArgs(sender, target).
		WillReturnError(sql.ErrNoRows)
	mock.ExpectQuery(regexp.QuoteMeta("INSERT INTO conversations")).WithArgs(sender).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(conversationID))
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO direct_conversations")).WithArgs(conversationID, sender, target).
		WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(regexp.QuoteMeta("INSERT INTO conversation_members")).WithArgs(conversationID, sender, target).
		WillReturnResult(sqlmock.NewResult(0, 2))
	mock.ExpectCommit()

	handler := &Handler{db: db}
	request := httptest.NewRequest(http.MethodPost, "/conversations/direct", strings.NewReader(`{"user_id":"`+target+`"}`))
	request = request.WithContext(context.WithValue(request.Context(), userIDContextKey{}, sender))
	recorder := httptest.NewRecorder()
	handler.CreateDirectConversationHandler(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL expectations unmet: %v", err)
	}
}

func TestCreateDirectConversationTargetMissing(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("create SQL mock: %v", err)
	}
	defer db.Close()

	sender := "00000000-0000-0000-0000-000000000123"
	target := "00000000-0000-0000-0000-000000000456"
	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("SELECT EXISTS (SELECT 1 FROM profiles WHERE user_id = $1)")).WithArgs(target).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectRollback()

	handler := &Handler{db: db}
	request := httptest.NewRequest(http.MethodPost, "/conversations/direct", strings.NewReader(`{"user_id":"`+target+`"}`))
	request = request.WithContext(context.WithValue(request.Context(), userIDContextKey{}, sender))
	recorder := httptest.NewRecorder()
	handler.CreateDirectConversationHandler(recorder, request)

	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d; body: %s", recorder.Code, http.StatusNotFound, recorder.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL expectations unmet: %v", err)
	}
}

func TestGetConversationsReturnsConversationAndOtherUser(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("create SQL mock: %v", err)
	}
	defer db.Close()

	currentUserID := "00000000-0000-0000-0000-000000000123"
	conversationID := "10000000-0000-0000-0000-000000000001"
	otherUserID := "00000000-0000-0000-0000-000000000456"
	createdAt := time.Date(2027, time.January, 2, 13, 0, 0, 0, time.UTC)

	mock.ExpectQuery(regexp.QuoteMeta("SELECT c.id, c.created_at, other.user_id, other.username, other.display_name")).
		WithArgs(currentUserID).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "created_at", "user_id", "username", "display_name",
		}).AddRow(conversationID, createdAt, otherUserID, "bob_2", "Bob"))

	handler := &Handler{db: db}
	request := httptest.NewRequest(http.MethodGet, "/conversations", nil)
	request = request.WithContext(context.WithValue(request.Context(), userIDContextKey{}, currentUserID))
	recorder := httptest.NewRecorder()

	handler.GetConversations(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	if contentType := recorder.Header().Get("Content-Type"); contentType != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", contentType)
	}

	var conversations []conversationSummary
	if err := json.NewDecoder(recorder.Body).Decode(&conversations); err != nil {
		t.Fatalf("decode conversations: %v", err)
	}
	if len(conversations) != 1 {
		t.Fatalf("conversation count = %d, want 1", len(conversations))
	}
	got := conversations[0]
	if got.ConversationID != conversationID || !got.CreatedAt.Equal(createdAt) {
		t.Fatalf("unexpected conversation fields: %+v", got)
	}
	if got.OtherUser.UserID != otherUserID || got.OtherUser.Username != "bob_2" || got.OtherUser.DisplayName != "Bob" {
		t.Fatalf("unexpected other user: %+v", got.OtherUser)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL expectations unmet: %v", err)
	}
}

func TestGetConversationsReturnsEmptyArrayWhenNoneExist(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("create SQL mock: %v", err)
	}
	defer db.Close()

	currentUserID := "00000000-0000-0000-0000-000000000123"
	mock.ExpectQuery(regexp.QuoteMeta("SELECT c.id, c.created_at, other.user_id, other.username, other.display_name")).
		WithArgs(currentUserID).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "created_at", "user_id", "username", "display_name",
		}))

	handler := &Handler{db: db}
	request := httptest.NewRequest(http.MethodGet, "/conversations", nil)
	request = request.WithContext(context.WithValue(request.Context(), userIDContextKey{}, currentUserID))
	recorder := httptest.NewRecorder()

	handler.GetConversations(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	var conversations []conversationSummary
	if err := json.NewDecoder(recorder.Body).Decode(&conversations); err != nil {
		t.Fatalf("decode conversations: %v", err)
	}
	if conversations == nil || len(conversations) != 0 {
		t.Fatalf("conversations = %#v, want an empty array", conversations)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL expectations unmet: %v", err)
	}
}

func TestSendMessageValidation(t *testing.T) {
	senderUserID := "00000000-0000-0000-0000-000000000123"
	conversationID := "10000000-0000-0000-0000-000000000001"
	clientMessageID := "20000000-0000-0000-0000-000000000001"

	tests := []struct {
		name           string
		conversationID string
		body           string
		wantStatus     int
	}{
		{name: "invalid conversation UUID", conversationID: "not-a-uuid", body: `{"client_message_id":"` + clientMessageID + `","body":"hello"}`, wantStatus: http.StatusBadRequest},
		{name: "malformed JSON", conversationID: conversationID, body: `{`, wantStatus: http.StatusBadRequest},
		{name: "unknown field", conversationID: conversationID, body: `{"client_message_id":"` + clientMessageID + `","body":"hello","extra":true}`, wantStatus: http.StatusBadRequest},
		{name: "missing client ID", conversationID: conversationID, body: `{"body":"hello"}`, wantStatus: http.StatusBadRequest},
		{name: "invalid client UUID", conversationID: conversationID, body: `{"client_message_id":"bad","body":"hello"}`, wantStatus: http.StatusBadRequest},
		{name: "empty body", conversationID: conversationID, body: `{"client_message_id":"` + clientMessageID + `","body":"   "}`, wantStatus: http.StatusBadRequest},
		{name: "body too long", conversationID: conversationID, body: `{"client_message_id":"` + clientMessageID + `","body":"` + strings.Repeat("a", 4001) + `"}`, wantStatus: http.StatusBadRequest},
		{name: "valid payload reaches storage", conversationID: conversationID, body: `{"client_message_id":"` + clientMessageID + `","body":"hello"}`, wantStatus: http.StatusInternalServerError},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler := &Handler{}
			request := httptest.NewRequest(http.MethodPost, "/conversations/"+test.conversationID+"/messages", strings.NewReader(test.body))
			request.SetPathValue("id", test.conversationID)
			request = request.WithContext(context.WithValue(request.Context(), userIDContextKey{}, senderUserID))
			recorder := httptest.NewRecorder()

			handler.SendMessage(recorder, request)

			if recorder.Code != test.wantStatus {
				t.Fatalf("status = %d, want %d; body: %s", recorder.Code, test.wantStatus, recorder.Body.String())
			}
		})
	}
}

func TestSendMessageRequiresUserContext(t *testing.T) {
	handler := &Handler{}
	request := httptest.NewRequest(http.MethodPost, "/conversations/10000000-0000-0000-0000-000000000001/messages", strings.NewReader(`{"client_message_id":"20000000-0000-0000-0000-000000000001","body":"hello"}`))
	request.SetPathValue("id", "10000000-0000-0000-0000-000000000001")
	recorder := httptest.NewRecorder()

	handler.SendMessage(recorder, request)

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
	}
}

func TestSendMessageNew(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("create SQL mock: %v", err)
	}
	defer db.Close()

	senderID := "00000000-0000-0000-0000-000000000123"
	conversationID := "10000000-0000-0000-0000-000000000001"
	clientMessageID := "20000000-0000-0000-0000-000000000001"
	messageID := "30000000-0000-0000-0000-000000000001"
	createdAt := time.Date(2027, time.January, 2, 20, 30, 0, 0, time.UTC)

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("SELECT EXISTS (")).WithArgs(conversationID, senderID).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectQuery(regexp.QuoteMeta("INSERT INTO messages")).WithArgs(
		conversationID, senderID, clientMessageID, "hello",
	).WillReturnRows(sqlmock.NewRows([]string{
		"id", "conversation_id", "sender_id", "client_message_id", "body", "created_at",
	}).AddRow(messageID, conversationID, senderID, clientMessageID, "hello", createdAt))
	mock.ExpectCommit()

	handler := &Handler{db: db}
	request := httptest.NewRequest(http.MethodPost, "/conversations/"+conversationID+"/messages", strings.NewReader(
		`{"client_message_id":"`+clientMessageID+`","body":"hello"}`,
	))
	request.SetPathValue("id", conversationID)
	request = request.WithContext(context.WithValue(request.Context(), userIDContextKey{}, senderID))
	recorder := httptest.NewRecorder()

	handler.SendMessage(recorder, request)

	if recorder.Code != http.StatusCreated {
		t.Fatalf("status = %d, want %d; body: %s", recorder.Code, http.StatusCreated, recorder.Body.String())
	}
	var message messageResponse
	if err := json.NewDecoder(recorder.Body).Decode(&message); err != nil {
		t.Fatalf("decode message response: %v", err)
	}
	if message.ID != messageID || message.ConversationID != conversationID || message.SenderID != senderID ||
		message.ClientMessageID != clientMessageID || message.Body != "hello" || !message.CreatedAt.Equal(createdAt) {
		t.Fatalf("unexpected message: %+v", message)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL expectations unmet: %v", err)
	}
}

func TestSendMessageRetry(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("create SQL mock: %v", err)
	}
	defer db.Close()

	senderID := "00000000-0000-0000-0000-000000000123"
	conversationID := "10000000-0000-0000-0000-000000000001"
	clientMessageID := "20000000-0000-0000-0000-000000000001"
	messageID := "30000000-0000-0000-0000-000000000001"
	createdAt := time.Date(2027, time.January, 2, 20, 30, 0, 0, time.UTC)

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("SELECT EXISTS (")).WithArgs(conversationID, senderID).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectQuery(regexp.QuoteMeta("INSERT INTO messages")).WithArgs(
		conversationID, senderID, clientMessageID, "hello",
	).WillReturnError(sql.ErrNoRows)
	mock.ExpectQuery(regexp.QuoteMeta("SELECT id, conversation_id, sender_id, client_message_id, body, created_at")).WithArgs(
		senderID, clientMessageID,
	).WillReturnRows(sqlmock.NewRows([]string{
		"id", "conversation_id", "sender_id", "client_message_id", "body", "created_at",
	}).AddRow(messageID, conversationID, senderID, clientMessageID, "hello", createdAt))
	mock.ExpectCommit()

	handler := &Handler{db: db}
	request := httptest.NewRequest(http.MethodPost, "/conversations/"+conversationID+"/messages", strings.NewReader(
		`{"client_message_id":"`+clientMessageID+`","body":"hello"}`,
	))
	request.SetPathValue("id", conversationID)
	request = request.WithContext(context.WithValue(request.Context(), userIDContextKey{}, senderID))
	recorder := httptest.NewRecorder()

	handler.SendMessage(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL expectations unmet: %v", err)
	}
}

func TestSendMessageRetryMismatch(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("create SQL mock: %v", err)
	}
	defer db.Close()

	senderID := "00000000-0000-0000-0000-000000000123"
	conversationID := "10000000-0000-0000-0000-000000000001"
	clientMessageID := "20000000-0000-0000-0000-000000000001"
	createdAt := time.Date(2027, time.January, 2, 20, 30, 0, 0, time.UTC)

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("SELECT EXISTS (")).WithArgs(conversationID, senderID).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectQuery(regexp.QuoteMeta("INSERT INTO messages")).WithArgs(
		conversationID, senderID, clientMessageID, "different",
	).WillReturnError(sql.ErrNoRows)
	mock.ExpectQuery(regexp.QuoteMeta("SELECT id, conversation_id, sender_id, client_message_id, body, created_at")).WithArgs(
		senderID, clientMessageID,
	).WillReturnRows(sqlmock.NewRows([]string{
		"id", "conversation_id", "sender_id", "client_message_id", "body", "created_at",
	}).AddRow("30000000-0000-0000-0000-000000000001", "10000000-0000-0000-0000-000000000002", senderID, clientMessageID, "original", createdAt))
	mock.ExpectRollback()

	handler := &Handler{db: db}
	request := httptest.NewRequest(http.MethodPost, "/conversations/"+conversationID+"/messages", strings.NewReader(
		`{"client_message_id":"`+clientMessageID+`","body":"different"}`,
	))
	request.SetPathValue("id", conversationID)
	request = request.WithContext(context.WithValue(request.Context(), userIDContextKey{}, senderID))
	recorder := httptest.NewRecorder()

	handler.SendMessage(recorder, request)

	if recorder.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d; body: %s", recorder.Code, http.StatusConflict, recorder.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL expectations unmet: %v", err)
	}
}

func TestSendMessageNonMember(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("create SQL mock: %v", err)
	}
	defer db.Close()

	senderID := "00000000-0000-0000-0000-000000000123"
	conversationID := "10000000-0000-0000-0000-000000000001"
	clientMessageID := "20000000-0000-0000-0000-000000000001"

	mock.ExpectBegin()
	mock.ExpectQuery(regexp.QuoteMeta("SELECT EXISTS (")).WithArgs(conversationID, senderID).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(false))
	mock.ExpectRollback()

	handler := &Handler{db: db}
	request := httptest.NewRequest(http.MethodPost, "/conversations/"+conversationID+"/messages", strings.NewReader(
		`{"client_message_id":"`+clientMessageID+`","body":"hello"}`,
	))
	request.SetPathValue("id", conversationID)
	request = request.WithContext(context.WithValue(request.Context(), userIDContextKey{}, senderID))
	recorder := httptest.NewRecorder()

	handler.SendMessage(recorder, request)

	if recorder.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d; body: %s", recorder.Code, http.StatusForbidden, recorder.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL expectations unmet: %v", err)
	}
}

func TestGetMessagesReturnsMessages(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("create SQL mock: %v", err)
	}
	defer db.Close()

	userID := "00000000-0000-0000-0000-000000000123"
	conversationID := "10000000-0000-0000-0000-000000000001"
	clientMessageID := "20000000-0000-0000-0000-000000000001"
	messageID := "30000000-0000-0000-0000-000000000001"
	createdAt := time.Date(2027, time.January, 2, 20, 30, 0, 0, time.UTC)

	mock.ExpectQuery(regexp.QuoteMeta("SELECT EXISTS (")).WithArgs(conversationID, userID).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT id, conversation_id, sender_id, client_message_id, body, created_at")).
		WithArgs(conversationID, 50).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "conversation_id", "sender_id", "client_message_id", "body", "created_at",
		}).AddRow(messageID, conversationID, userID, clientMessageID, "hello", createdAt))

	handler := &Handler{db: db}
	request := httptest.NewRequest(http.MethodGet, "/conversations/"+conversationID+"/messages", nil)
	request.SetPathValue("id", conversationID)
	request = request.WithContext(context.WithValue(request.Context(), userIDContextKey{}, userID))
	recorder := httptest.NewRecorder()

	handler.GetMessages(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	var messages []messageResponse
	if err := json.NewDecoder(recorder.Body).Decode(&messages); err != nil {
		t.Fatalf("decode messages: %v", err)
	}
	if len(messages) != 1 {
		t.Fatalf("message count = %d, want 1", len(messages))
	}
	if messages[0].ID != messageID || messages[0].Body != "hello" || !messages[0].CreatedAt.Equal(createdAt) {
		t.Fatalf("unexpected message: %+v", messages[0])
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL expectations unmet: %v", err)
	}
}

func TestGetMessagesReturnsEmptyArray(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("create SQL mock: %v", err)
	}
	defer db.Close()

	userID := "00000000-0000-0000-0000-000000000123"
	conversationID := "10000000-0000-0000-0000-000000000001"

	mock.ExpectQuery(regexp.QuoteMeta("SELECT EXISTS (")).WithArgs(conversationID, userID).
		WillReturnRows(sqlmock.NewRows([]string{"exists"}).AddRow(true))
	mock.ExpectQuery(regexp.QuoteMeta("SELECT id, conversation_id, sender_id, client_message_id, body, created_at")).
		WithArgs(conversationID, 50).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "conversation_id", "sender_id", "client_message_id", "body", "created_at",
		}))

	handler := &Handler{db: db}
	request := httptest.NewRequest(http.MethodGet, "/conversations/"+conversationID+"/messages", nil)
	request.SetPathValue("id", conversationID)
	request = request.WithContext(context.WithValue(request.Context(), userIDContextKey{}, userID))
	recorder := httptest.NewRecorder()

	handler.GetMessages(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	var messages []messageResponse
	if err := json.NewDecoder(recorder.Body).Decode(&messages); err != nil {
		t.Fatalf("decode messages: %v", err)
	}
	if messages == nil || len(messages) != 0 {
		t.Fatalf("messages = %#v, want an empty array", messages)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL expectations unmet: %v", err)
	}
}

func TestParseMessageHistoryRequest(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodGet, "/messages", nil)
		parsed, err := parseMessageHistoryRequest(request)
		if err != nil {
			t.Fatalf("parse history request: %v", err)
		}
		if parsed.Limit != 50 || parsed.Before != nil {
			t.Fatalf("parsed request = %+v", parsed)
		}
	})

	t.Run("limit and cursor", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodGet, "/messages?limit=25&before=2027-01-02T20:30:00Z,30000000-0000-0000-0000-000000000001", nil)
		parsed, err := parseMessageHistoryRequest(request)
		if err != nil {
			t.Fatalf("parse history request: %v", err)
		}
		if parsed.Limit != 25 || parsed.Before == nil {
			t.Fatalf("parsed request = %+v", parsed)
		}
		if parsed.Before.MessageID != "30000000-0000-0000-0000-000000000001" {
			t.Fatalf("cursor message ID = %q", parsed.Before.MessageID)
		}
	})

	t.Run("invalid limit", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodGet, "/messages?limit=101", nil)
		if _, err := parseMessageHistoryRequest(request); err == nil {
			t.Fatal("invalid limit returned no error")
		}
	})

	t.Run("invalid cursor", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodGet, "/messages?before=bad,bad", nil)
		if _, err := parseMessageHistoryRequest(request); err == nil {
			t.Fatal("invalid cursor returned no error")
		}
	})
}
