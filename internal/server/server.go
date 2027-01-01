package server

import (
	"net/http"
	"time"
)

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
	config Config
}

func NewHandler(c Config) http.Handler {
	h := Handler{config: c}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", HealthzHandler)
	mux.HandleFunc("GET /{$}", IndexHandler)

	// auth
	mux.HandleFunc("GET /auth/start", h.HandleAuthStart)
	mux.HandleFunc("GET /auth/callback", h.HandleAuthCallback)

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

func NewServer(c Config) *http.Server {
	return &http.Server{
		Addr:              c.Addr,
		Handler:           NewHandler(c),
		IdleTimeout:       c.IdleTimeout,
		ReadHeaderTimeout: c.ReadHeaderTimeout,
	}
}
