package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/AbePlays/go-chat-system-design/internal/session"
	"github.com/DATA-DOG/go-sqlmock"
)

type fakeSessionStore struct {
	userID       string
	token        string
	deletedToken string
}

func (s *fakeSessionStore) Create(_ context.Context, userID string, _ time.Duration) (string, error) {
	s.userID = userID
	s.token = "opaque-chat-session"
	return s.token, nil
}

func (s *fakeSessionStore) Get(_ context.Context, token string) (string, error) {
	if s.token == "" || token != s.token {
		return "", session.ErrNotFound
	}
	return s.userID, nil
}

func (s *fakeSessionStore) Delete(_ context.Context, token string) error {
	s.deletedToken = token
	return nil
}

func TestAuthCallbackCreatesChatSession(t *testing.T) {
	authServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/auth/code/exchange" {
			t.Errorf("unexpected auth endpoint: %s", r.URL.Path)
		}
		username, password, ok := r.BasicAuth()
		if !ok || username != "client-id" || password != "client-secret" {
			t.Error("auth code exchange did not use configured client credentials")
		}

		var payload authCodeExchangeRequest
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode exchange payload: %v", err)
		}
		if payload.Code != "auth-code" || payload.RedirectURI != "http://chat.example/auth/callback" || payload.CodeVerifier != "pkce-verifier" {
			t.Errorf("unexpected exchange payload: %+v", payload)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"user_id":"user-123"}`))
	}))
	defer authServer.Close()

	sessions := &fakeSessionStore{}
	handler := Handler{
		config: Config{
			AuthServiceUrl:   authServer.URL,
			AuthCallbackUrl:  "http://chat.example/auth/callback",
			AuthClientId:     "client-id",
			AuthClientSecret: "client-secret",
		},
		sessions: sessions,
	}

	request := httptest.NewRequest(http.MethodGet, "/auth/callback?code=auth-code&state=expected-state", nil)
	request.AddCookie(&http.Cookie{Name: "auth_state", Value: "expected-state"})
	request.AddCookie(&http.Cookie{Name: "auth_verifier", Value: "pkce-verifier"})
	recorder := httptest.NewRecorder()

	handler.HandleAuthCallback(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", recorder.Code, http.StatusOK, recorder.Body.String())
	}
	if sessions.userID != "user-123" {
		t.Fatalf("stored user ID = %q, want user-123", sessions.userID)
	}
	if !strings.Contains(recorder.Body.String(), "Chat session created") {
		t.Fatalf("response does not confirm session creation: %q", recorder.Body.String())
	}

	var chatCookie *http.Cookie
	for _, cookie := range recorder.Result().Cookies() {
		if cookie.Name == chatSessionCookieName {
			chatCookie = cookie
			break
		}
	}
	if chatCookie == nil {
		t.Fatal("chat session cookie was not set")
	}
	if chatCookie.Value != sessions.token || !chatCookie.HttpOnly || chatCookie.Secure || chatCookie.SameSite != http.SameSiteLaxMode || chatCookie.Path != "/" {
		t.Fatalf("unexpected chat session cookie: %+v", chatCookie)
	}
}

func TestAuthCallbackRejectsMismatchedState(t *testing.T) {
	exchangeCalled := false
	authServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		exchangeCalled = true
	}))
	defer authServer.Close()

	handler := Handler{
		config:   Config{AuthServiceUrl: authServer.URL},
		sessions: &fakeSessionStore{},
	}
	request := httptest.NewRequest(http.MethodGet, "/auth/callback?code=auth-code&state=wrong-state", nil)
	request.AddCookie(&http.Cookie{Name: "auth_state", Value: "expected-state"})
	request.AddCookie(&http.Cookie{Name: "auth_verifier", Value: "pkce-verifier"})
	recorder := httptest.NewRecorder()

	handler.HandleAuthCallback(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
	if exchangeCalled {
		t.Fatal("auth code was exchanged despite mismatched state")
	}
}

func TestAuthLogoutRevokesSessionAndExpiresCookie(t *testing.T) {
	sessions := &fakeSessionStore{}
	handler := Handler{
		config:   Config{AuthCallbackUrl: "http://chat.example/auth/callback"},
		sessions: sessions,
	}
	request := httptest.NewRequest(http.MethodPost, "/auth/logout", nil)
	request.AddCookie(&http.Cookie{Name: chatSessionCookieName, Value: "opaque-token"})
	recorder := httptest.NewRecorder()

	handler.HandleAuthLogout(recorder, request)

	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusNoContent)
	}
	if sessions.deletedToken != "opaque-token" {
		t.Fatalf("deleted token = %q, want opaque-token", sessions.deletedToken)
	}
	var expired bool
	for _, cookie := range recorder.Result().Cookies() {
		if cookie.Name == chatSessionCookieName && cookie.MaxAge < 0 {
			expired = true
		}
	}
	if !expired {
		t.Fatal("logout did not expire the chat session cookie")
	}
}

func TestNewHandlerProtectsIndexAndKeepsHealthPublic(t *testing.T) {
	sessions := &fakeSessionStore{userID: "user-123", token: "valid-token"}
	handler := NewHandler(Config{}, nil, sessions)

	tests := []struct {
		name       string
		path       string
		cookie     *http.Cookie
		wantStatus int
	}{
		{name: "index requires a session", path: "/", wantStatus: http.StatusUnauthorized},
		{
			name:       "index accepts a valid session",
			path:       "/",
			cookie:     &http.Cookie{Name: chatSessionCookieName, Value: "valid-token"},
			wantStatus: http.StatusOK,
		},
		{name: "health is public", path: "/healthz", wantStatus: http.StatusOK},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, test.path, nil)
			if test.cookie != nil {
				request.AddCookie(test.cookie)
			}
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)

			if recorder.Code != test.wantStatus {
				t.Fatalf("status = %d, want %d", recorder.Code, test.wantStatus)
			}
		})
	}
}

func TestMeRequiresSessionAndReturnsProfile(t *testing.T) {
	sessions := &fakeSessionStore{userID: "user-123", token: "valid-token"}
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("create SQL mock: %v", err)
	}
	defer db.Close()
	handler := NewHandler(Config{}, db, sessions)

	t.Run("rejects missing session", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodGet, "/me", nil)
		recorder := httptest.NewRecorder()

		handler.ServeHTTP(recorder, request)

		if recorder.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d", recorder.Code, http.StatusUnauthorized)
		}
	})

	t.Run("returns profile", func(t *testing.T) {
		mock.ExpectQuery(regexp.QuoteMeta("SELECT user_id, username, username_normalized, display_name")).WithArgs(
			"user-123",
		).WillReturnRows(sqlmock.NewRows([]string{
			"user_id", "username", "username_normalized", "display_name",
		}).AddRow("user-123", "Alice_1", "alice_1", "Alice"))

		request := httptest.NewRequest(http.MethodGet, "/me", nil)
		request.AddCookie(&http.Cookie{Name: chatSessionCookieName, Value: "valid-token"})
		recorder := httptest.NewRecorder()

		handler.ServeHTTP(recorder, request)

		if recorder.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d; body: %s", recorder.Code, http.StatusOK, recorder.Body.String())
		}
		if contentType := recorder.Header().Get("Content-Type"); contentType != "application/json" {
			t.Fatalf("Content-Type = %q, want application/json", contentType)
		}

		var profile Profile
		if err := json.NewDecoder(recorder.Body).Decode(&profile); err != nil {
			t.Fatalf("decode /me response: %v", err)
		}
		if profile.UserID != "user-123" || profile.Username != "Alice_1" ||
			profile.UsernameNormalized != "alice_1" || profile.DisplayName != "Alice" {
			t.Fatalf("unexpected profile: %+v", profile)
		}
	})

	t.Run("returns not found", func(t *testing.T) {
		mock.ExpectQuery(regexp.QuoteMeta("SELECT user_id, username, username_normalized, display_name")).WithArgs(
			"user-123",
		).WillReturnError(sql.ErrNoRows)

		request := httptest.NewRequest(http.MethodGet, "/me", nil)
		request.AddCookie(&http.Cookie{Name: chatSessionCookieName, Value: "valid-token"})
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)

		if recorder.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want %d", recorder.Code, http.StatusNotFound)
		}
	})

	t.Run("returns database failure", func(t *testing.T) {
		mock.ExpectQuery(regexp.QuoteMeta("SELECT user_id, username, username_normalized, display_name")).WithArgs(
			"user-123",
		).WillReturnError(errors.New("database unavailable"))

		request := httptest.NewRequest(http.MethodGet, "/me", nil)
		request.AddCookie(&http.Cookie{Name: chatSessionCookieName, Value: "valid-token"})
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)

		if recorder.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
		}
	})

	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("SQL expectations unmet: %v", err)
	}
}

func TestAuthCallbackPersistsSessionInRedis(t *testing.T) {
	redisURL := os.Getenv("REDIS_INTEGRATION_URL")
	if redisURL == "" {
		t.Skip("REDIS_INTEGRATION_URL is not set")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sessions, err := session.Open(ctx, redisURL)
	if err != nil {
		t.Fatalf("open Redis session store: %v", err)
	}
	defer sessions.Close()

	authServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/auth/code/exchange" {
			t.Errorf("unexpected auth endpoint: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"user_id":"redis-integration-user"}`))
	}))
	defer authServer.Close()

	handler := Handler{
		config: Config{
			AuthServiceUrl:   authServer.URL,
			AuthCallbackUrl:  "http://chat.example/auth/callback",
			AuthClientId:     "integration-client",
			AuthClientSecret: "integration-secret",
		},
		sessions: sessions,
	}
	callbackRequest := httptest.NewRequest(http.MethodGet, "/auth/callback?code=integration-code&state=integration-state", nil)
	callbackRequest.AddCookie(&http.Cookie{Name: "auth_state", Value: "integration-state"})
	callbackRequest.AddCookie(&http.Cookie{Name: "auth_verifier", Value: "integration-verifier"})
	callbackRecorder := httptest.NewRecorder()

	handler.HandleAuthCallback(callbackRecorder, callbackRequest)
	if callbackRecorder.Code != http.StatusOK {
		t.Fatalf("callback status = %d, want %d; body: %s", callbackRecorder.Code, http.StatusOK, callbackRecorder.Body.String())
	}

	var chatCookie *http.Cookie
	for _, cookie := range callbackRecorder.Result().Cookies() {
		if cookie.Name == chatSessionCookieName {
			chatCookie = cookie
			break
		}
	}
	if chatCookie == nil {
		t.Fatal("callback did not issue a chat session cookie")
	}
	userID, err := sessions.Get(ctx, chatCookie.Value)
	if err != nil {
		t.Fatalf("read created Redis session: %v", err)
	}
	if userID != "redis-integration-user" {
		t.Fatalf("stored user ID = %q, want redis-integration-user", userID)
	}

	logoutRequest := httptest.NewRequest(http.MethodPost, "/auth/logout", nil)
	logoutRequest.AddCookie(chatCookie)
	logoutRecorder := httptest.NewRecorder()
	handler.HandleAuthLogout(logoutRecorder, logoutRequest)
	if logoutRecorder.Code != http.StatusNoContent {
		t.Fatalf("logout status = %d, want %d", logoutRecorder.Code, http.StatusNoContent)
	}
	if _, err := sessions.Get(ctx, chatCookie.Value); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("session after logout error = %v, want %v", err, session.ErrNotFound)
	}
}
