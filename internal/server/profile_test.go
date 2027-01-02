package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
		{name: "valid payload reaches stub", body: `{"username":" Alice_1 ","display_name":"Alice"}`, wantStatus: http.StatusNotImplemented},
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
