package server

import (
	"context"
	"net/http"
	"time"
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
	sessions SessionStore
}

type SessionStore interface {
	Create(ctx context.Context, userID string, ttl time.Duration) (string, error)
	Get(ctx context.Context, token string) (string, error)
	Delete(ctx context.Context, token string) error
}

func NewHandler(c Config, sessions SessionStore) http.Handler {
	h := Handler{config: c, sessions: sessions}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", HealthzHandler)
	mux.HandleFunc("GET /{$}", IndexHandler)

	// auth
	mux.HandleFunc("GET /auth/start", h.HandleAuthStart)
	mux.HandleFunc("GET /auth/callback", h.HandleAuthCallback)
	mux.HandleFunc("POST /auth/logout", h.HandleAuthLogout)

	return mux
}

func IndexHandler(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("Go Chat API\nHealth: /healthz\n"))
}

func HealthzHandler(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok\n"))
}

func NewServer(c Config, sessions SessionStore) *http.Server {
	return &http.Server{
		Addr:              c.Addr,
		Handler:           NewHandler(c, sessions),
		IdleTimeout:       c.IdleTimeout,
		ReadHeaderTimeout: c.ReadHeaderTimeout,
	}
}
