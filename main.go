package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/AbePlays/go-chat-system-design/internal/database"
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

func readDatabaseUrl() (string, error) {
	dbUrl := os.Getenv("DATABASE_URL")
	if dbUrl == "" {
		return "", errors.New("no DATABASE_URL provided")
	}

	return dbUrl, nil
}

func main() {
	addr, err := listenAddr()
	if err != nil {
		log.Fatalf("invalid PORT: %v", err)
	}

	dbUrl, err := readDatabaseUrl()
	if err != nil {
		log.Fatalf("invalid DATABASE_URL: %v", err)
	}

	c := server.Config{
		Addr:              addr,
		DatabaseUrl:       dbUrl,
		IdleTimeout:       time.Minute,
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	db, err := database.Open(ctx, c.DatabaseUrl)
	if err != nil {
		log.Fatalf("failed to open database: %v", err)
	}
	defer db.Close()

	httpServer := server.NewServer(c)

	log.Printf("chat server listening on %s", c.Addr)
	if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("server failed: %v", err)
	}
}
