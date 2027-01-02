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
