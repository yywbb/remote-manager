package core

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestAgentConnectUsesTLSWebSocketForHTTPS(t *testing.T) {
	type observation struct {
		path       string
		tlsVersion uint16
		auth       Message
		err        error
	}

	observed := make(chan observation, 1)
	upgrader := websocket.Upgrader{}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		obs := observation{path: r.URL.Path}
		if r.TLS != nil {
			obs.tlsVersion = r.TLS.Version
		}

		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			obs.err = fmt.Errorf("upgrade websocket: %w", err)
			observed <- obs
			return
		}
		defer conn.Close()

		if err := conn.ReadJSON(&obs.auth); err != nil {
			obs.err = fmt.Errorf("read authentication: %w", err)
			observed <- obs
			return
		}
		observed <- obs

		if err := conn.WriteJSON(Message{Type: "connected"}); err != nil {
			return
		}
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}))
	defer server.Close()

	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	agent := NewAgent(&RuntimeConfig{
		ServerURL: server.URL,
		APIKey:    "test-api-key",
		ClientKey: "test-client-key",
		AgentID:   "test-agent",
		Tag:       "tls-test",
	}, nil)
	agent.dialer = &websocket.Dialer{
		HandshakeTimeout: 10 * time.Second,
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
			RootCAs:    roots,
		},
	}
	if err := agent.Connect(); err != nil {
		t.Fatalf("Connect() over HTTPS/WSS failed: %v", err)
	}
	defer agent.Conn.Close()

	select {
	case obs := <-observed:
		if obs.err != nil {
			t.Fatal(obs.err)
		}
		if obs.path != "/ws/agent" {
			t.Fatalf("websocket path = %q, want %q", obs.path, "/ws/agent")
		}
		if obs.tlsVersion < tls.VersionTLS12 {
			t.Fatalf("TLS version = 0x%x, want TLS 1.2 or newer", obs.tlsVersion)
		}
		if obs.auth.APIKey != "test-api-key" {
			t.Fatalf("API key = %q, want test API key", obs.auth.APIKey)
		}
		if obs.auth.ClientKey != "test-client-key" {
			t.Fatalf("client key = %q, want test client key", obs.auth.ClientKey)
		}
		if obs.auth.AgentID != "test-agent" {
			t.Fatalf("agent ID = %q, want %q", obs.auth.AgentID, "test-agent")
		}
		if obs.auth.Tag != "tls-test" {
			t.Fatalf("tag = %q, want %q", obs.auth.Tag, "tls-test")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for TLS websocket authentication")
	}
}
