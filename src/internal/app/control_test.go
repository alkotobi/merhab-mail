package app

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"merhabmail/internal/config"
)

func TestControlEndpointRoundTrip(t *testing.T) {
	cfg := &config.Config{Dir: t.TempDir()}
	token, err := NewControlToken()
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteControlEndpoint(cfg, 4321, token); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(ControlPath(cfg))
	if err != nil {
		t.Fatal(err)
	}
	var endpoint ControlEndpoint
	if err := json.Unmarshal(data, &endpoint); err != nil {
		t.Fatal(err)
	}
	if endpoint.Port != 4321 || endpoint.Token != token {
		t.Fatalf("endpoint = %+v", endpoint)
	}
	if err := RemoveControlEndpoint(cfg); err != nil {
		t.Fatal(err)
	}
	if err := NotifyGUI(context.Background(), cfg, map[string]any{"action": "changed"}); err == nil {
		t.Fatal("expected NotifyGUI to fail after endpoint removal")
	}
}
