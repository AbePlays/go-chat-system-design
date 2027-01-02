package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/AbePlays/go-chat-system-design/internal/session"
)

const chatSessionTTL = 24 * time.Hour
const chatSessionCookieName = "chat_session"

type Config struct {
	Addr              string
	AuthBrowserUrl    string
	AuthCallbackUrl   string
	AuthClientId      string
	AuthClientSecret  string
	AuthServiceUrl    string
	DatabaseUrl       string
	IdleTimeout       time.Duration
	ReadHeaderTimeout time.Duration
}

type Handler struct {
	config   Config
	db       *sql.DB
	sessions SessionStore
}

type SessionStore interface {
	Create(ctx context.Context, userID string, ttl time.Duration) (string, error)
	Get(ctx context.Context, token string) (string, error)
	Delete(ctx context.Context, token string) error
}

func NewHandler(c Config, db *sql.DB, sessions SessionStore) http.Handler {
	h := Handler{config: c, db: db, sessions: sessions}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", HealthzHandler)
	mux.Handle("GET /{$}", h.requireAuth(http.HandlerFunc(IndexHandler)))
	mux.Handle("GET /me", h.requireAuth(http.HandlerFunc(h.MeHandler)))
	mux.Handle("PUT /me/username", h.requireAuth(http.HandlerFunc(h.UpdateProfileHandler)))
	mux.Handle("GET /users", h.requireAuth(http.HandlerFunc(h.FindUsers)))

	// conversations
	mux.Handle("POST /conversations/direct", h.requireAuth(http.HandlerFunc(h.CreateDirectConversationHandler)))
	mux.Handle("GET /conversations", h.requireAuth(http.HandlerFunc(h.GetConversations)))
	mux.Handle("POST /conversations/{id}/messages", h.requireAuth(http.HandlerFunc(h.SendMessage)))
	mux.Handle("GET /conversations/{id}/messages", h.requireAuth(http.HandlerFunc(h.GetMessages)))

	// auth
	mux.HandleFunc("GET /auth/start", h.HandleAuthStart)
	mux.HandleFunc("GET /auth/callback", h.HandleAuthCallback)
	mux.HandleFunc("POST /auth/logout", h.HandleAuthLogout)

	return mux
}

func (h *Handler) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(chatSessionCookieName)
		if err != nil {
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}

		userID, err := h.sessions.Get(r.Context(), cookie.Value)
		if errors.Is(err, session.ErrNotFound) {
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		if err != nil {
			http.Error(w, "could not validate chat session", http.StatusServiceUnavailable)
			return
		}
		if userID == "" {
			http.Error(w, "could not validate chat session", http.StatusServiceUnavailable)
			return
		}

		ctx := context.WithValue(r.Context(), userIDContextKey{}, userID)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func IndexHandler(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("Go Chat API\nHealth: /healthz\n"))
}

func HealthzHandler(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok\n"))
}

func (h *Handler) MeHandler(w http.ResponseWriter, r *http.Request) {
	userID, ok := AuthenticatedUserID(r.Context())
	if !ok {
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	var profile Profile
	err := h.db.QueryRowContext(
		r.Context(),
		`SELECT user_id, username, username_normalized, display_name
		 FROM profiles
		 WHERE user_id = $1`,
		userID,
	).Scan(
		&profile.UserID,
		&profile.Username,
		&profile.UsernameNormalized,
		&profile.DisplayName,
	)
	if errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "profile not found", http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, "could not load profile", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(profile); err != nil {
		return
	}
}

func NewServer(c Config, db *sql.DB, sessions SessionStore) *http.Server {
	return &http.Server{
		Addr:              c.Addr,
		Handler:           NewHandler(c, db, sessions),
		IdleTimeout:       c.IdleTimeout,
		ReadHeaderTimeout: c.ReadHeaderTimeout,
	}
}

type userIDContextKey struct{}

func AuthenticatedUserID(ctx context.Context) (string, bool) {
	userID, ok := ctx.Value(userIDContextKey{}).(string)
	return userID, ok
}
