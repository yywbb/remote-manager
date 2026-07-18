package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultRelayConfigKeepsWildcardListenBehavior(t *testing.T) {
	cfg := DefaultRelayConfig()
	if cfg.ListenAddress != "" {
		t.Fatalf("default listen address = %q, want empty wildcard address", cfg.ListenAddress)
	}
}

func TestLoadRelayConfigListenAddress(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "relay.json")
	if err := os.WriteFile(configPath, []byte(`{"listen_address":"127.0.0.1","port":8851}`), 0600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	t.Setenv("RELAY_LISTEN_ADDRESS", "")
	cfg, err := LoadRelayConfig(configPath)
	if err != nil {
		t.Fatalf("LoadRelayConfig() error = %v", err)
	}
	if cfg.ListenAddress != "127.0.0.1" {
		t.Fatalf("listen address = %q, want 127.0.0.1", cfg.ListenAddress)
	}
}

func TestRelayListenAddressEnvironmentOverridesConfig(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "relay.json")
	if err := os.WriteFile(configPath, []byte(`{"listen_address":"0.0.0.0","port":8851}`), 0600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	t.Setenv("RELAY_LISTEN_ADDRESS", "127.0.0.1")
	cfg, err := LoadRelayConfig(configPath)
	if err != nil {
		t.Fatalf("LoadRelayConfig() error = %v", err)
	}
	if cfg.ListenAddress != "127.0.0.1" {
		t.Fatalf("listen address = %q, want environment override 127.0.0.1", cfg.ListenAddress)
	}
}
