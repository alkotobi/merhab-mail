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
	"merhabmail/internal/debug"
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
	path := ControlPath(cfg)
	if err := os.WriteFile(path, data, config.FileMode); err != nil {
		return err
	}
	debug.Info("control", "endpoint written path=%s port=%d", path, port)
	return nil
}

func RemoveControlEndpoint(cfg *config.Config) error {
	path := ControlPath(cfg)
	err := os.Remove(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err == nil {
		debug.Info("control", "endpoint removed path=%s", path)
	}
	return err
}

func NotifyGUI(ctx context.Context, cfg *config.Config, payload map[string]any) error {
	action, _ := payload["action"].(string)
	data, err := os.ReadFile(ControlPath(cfg))
	if err != nil {
		debug.Warn("control", "notify gui skipped action=%s reason=missing_endpoint err=%v", action, err)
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
	debug.Info("control", "notify gui action=%s port=%d", action, endpoint.Port)
	resp, err := client.Do(req)
	if err != nil {
		debug.Error("control", "notify gui failed action=%s err=%v", action, err)
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		debug.Error("control", "notify gui bad status action=%s status=%s", action, resp.Status)
		return fmt.Errorf("GUI control returned %s", resp.Status)
	}
	debug.Info("control", "notify gui ok action=%s status=%s", action, resp.Status)
	return nil
}
