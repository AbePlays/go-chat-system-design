package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestNormalizeUsername(t *testing.T) {
	tests := []struct {
		name      string
		username  string
		want      string
		wantError bool
	}{
		{name: "valid lowercase", username: "alice", want: "alice"},
		{name: "normalizes case", username: "Alice_123", want: "alice_123"},
		{name: "trims surrounding whitespace", username: "  bob_42  ", want: "bob_42"},
		{name: "minimum length", username: "abc", want: "abc"},
		{name: "maximum length", username: "abcdefghijklmnopqrstuvwxyz123456", want: "abcdefghijklmnopqrstuvwxyz123456"},
		{name: "too short", username: "ab", wantError: true},
		{name: "too long", username: "abcdefghijklmnopqrstuvwxyz1234567", wantError: true},
		{name: "rejects space", username: "alice smith", wantError: true},
		{name: "rejects hyphen", username: "alice-smith", wantError: true},
		{name: "rejects unicode", username: "aliçé", wantError: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := normalizeUsername(test.username)
			if test.wantError {
				if err == nil {
					t.Fatalf("normalizeUsername(%q) returned no error", test.username)
				}
				return
			}
			if err != nil {
				t.Fatalf("normalizeUsername(%q) returned error: %v", test.username, err)
			}
			if got != test.want {
				t.Fatalf("normalizeUsername(%q) = %q, want %q", test.username, got, test.want)
			}
		})
	}
}

func TestProfileRequestDecoding(t *testing.T) {
	var request profileRequest
	if err := json.Unmarshal([]byte(`{"username":" Alice_1 ","display_name":"Alice"}`), &request); err != nil {
		t.Fatalf("decode profile request: %v", err)
	}
	if request.Username != " Alice_1 " {
		t.Fatalf("username = %q, want %q", request.Username, " Alice_1 ")
	}
	if request.DisplayName != "Alice" {
		t.Fatalf("display_name = %q, want Alice", request.DisplayName)
	}
}

func TestUpdateProfileHandlerValidation(t *testing.T) {
	handler := &Handler{}

	tests := []struct {
		name       string
		body       string
		wantStatus int
	}{
		{name: "malformed JSON", body: `{`, wantStatus: http.StatusBadRequest},
		{name: "unknown field", body: `{"username":"alice","unknown":true}`, wantStatus: http.StatusBadRequest},
		{name: "invalid username", body: `{"username":"bad-name"}`, wantStatus: http.StatusBadRequest},
		{name: "display name too long", body: `{"username":"alice","display_name":"` + strings.Repeat("a", 81) + `"}`, wantStatus: http.StatusBadRequest},
		{name: "valid payload reaches storage", body: `{"username":" Alice_1 ","display_name":"Alice"}`, wantStatus: http.StatusInternalServerError},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPut, "/me/username", strings.NewReader(test.body))
			request = request.WithContext(context.WithValue(request.Context(), userIDContextKey{}, "user-123"))
			recorder := httptest.NewRecorder()

			handler.UpdateProfileHandler(recorder, request)

			if recorder.Code != test.wantStatus {
				t.Fatalf("status = %d, want %d; body: %s", recorder.Code, test.wantStatus, recorder.Body.String())
			}
		})
	}
}

func TestUpdateProfileHandlerRequiresUserContext(t *testing.T) {
	handler := &Handler{}
	request := httptest.NewRequest(http.MethodPut, "/me/username", strings.NewReader(`{"username":"alice"}`))
	recorder := httptest.NewRecorder()

	handler.UpdateProfileHandler(recorder, request)

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
	}
}

func TestUpdateProfileHandlerUpsertSuccess(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("create SQL mock: %v", err)
	}
	defer db.Close()

	mock.ExpectQuery(regexp.QuoteMeta("INSERT INTO profiles")).WithArgs(
		"user-123", "Alice_1", "alice_1", "Alice",
	).WillReturnRows(sqlmock.NewRows([]string{
		"user_id", "username", "username_normalized", "display_name",
	}).AddRow("user-123", "Alice_1", "alice_1", "Alice"))

	handler := &Handler{db: db}
	request := httptest.NewRequest(http.MethodPut, "/me/username", strings.NewReader(`{"username":" Alice_1 ","display_name":"Alice"}`))
	request = request.WithContext(context.WithValue(request.Context(), userIDContextKey{}, "user-123"))
	recorder := httptest.NewRecorder()

	handler.UpdateProfileHandler(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	var profile Profile
	if err := json.NewDecoder(recorder.Body).Decode(&profile); err != nil {
		t.Fatalf("decode profile response: %v", err)
	}
	if profile.UserID != "user-123" || profile.Username != "Alice_1" ||
		profile.UsernameNormalized != "alice_1" || profile.DisplayName != "Alice" {
		t.Fatalf("unexpected profile: %+v", profile)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL expectations unmet: %v", err)
	}
}

