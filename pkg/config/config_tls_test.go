package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadRelayConfigTLS(t *testing.T) {
	t.Setenv("RELAY_TLS_ENABLED", "")
	t.Setenv("RELAY_TLS_CERT", "")
	t.Setenv("RELAY_TLS_KEY", "")

	configPath := filepath.Join(t.TempDir(), "relay.json")
	configJSON := []byte(`{
  "port": 443,
  "tls": {
    "enabled": true,
    "cert_file": "/etc/remote-manager/tls/fullchain.pem",
    "key_file": "/etc/remote-manager/tls/privkey.pem"
  }
}`)
	if err := os.WriteFile(configPath, configJSON, 0o600); err != nil {
		t.Fatalf("write relay config: %v", err)
	}

	cfg, err := LoadRelayConfig(configPath)
	if err != nil {
		t.Fatalf("LoadRelayConfig() failed: %v", err)
	}
	if cfg.Port != 443 {
		t.Fatalf("port = %d, want 443", cfg.Port)
	}
	if !cfg.TLS.Enabled {
		t.Fatal("TLS enabled = false, want true")
	}
	if cfg.TLS.CertFile != "/etc/remote-manager/tls/fullchain.pem" {
		t.Fatalf("cert file = %q", cfg.TLS.CertFile)
	}
	if cfg.TLS.KeyFile != "/etc/remote-manager/tls/privkey.pem" {
		t.Fatalf("key file = %q", cfg.TLS.KeyFile)
	}
}

func TestLoadRelayConfigRejectsIncompleteTLS(t *testing.T) {
	t.Setenv("RELAY_TLS_ENABLED", "")
	t.Setenv("RELAY_TLS_CERT", "")
	t.Setenv("RELAY_TLS_KEY", "")

	tests := []struct {
		name      string
		tlsConfig string
		wantError string
	}{
		{
			name:      "missing certificate",
			tlsConfig: `"enabled": true, "key_file": "privkey.pem"`,
			wantError: "cert_file not specified",
		},
		{
			name:      "missing private key",
			tlsConfig: `"enabled": true, "cert_file": "fullchain.pem"`,
			wantError: "key_file not specified",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			configPath := filepath.Join(t.TempDir(), "relay.json")
			configJSON := []byte(`{"port": 443, "tls": {` + test.tlsConfig + `}}`)
			if err := os.WriteFile(configPath, configJSON, 0o600); err != nil {
				t.Fatalf("write relay config: %v", err)
			}

			_, err := LoadRelayConfig(configPath)
			if err == nil || !strings.Contains(err.Error(), test.wantError) {
				t.Fatalf("LoadRelayConfig() error = %v, want error containing %q", err, test.wantError)
			}
		})
	}
}

func TestClientConfigsPreserveHTTPSRelayURL(t *testing.T) {
	t.Setenv("AGENT_SERVER", "")
	t.Setenv("CLI_SERVER", "")

	const relayURL = "https://relay.svc.example.test"

	t.Run("agent", func(t *testing.T) {
		configPath := filepath.Join(t.TempDir(), "agent.json")
		if err := os.WriteFile(configPath, []byte(`{"server":"`+relayURL+`"}`), 0o600); err != nil {
			t.Fatalf("write agent config: %v", err)
		}
		cfg, err := LoadAgentConfig(configPath)
		if err != nil {
			t.Fatalf("LoadAgentConfig() failed: %v", err)
		}
		if cfg.Server != relayURL {
			t.Fatalf("agent server = %q, want %q", cfg.Server, relayURL)
		}
	})

	t.Run("cli", func(t *testing.T) {
		configPath := filepath.Join(t.TempDir(), "cli.json")
		if err := os.WriteFile(configPath, []byte(`{"server":"`+relayURL+`"}`), 0o600); err != nil {
			t.Fatalf("write CLI config: %v", err)
		}
		cfg, err := LoadCLIConfig(configPath)
		if err != nil {
			t.Fatalf("LoadCLIConfig() failed: %v", err)
		}
		if cfg.Server != relayURL {
			t.Fatalf("CLI server = %q, want %q", cfg.Server, relayURL)
		}
	})
}
