package main

import "testing"

func TestRemoteExitCode(t *testing.T) {
	tests := []struct {
		name   string
		result map[string]interface{}
		want   int
		ok     bool
	}{
		{name: "decoded success", result: map[string]interface{}{"returncode": float64(0)}, want: 0, ok: true},
		{name: "decoded failure", result: map[string]interface{}{"returncode": float64(17)}, want: 17, ok: true},
		{name: "native integer", result: map[string]interface{}{"returncode": 3}, want: 3, ok: true},
		{name: "missing", result: map[string]interface{}{}, want: 0, ok: false},
		{name: "unexpected type", result: map[string]interface{}{"returncode": "2"}, want: 0, ok: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := remoteExitCode(test.result)
			if got != test.want || ok != test.ok {
				t.Fatalf("remoteExitCode() = (%d, %v), want (%d, %v)", got, ok, test.want, test.ok)
			}
		})
	}
}

func TestProcessExitCode(t *testing.T) {
	for _, test := range []struct {
		remote int
		want   int
	}{
		{remote: 0, want: 1},
		{remote: -1, want: 1},
		{remote: 1, want: 1},
		{remote: 127, want: 127},
		{remote: 255, want: 255},
		{remote: 256, want: 1},
	} {
		if got := processExitCode(test.remote); got != test.want {
			t.Fatalf("processExitCode(%d) = %d, want %d", test.remote, got, test.want)
		}
	}
}

func TestRemoteResultError(t *testing.T) {
	tests := []struct {
		name   string
		result map[string]interface{}
		want   string
		ok     bool
	}{
		{name: "embedded error", result: map[string]interface{}{"error": "command timed out"}, want: "command timed out", ok: true},
		{name: "empty error", result: map[string]interface{}{"error": ""}, want: "", ok: false},
		{name: "missing", result: map[string]interface{}{}, want: "", ok: false},
		{name: "unexpected type", result: map[string]interface{}{"error": 1}, want: "", ok: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := remoteResultError(test.result)
			if got != test.want || ok != test.ok {
				t.Fatalf("remoteResultError() = (%q, %v), want (%q, %v)", got, ok, test.want, test.ok)
			}
		})
	}
}
