package main

import (
	"log"
	"net/http"
	"os"
	"time"

	"github.com/AbePlays/go-chat-system-design/internal/server"
)

func listenAddr() string {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	return ":" + port
}

func main() {
	c := server.Config{
		Addr:              listenAddr(),
		IdleTimeout:       time.Minute,
		ReadHeaderTimeout: 5 * time.Second,
	}

	httpServer := server.NewServer(c)

	log.Printf("chat server listening on %s", c.Addr)
	if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("server failed: %v", err)
	}
}
