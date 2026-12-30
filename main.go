package main

import (
	"log"
	"net/http"
	"os"
	"time"
)

type config struct {
	addr              string
	idleTimeout       time.Duration
	readHeaderTimeout time.Duration
}

func listenAddr() string {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	return ":" + port
}

func newHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthzHandler)
	mux.HandleFunc("GET /{$}", indexHandler)

	return mux
}

func indexHandler(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("Go Chat API\nHealth: /healthz\n"))
}

func healthzHandler(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok\n"))
}

func newServer(c config) *http.Server {
	return &http.Server{
		Addr:              c.addr,
		Handler:           newHandler(),
		IdleTimeout:       c.idleTimeout,
		ReadHeaderTimeout: c.readHeaderTimeout,
	}
}

func main() {
	c := config{
		addr:              listenAddr(),
		idleTimeout:       1 * time.Minute,
		readHeaderTimeout: 5 * time.Second,
	}

	server := newServer(c)

	log.Printf("chat server listening on %s", c.addr)
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("server failed: %v", err)
	}
}