func TestUpdateProfileHandlerUsernameConflict(t *testing.T) {
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("create SQL mock: %v", err)
	}
	defer db.Close()

	mock.ExpectQuery(regexp.QuoteMeta("INSERT INTO profiles")).WithArgs(
		"user-123", "alice", "alice", "",
	).WillReturnError(&pgconn.PgError{Code: "23505", ConstraintName: "profiles_username_normalized_unique"})

	handler := &Handler{db: db}
	request := httptest.NewRequest(http.MethodPut, "/me/username", strings.NewReader(`{"username":"alice"}`))
	request = request.WithContext(context.WithValue(request.Context(), userIDContextKey{}, "user-123"))
	recorder := httptest.NewRecorder()

	handler.UpdateProfileHandler(recorder, request)

	if recorder.Code != http.StatusConflict {
		t.Fatalf("status = %d, want %d; body: %s", recorder.Code, http.StatusConflict, recorder.Body.String())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL expectations unmet: %v", err)
	}
}

func TestFindUsers(t *testing.T) {
	t.Run("invalid username", func(t *testing.T) {
		handler := &Handler{}
		request := httptest.NewRequest(http.MethodGet, "/users?username=bad-name", nil)
		recorder := httptest.NewRecorder()

		handler.FindUsers(recorder, request)

		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
		}
	})

	t.Run("found", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatalf("create SQL mock: %v", err)
		}
		defer db.Close()
		mock.ExpectQuery(regexp.QuoteMeta("SELECT user_id, username, username_normalized, display_name")).WithArgs(
			"alice_1",
		).WillReturnRows(sqlmock.NewRows([]string{
			"user_id", "username", "username_normalized", "display_name",
		}).AddRow("user-456", "Alice_1", "alice_1", "Alice"))

		handler := &Handler{db: db}
		request := httptest.NewRequest(http.MethodGet, "/users?username=Alice_1", nil)
		recorder := httptest.NewRecorder()
		handler.FindUsers(recorder, request)

		if recorder.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d; body: %s", recorder.Code, http.StatusOK, recorder.Body.String())
		}
		var profile Profile
		if err := json.NewDecoder(recorder.Body).Decode(&profile); err != nil {
			t.Fatalf("decode profile response: %v", err)
		}
		if profile.UserID != "user-456" || profile.Username != "Alice_1" {
			t.Fatalf("unexpected profile: %+v", profile)
		}
		if err := mock.ExpectationsWereMet(); err != nil {
			t.Fatalf("SQL expectations unmet: %v", err)
		}
	})

	t.Run("not found", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatalf("create SQL mock: %v", err)
		}
		defer db.Close()
		mock.ExpectQuery(regexp.QuoteMeta("SELECT user_id, username, username_normalized, display_name")).WithArgs(
			"nobody",
		).WillReturnError(sql.ErrNoRows)

		handler := &Handler{db: db}
		request := httptest.NewRequest(http.MethodGet, "/users?username=nobody", nil)
		recorder := httptest.NewRecorder()
		handler.FindUsers(recorder, request)

		if recorder.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want %d", recorder.Code, http.StatusNotFound)
		}
	})

	t.Run("database failure", func(t *testing.T) {
		db, mock, err := sqlmock.New()
		if err != nil {
			t.Fatalf("create SQL mock: %v", err)
		}
		defer db.Close()
		mock.ExpectQuery(regexp.QuoteMeta("SELECT user_id, username, username_normalized, display_name")).WithArgs(
			"alice",
		).WillReturnError(errors.New("database unavailable"))

		handler := &Handler{db: db}
		request := httptest.NewRequest(http.MethodGet, "/users?username=alice", nil)
		recorder := httptest.NewRecorder()
		handler.FindUsers(recorder, request)

		if recorder.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
		}
	})
}
