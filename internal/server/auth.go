package server

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type authCodeExchangeRequest struct {
	Code         string `json:"code"`
	RedirectURI  string `json:"redirect_uri"`
	CodeVerifier string `json:"code_verifier"`
}

type authCodeExchangeResponse struct {
	UserID string `json:"user_id"`
}

func randomUrlSafeValue() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(bytes), nil
}

func codeChallengeS256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func (h *Handler) HandleAuthStart(w http.ResponseWriter, r *http.Request) {
	state, err := randomUrlSafeValue()
	if err != nil {
		http.Error(w, "could not start sign-in", http.StatusInternalServerError)
		return
	}

	verifier, err := randomUrlSafeValue()
	if err != nil {
		http.Error(w, "could not start sign-in", http.StatusInternalServerError)
		return
	}

	authUrl, err := url.Parse(strings.TrimRight(h.config.AuthBrowserUrl, "/") + "/authorize")
	if err != nil {
		http.Error(w, "auth service URL is invalid", http.StatusInternalServerError)
		return
	}

	secure := strings.HasPrefix(strings.ToLower(h.config.AuthCallbackUrl), "https://")

	http.SetCookie(w, &http.Cookie{
		Name:     "auth_state",
		Value:    state,
		Path:     "/auth/callback",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   300,
	})
	http.SetCookie(w, &http.Cookie{
		Name:     "auth_verifier",
		Value:    verifier,
		Path:     "/auth/callback",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   300,
	})

	query := authUrl.Query()
	query.Set("client_id", h.config.AuthClientId)
	query.Set("redirect_uri", h.config.AuthCallbackUrl)
	query.Set("state", state)
	query.Set("code_challenge", codeChallengeS256(verifier))
	query.Set("code_challenge_method", "S256")
	authUrl.RawQuery = query.Encode()

	http.Redirect(w, r, authUrl.String(), http.StatusFound)
}

func (h *Handler) HandleAuthCallback(w http.ResponseWriter, r *http.Request) {
	stateCookie, stateErr := r.Cookie("auth_state")
	verifierCookie, verifierErr := r.Cookie("auth_verifier")
	secure := strings.HasPrefix(strings.ToLower(h.config.AuthCallbackUrl), "https://")
	expireAuthCookies(w, secure)

	state := r.URL.Query().Get("state")
	code := r.URL.Query().Get("code")
	if stateErr != nil || verifierErr != nil || state == "" || code == "" {
		http.Error(w, "invalid sign-in callback", http.StatusBadRequest)
		return
	}
	if stateCookie.Value == "" || verifierCookie.Value == "" ||
		subtle.ConstantTimeCompare([]byte(state), []byte(stateCookie.Value)) != 1 {
		http.Error(w, "invalid sign-in callback", http.StatusBadRequest)
		return
	}

	exchangeURL, err := url.Parse(strings.TrimRight(h.config.AuthServiceUrl, "/") + "/auth/code/exchange")
	if err != nil {
		http.Error(w, "auth service URL is invalid", http.StatusInternalServerError)
		return
	}

	payload, err := json.Marshal(authCodeExchangeRequest{
		Code:         code,
		RedirectURI:  h.config.AuthCallbackUrl,
		CodeVerifier: verifierCookie.Value,
	})
	if err != nil {
		http.Error(w, "could not exchange sign-in code", http.StatusInternalServerError)
		return
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, exchangeURL.String(), bytes.NewReader(payload))
	if err != nil {
		http.Error(w, "could not exchange sign-in code", http.StatusInternalServerError)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.SetBasicAuth(h.config.AuthClientId, h.config.AuthClientSecret)

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		http.Error(w, "auth service is unavailable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		http.Error(w, "auth service rejected sign-in", http.StatusBadGateway)
		return
	}

	var result authCodeExchangeResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&result); err != nil || result.UserID == "" {
		http.Error(w, "invalid response from auth service", http.StatusBadGateway)
		return
	}

	sessionToken, err := h.sessions.Create(r.Context(), result.UserID, chatSessionTTL)
	if err != nil {
		http.Error(w, "could not create chat session", http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     chatSessionCookieName,
		Value:    sessionToken,
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(chatSessionTTL / time.Second),
	})
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("Authentication succeeded. Chat session created.\n"))
}

func (h *Handler) HandleAuthLogout(w http.ResponseWriter, r *http.Request) {
	secure := strings.HasPrefix(strings.ToLower(h.config.AuthCallbackUrl), "https://")
	cookie, err := r.Cookie(chatSessionCookieName)
	if err == nil {
		if err := h.sessions.Delete(r.Context(), cookie.Value); err != nil {
			http.Error(w, "could not end chat session", http.StatusInternalServerError)
			return
		}
	} else if err != http.ErrNoCookie {
		http.Error(w, "invalid chat session cookie", http.StatusBadRequest)
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     chatSessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
	w.WriteHeader(http.StatusNoContent)
}

func expireAuthCookies(w http.ResponseWriter, secure bool) {
	for _, name := range []string{"auth_state", "auth_verifier"} {
		http.SetCookie(w, &http.Cookie{
			Name:     name,
			Value:    "",
			Path:     "/auth/callback",
			HttpOnly: true,
			Secure:   secure,
			SameSite: http.SameSiteLaxMode,
			MaxAge:   -1,
		})
	}
}
