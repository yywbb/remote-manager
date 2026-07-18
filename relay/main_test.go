package main

import (
	"bytes"
	"strings"
	"testing"

	"remote-manager/pkg/logger"
)

func TestBuildListenAddress(t *testing.T) {
	tests := []struct {
		name          string
		listenAddress string
		port          int
		want          string
	}{
		{name: "default remains wildcard", port: 8851, want: ":8851"},
		{name: "loopback", listenAddress: "127.0.0.1", port: 8851, want: "127.0.0.1:8851"},
		{name: "IPv6 loopback", listenAddress: "::1", port: 8851, want: "[::1]:8851"},
		{name: "bracketed IPv6 loopback", listenAddress: "[::1]", port: 8851, want: "[::1]:8851"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := buildListenAddress(tt.listenAddress, tt.port); got != tt.want {
				t.Fatalf("buildListenAddress(%q, %d) = %q, want %q", tt.listenAddress, tt.port, got, tt.want)
			}
		})
	}
}

func TestRequireAPIKeyAcceptsConfiguredSecret(t *testing.T) {
	const secret = "configured-secret"
	got, err := requireAPIKey(secret)
	if err != nil {
		t.Fatalf("requireAPIKey() error = %v", err)
	}
	if got != secret {
		t.Fatalf("requireAPIKey() = %q, want configured key", got)
	}
}

func TestRequireAPIKeyRejectsMissingSecret(t *testing.T) {
	if _, err := requireAPIKey(""); err == nil || !strings.Contains(err.Error(), "API key is required") {
		t.Fatalf("requireAPIKey() error = %v, want missing-key error", err)
	}
}

func TestRelayStartupLogDoesNotContainAPIKeyField(t *testing.T) {
	var output bytes.Buffer
	log := logger.New(&logger.Config{Level: logger.INFO, Output: &output, JSONMode: true})

	logRelayStartup(log, "127.0.0.1:8851", true, "server.crt")
	got := output.String()
	if strings.Contains(got, "api_key") {
		t.Fatalf("startup log contains api_key field: %q", got)
	}
	if !strings.Contains(got, `"listen_address":"127.0.0.1:8851"`) {
		t.Fatalf("startup log does not identify listen address: %q", got)
	}
}
