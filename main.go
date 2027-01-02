package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/AbePlays/go-chat-system-design/internal/database"
	"github.com/AbePlays/go-chat-system-design/internal/server"
	"github.com/AbePlays/go-chat-system-design/internal/session"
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

func requiredEnv(name string) (string, error) {
	value := os.Getenv(name)
	if value == "" {
		return "", fmt.Errorf("%s is required", name)
	}
	return value, nil
}

func main() {
	addr, err := listenAddr()
	if err != nil {
		log.Fatalf("invalid PORT: %v", err)
	}

	dbUrl, err := requiredEnv("DATABASE_URL")
	if err != nil {
		log.Fatalf("invalid DATABASE_URL: %v", err)
	}

	redisUrl, err := requiredEnv("REDIS_URL")
	if err != nil {
		log.Fatalf("invalid REDIS_URL: %v", err)
	}

	authServiceUrl, err := requiredEnv("AUTH_SERVICE_URL")
	if err != nil {
		log.Fatalf("invalid AUTH_SERVICE_URL: %v", err)
	}

	authBrowserUrl, err := requiredEnv("AUTH_BROWSER_URL")
	if err != nil {
		log.Fatalf("invalid AUTH_BROWSER_URL: %v", err)
	}

	authClientId, err := requiredEnv("AUTH_CLIENT_ID")
	if err != nil {
		log.Fatalf("invalid AUTH_CLIENT_ID: %v", err)
	}

	authClientSecret, err := requiredEnv("AUTH_CLIENT_SECRET")
	if err != nil {
		log.Fatalf("invalid AUTH_CLIENT_SECRET: %v", err)
	}

	authCallbackUrl, err := requiredEnv("AUTH_CALLBACK_URL")
	if err != nil {
		log.Fatalf("invalid AUTH_CALLBACK_URL: %v", err)
	}

	c := server.Config{
		Addr:              addr,
		AuthCallbackUrl:   authCallbackUrl,
		AuthBrowserUrl:    authBrowserUrl,
		AuthClientId:      authClientId,
		AuthClientSecret:  authClientSecret,
		AuthServiceUrl:    authServiceUrl,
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

	sessions, err := session.Open(ctx, redisUrl)
	if err != nil {
		log.Fatalf("failed to connect to Redis: %v", err)
	}
	defer sessions.Close()

	httpServer := server.NewServer(c, db, sessions)
	log.Printf("chat server listening on %s", c.Addr)

	stopCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- httpServer.ListenAndServe()
	}()

	select {
	case err := <-serveErr:
		if err != nil && err != http.ErrServerClosed {
			log.Fatalf("server failed: %v", err)
		}
	case <-stopCtx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		if err := httpServer.Shutdown(shutdownCtx); err != nil {
			log.Fatalf("server shutdown failed: %v", err)
		}
	}
}
