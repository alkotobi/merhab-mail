package google

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

const (
	AuthURL     = "https://accounts.google.com/o/oauth2/v2/auth"
	TokenURL    = "https://oauth2.googleapis.com/token"
	GmailScope  = "https://mail.google.com/"
	DefaultPort = 0
)

type Config struct {
	ClientID     string
	ClientSecret string
}

func ConfigFromEnv() Config {
	return Config{
		ClientID:     strings.TrimSpace(os.Getenv("MERHAB_MAIL_GOOGLE_CLIENT_ID")),
		ClientSecret: strings.TrimSpace(os.Getenv("MERHAB_MAIL_GOOGLE_CLIENT_SECRET")),
	}
}

func (c Config) Validate() error {
	if c.ClientID == "" {
		return fmt.Errorf("google oauth client id is missing (set MERHAB_MAIL_GOOGLE_CLIENT_ID or --client-id)")
	}
	return nil
}

type Token struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	TokenType    string    `json:"token_type,omitempty"`
	Expiry       time.Time `json:"expiry,omitempty"`
}

func (t Token) Valid() bool {
	return strings.TrimSpace(t.AccessToken) != "" && time.Now().Add(30*time.Second).Before(t.Expiry)
}

func Login(ctx context.Context, cfg Config, accountEmail string) (Token, error) {
	if err := cfg.Validate(); err != nil {
		return Token{}, err
	}
	verifier, err := randomString(48)
	if err != nil {
		return Token{}, err
	}
	state, err := randomString(24)
	if err != nil {
		return Token{}, err
	}
	challenge := codeChallenge(verifier)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return Token{}, fmt.Errorf("listen oauth callback: %w", err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/oauth/callback", port)

	codeCh := make(chan string, 1)
	errCh := make(chan error, 1)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/oauth/callback" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("state") != state {
			errCh <- fmt.Errorf("oauth state mismatch")
			http.Error(w, "state mismatch", http.StatusBadRequest)
			return
		}
		if e := r.URL.Query().Get("error"); e != "" {
			msg := e
			if d := r.URL.Query().Get("error_description"); d != "" {
				msg += ": " + d
			}
			errCh <- fmt.Errorf("oauth error: %s", msg)
			http.Error(w, "authorization failed", http.StatusBadRequest)
			return
		}
		code := r.URL.Query().Get("code")
		if strings.TrimSpace(code) == "" {
			errCh <- fmt.Errorf("oauth code missing")
			http.Error(w, "missing code", http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, "<html><body><h3>merhab-mail authorized.</h3><p>You can close this window.</p></body></html>")
		codeCh <- code
	})}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Shutdown(context.Background()) }()

	authURL := buildAuthURL(cfg.ClientID, redirectURI, state, challenge, accountEmail)
	if err := openBrowser(authURL); err != nil {
		fmt.Fprintln(os.Stderr, "Open this URL to authorize:")
		fmt.Fprintln(os.Stderr, authURL)
	} else {
		fmt.Fprintln(os.Stderr, "Opened browser for Google authorization...")
	}

	var code string
	select {
	case code = <-codeCh:
	case err := <-errCh:
		return Token{}, err
	case <-ctx.Done():
		return Token{}, ctx.Err()
	case <-time.After(5 * time.Minute):
		return Token{}, fmt.Errorf("oauth login timed out")
	}

	tok, err := exchangeCode(ctx, cfg, code, redirectURI, verifier)
	if err != nil {
		return Token{}, err
	}
	if strings.TrimSpace(tok.RefreshToken) == "" {
		return Token{}, fmt.Errorf("no refresh token received; remove app access in Google Account and retry")
	}
	return tok, nil
}

func Refresh(ctx context.Context, cfg Config, refreshToken string) (Token, error) {
	if err := cfg.Validate(); err != nil {
		return Token{}, err
	}
	form := url.Values{}
	form.Set("client_id", cfg.ClientID)
	if cfg.ClientSecret != "" {
		form.Set("client_secret", cfg.ClientSecret)
	}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", refreshToken)
	return tokenRequest(ctx, form)
}

func exchangeCode(ctx context.Context, cfg Config, code, redirectURI, verifier string) (Token, error) {
	form := url.Values{}
	form.Set("client_id", cfg.ClientID)
	if cfg.ClientSecret != "" {
		form.Set("client_secret", cfg.ClientSecret)
	}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("code_verifier", verifier)
	return tokenRequest(ctx, form)
}

func tokenRequest(ctx context.Context, form url.Values) (Token, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return Token{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return Token{}, fmt.Errorf("oauth token request: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Token{}, fmt.Errorf("oauth token request failed: %s", strings.TrimSpace(string(body)))
	}
	var raw struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int64  `json:"expires_in"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return Token{}, fmt.Errorf("parse oauth token: %w", err)
	}
	if strings.TrimSpace(raw.AccessToken) == "" {
		return Token{}, fmt.Errorf("oauth token response missing access_token")
	}
	expiry := time.Now().Add(time.Duration(raw.ExpiresIn) * time.Second)
	if raw.ExpiresIn <= 0 {
		expiry = time.Now().Add(55 * time.Minute)
	}
	return Token{AccessToken: raw.AccessToken, RefreshToken: raw.RefreshToken, TokenType: raw.TokenType, Expiry: expiry}, nil
}

func buildAuthURL(clientID, redirectURI, state, challenge, loginHint string) string {
	v := url.Values{}
	v.Set("client_id", clientID)
	v.Set("redirect_uri", redirectURI)
	v.Set("response_type", "code")
	v.Set("scope", GmailScope)
	v.Set("access_type", "offline")
	v.Set("prompt", "consent")
	v.Set("include_granted_scopes", "true")
	v.Set("state", state)
	v.Set("code_challenge", challenge)
	v.Set("code_challenge_method", "S256")
	if strings.TrimSpace(loginHint) != "" {
		v.Set("login_hint", strings.TrimSpace(loginHint))
	}
	return AuthURL + "?" + v.Encode()
}

func codeChallenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func randomString(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func openBrowser(u string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", u)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u)
	default:
		cmd = exec.Command("xdg-open", u)
	}
	return cmd.Start()
}
