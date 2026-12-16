package server_test

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"testing"
	"time"

	"github.com/phillarmonic/parlando-lsp/internal/version"
	"github.com/phillarmonic/parlando-lsp/protocol"
	"github.com/phillarmonic/parlando-lsp/server"
)

func TestNewValidatesOptions(t *testing.T) {
	tests := []struct {
		checkErr func(t *testing.T, err error)
		name     string
		options  server.Options
	}{
		{
			name:    "missing name",
			options: server.Options{},
			checkErr: func(t *testing.T, err error) {
				if !errors.Is(err, server.ErrInvalidOptions) {
					t.Fatalf("New error = %v, want ErrInvalidOptions", err)
				}
			},
		},
		{
			name: "unknown profile",
			options: server.Options{
				Name:    "test",
				Profile: protocol.Profile("3.16"),
			},
			checkErr: func(t *testing.T, err error) {
				if !errors.Is(err, server.ErrInvalidOptions) || !errors.Is(err, protocol.ErrUnknownProfile) {
					t.Fatalf("New error = %v, want ErrInvalidOptions and ErrUnknownProfile", err)
				}
			},
		},
		{
			name: "negative timeout",
			options: server.Options{
				Name:    "test",
				Timeout: -time.Millisecond,
			},
			checkErr: func(t *testing.T, err error) {
				if !errors.Is(err, server.ErrInvalidOptions) {
					t.Fatalf("New error = %v, want ErrInvalidOptions", err)
				}
			},
		},
		{
			name: "unsupported version",
			options: server.Options{
				Name:             "test",
				ProtocolVersions: []protocol.Version{protocol.Version("3.16")},
			},
			checkErr: func(t *testing.T, err error) {
				if !errors.Is(err, server.ErrInvalidOptions) {
					t.Fatalf("New error = %v, want ErrInvalidOptions", err)
				}
			},
		},
		{
			name: "duplicate version",
			options: server.Options{
				Name:             "test",
				ProtocolVersions: []protocol.Version{protocol.V317, protocol.V317},
			},
			checkErr: func(t *testing.T, err error) {
				if !errors.Is(err, server.ErrInvalidOptions) {
					t.Fatalf("New error = %v, want ErrInvalidOptions", err)
				}
			},
		},
		{
			name: "contradictory profile and versions",
			options: server.Options{
				Name:             "test",
				Profile:          protocol.Profile318,
				ProtocolVersions: []protocol.Version{protocol.V317},
			},
			checkErr: func(t *testing.T, err error) {
				if !errors.Is(err, server.ErrInvalidOptions) {
					t.Fatalf("New error = %v, want ErrInvalidOptions", err)
				}
			},
		},
		{
			name: "negative method timeout",
			options: server.Options{
				Name: "test",
				MethodTimeouts: map[string]time.Duration{
					"textDocument/hover": -time.Millisecond,
				},
			},
			checkErr: func(t *testing.T, err error) {
				if !errors.Is(err, server.ErrInvalidOptions) {
					t.Fatalf("New error = %v, want ErrInvalidOptions", err)
				}
			},
		},
		{
			name: "empty method timeout key",
			options: server.Options{
				Name: "test",
				MethodTimeouts: map[string]time.Duration{
					"": time.Second,
				},
			},
			checkErr: func(t *testing.T, err error) {
				if !errors.Is(err, server.ErrInvalidOptions) {
					t.Fatalf("New error = %v, want ErrInvalidOptions", err)
				}
			},
		},
		{
			name: "negative process poll interval",
			options: server.Options{
				Name:                "test",
				ProcessPollInterval: -time.Millisecond,
			},
			checkErr: func(t *testing.T, err error) {
				if !errors.Is(err, server.ErrInvalidOptions) {
					t.Fatalf("New error = %v, want ErrInvalidOptions", err)
				}
			},
		},
		{
			name: "nil middleware",
			options: server.Options{
				Name:       "test",
				Middleware: []server.Middleware{nil},
			},
			checkErr: func(t *testing.T, err error) {
				if !errors.Is(err, server.ErrInvalidOptions) {
					t.Fatalf("New error = %v, want ErrInvalidOptions", err)
				}
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := server.New(test.options)
			if err == nil {
				t.Fatalf("New(%+v) succeeded, want error", test.options)
			}
			test.checkErr(t, err)
		})
	}
}

func TestNewAppliesDefaultVersion(t *testing.T) {
	h := startHarness(t, newTestServer(t, server.Options{Name: "default-version"}))
	defer h.close(t)
	result := initializeSession(t, h, minimalInitialize)
	if !containsBytes(result, `"version":"`+version.Version+`"`) {
		t.Fatalf("initialize result = %s, want default version %s", result, version.Version)
	}
	if !containsBytes(result, `"name":"default-version"`) {
		t.Fatalf("initialize result = %s, want server name", result)
	}
}

func TestServeRejectsInvalidConnections(t *testing.T) {
	srv := newTestServer(t, server.Options{Name: "test"})
	if err := srv.Serve(context.Background(), nil); !errors.Is(err, server.ErrInvalidConnection) {
		t.Fatalf("Serve(nil) = %v, want ErrInvalidConnection", err)
	}
	var conn *server.Server
	if err := conn.Serve(context.Background(), nil); err == nil {
		t.Fatalf("nil server Serve succeeded, want error")
	}
}

func containsBytes(value jsontext.Value, wanted string) bool {
	return len(value) >= len(wanted) && stringContains(string(value), wanted)
}

func stringContains(haystack, needle string) bool {
	for index := 0; index+len(needle) <= len(haystack); index++ {
		if haystack[index:index+len(needle)] == needle {
			return true
		}
	}
	return false
}
