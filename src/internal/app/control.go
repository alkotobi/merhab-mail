package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"merhabmail/internal/config"
)

const ControlFile = "ui-endpoint.json"

type ControlEndpoint struct {
	Port  int    `json:"port"`
	Token string `json:"token"`
}

func NewControlToken() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func ControlPath(cfg *config.Config) string {
	return filepath.Join(cfg.Dir, ControlFile)
}

func WriteControlEndpoint(cfg *config.Config, port int, token string) error {
	data, err := json.Marshal(ControlEndpoint{Port: port, Token: token})
	if err != nil {
		return err
	}
	return os.WriteFile(ControlPath(cfg), data, config.FileMode)
}

func RemoveControlEndpoint(cfg *config.Config) error {
	err := os.Remove(ControlPath(cfg))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func NotifyGUI(ctx context.Context, cfg *config.Config, payload map[string]any) error {
	data, err := os.ReadFile(ControlPath(cfg))
	if err != nil {
		return err
	}
	var endpoint ControlEndpoint
	if err := json.Unmarshal(data, &endpoint); err != nil {
		return err
	}
	if endpoint.Port < 1 || endpoint.Token == "" {
		return fmt.Errorf("invalid GUI endpoint")
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/_mail/control", endpoint.Port)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+endpoint.Token)
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("GUI control returned %s", resp.Status)
	}
	return nil
}
