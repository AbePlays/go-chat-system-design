package session

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

var ErrNotFound = errors.New("session not found")

const keyPrefix = "chat:session:"

type Store struct {
	client *redis.Client
}

func Open(ctx context.Context, redisURL string) (*Store, error) {
	options, err := redis.ParseURL(redisURL)
	if err != nil {
		return nil, fmt.Errorf("parse Redis URL: %w", err)
	}
	client := redis.NewClient(options)
	if err := client.Ping(ctx).Err(); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("ping Redis: %w", err)
	}
	return &Store{client: client}, nil
}

func (s *Store) Create(ctx context.Context, userID string, ttl time.Duration) (string, error) {
	if userID == "" || ttl <= 0 {
		return "", errors.New("user ID and positive session TTL are required")
	}

	for range 3 {
		tokenBytes := make([]byte, 32)
		if _, err := rand.Read(tokenBytes); err != nil {
			return "", fmt.Errorf("generate session token: %w", err)
		}
		token := base64.RawURLEncoding.EncodeToString(tokenBytes)
		created, err := s.client.SetNX(ctx, sessionKey(token), userID, ttl).Result()
		if err != nil {
			return "", fmt.Errorf("store session: %w", err)
		}
		if created {
			return token, nil
		}
	}
	return "", errors.New("could not generate unique session token")
}

func (s *Store) Get(ctx context.Context, token string) (string, error) {
	userID, err := s.client.Get(ctx, sessionKey(token)).Result()
	if errors.Is(err, redis.Nil) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("get session: %w", err)
	}
	return userID, nil
}

func (s *Store) Delete(ctx context.Context, token string) error {
	if err := s.client.Del(ctx, sessionKey(token)).Err(); err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return nil
}

func (s *Store) Close() error {
	return s.client.Close()
}

func sessionKey(token string) string {
	hash := sha256.Sum256([]byte(token))
	return keyPrefix + hex.EncodeToString(hash[:])
}
