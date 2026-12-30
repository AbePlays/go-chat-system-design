package main

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/AbePlays/go-chat-system-design/internal/server"
)

func listenAddr() (string, error) {
	port := os.Getenv("PORT")
	if port == "" {
		return ":8080", nil
	}

	portNumber, err := strconv.Atoi(port)
	if err != nil {
		return "", fmt.Errorf("PORT must be a number: %w", err)
	}
	if portNumber < 1 || portNumber > 65535 {
		return "", fmt.Errorf("PORT must be between 1 and 65535")
	}

	return ":" + port, nil
}

func main() {
	addr, err := listenAddr()
	if err != nil {
		log.Fatalf("invalid PORT: %v", err)
	}

	c := server.Config{
		Addr:              addr,
		IdleTimeout:       time.Minute,
		ReadHeaderTimeout: 5 * time.Second,
	}

	httpServer := server.NewServer(c)

	log.Printf("chat server listening on %s", c.Addr)
	if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("server failed: %v", err)
	}
}
