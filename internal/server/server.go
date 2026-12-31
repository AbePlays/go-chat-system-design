package server

import (
	"net/http"
	"time"
)

type Config struct {
	Addr              string
	DatabaseUrl       string
	IdleTimeout       time.Duration
	ReadHeaderTimeout time.Duration
}

func NewHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", HealthzHandler)
	mux.HandleFunc("GET /{$}", IndexHandler)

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
		Handler:           NewHandler(),
		IdleTimeout:       c.IdleTimeout,
		ReadHeaderTimeout: c.ReadHeaderTimeout,
	}
}
