package voltshare

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateBackendURL(t *testing.T) {
	tests := []struct {
		url   string
		valid bool
	}{
		{"https://project.supabase.co", true},
		{"https://project.supabase.co/", true},
		{"https://example.com:8443", true},
		{"http://localhost:54321", true},
		{"http://127.0.0.1:8000", true},
		{"http://backend.test", true},
		{"http://kong.internal:8000", true},
		{"http://KONG.INTERNAL", true},
		{"http://example.com", false},
		{"http://127.0.0.1.example.com", false},
		{"http://test", false},
		{"http://example.test.com", false},
		{"http://[::1]:8000", false},
		{"ftp://example.com", false},
		{"https://user:pass@example.com", false},
		{"https://example.com?x=1", false},
		{"https://example.com#x", false},
		{"https://", false},
		{"example.com", false},
		{"", false},
	}

	for _, tc := range tests {
		t.Run(tc.url, func(t *testing.T) {
			err := ValidateBackendURL(tc.url)
			if tc.valid {
				assert.NoError(t, err)
			} else {
				assert.Error(t, err)
			}
		})
	}
}

func TestClientRequest(t *testing.T) {
	var received *http.Request
	var receivedBody map[string]any

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received = r
		_ = json.NewDecoder(r.Body).Decode(&receivedBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"linked":true,"chargepointId":"cp-1","commands":[{"commandId":"c1","method":"GET","path":"/api/state","body":null}]}`))
	}))
	defer server.Close()

	client, err := NewClient(server.URL+"/", "anon-key", "0.319.1")
	require.NoError(t, err)

	poll, err := client.Poll(context.Background(), "VS-0123456789AB", "secret-value")
	require.NoError(t, err)

	assert.Equal(t, http.MethodPost, received.Method)
	assert.Equal(t, "/rest/v1/rpc/controller_poll", received.URL.Path)
	assert.Equal(t, "anon-key", received.Header.Get("apikey"))
	assert.Equal(t, "Bearer anon-key", received.Header.Get("Authorization"))
	assert.Equal(t, "application/json", received.Header.Get("Content-Type"))
	assert.Equal(t, "voltshare-evcc/0.319.1", received.Header.Get("User-Agent"))

	assert.Equal(t, "VS-0123456789AB", receivedBody["p_controller_id"])
	assert.Equal(t, "secret-value", receivedBody["p_secret"])
	assert.Equal(t, "0.319.1", receivedBody["p_evcc_version"])

	assert.True(t, poll.Linked)
	assert.Equal(t, "cp-1", poll.ChargepointID)
	require.Len(t, poll.Commands, 1)
	assert.Equal(t, "c1", poll.Commands[0].CommandID)
	assert.Equal(t, "/api/state", poll.Commands[0].Path)
}

func TestClientVoidAndResults(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rest/v1/rpc/controller_register":
			w.WriteHeader(http.StatusNoContent)
		case "/rest/v1/rpc/controller_set_pairing_code":
			_, _ = w.Write([]byte(`{"expiresAt":"2026-11-26T10:30:00Z"}`))
		case "/rest/v1/rpc/controller_sync_sessions":
			_, _ = w.Write([]byte(`{"stored":2}`))
		default:
			_, _ = w.Write([]byte(`null`))
		}
	}))
	defer server.Close()

	client, err := NewClient(server.URL, "anon", "1")
	require.NoError(t, err)

	ctx := context.Background()
	require.NoError(t, client.Register(ctx, "id", "secret"))

	expiresAt, err := client.SetPairingCode(ctx, "id", "secret", "ABCD1234")
	require.NoError(t, err)
	assert.Equal(t, time.Date(2026, 11, 26, 10, 30, 0, 0, time.UTC), expiresAt.UTC())

	stored, err := client.SyncSessions(ctx, "id", "secret", []json.RawMessage{json.RawMessage(`{"id":1}`), json.RawMessage(`{"id":2}`)})
	require.NoError(t, err)
	assert.Equal(t, 2, stored)

	require.NoError(t, client.ReportState(ctx, "id", "secret", json.RawMessage(`{"a":1}`)))
	require.NoError(t, client.CompleteCommand(ctx, "id", "secret", "c1", 200, json.RawMessage(`{}`)))
}

func TestClientErrorCodes(t *testing.T) {
	tests := []struct {
		status int
		body   string
		code   string
	}{
		{http.StatusBadRequest, `{"code":"P0001","message":"controller_exists","details":null}`, "controller_exists"},
		{http.StatusBadRequest, `{"message":"invalid_device"}`, "invalid_device"},
		{http.StatusNotFound, `not json`, "http_404"},
		{http.StatusInternalServerError, ``, "http_500"},
		{http.StatusBadRequest, `{"message":""}`, "http_400"},
		{http.StatusBadRequest, `{"message":"` + strings.Repeat("x", 1000) + `"}`, strings.Repeat("x", maxErrorLength)},
	}

	for _, tc := range tests {
		t.Run(tc.code, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer server.Close()

			client, err := NewClient(server.URL, "anon", "1")
			require.NoError(t, err)

			err = client.Register(context.Background(), "id", "secret")
			var rpcErr *RPCError
			require.ErrorAs(t, err, &rpcErr)
			assert.Equal(t, tc.status, rpcErr.Status)
			assert.Equal(t, tc.code, rpcErr.Code)
			assert.Equal(t, tc.code, err.Error())
		})
	}
}

func TestClientRejectsInvalidURL(t *testing.T) {
	_, err := NewClient("http://example.com", "anon", "1")
	assert.Error(t, err)
}

func TestClientDoesNotFollowRedirects(t *testing.T) {
	followed := false
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		followed = true
	}))
	defer target.Close()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer server.Close()

	client, err := NewClient(server.URL, "anon", "1")
	require.NoError(t, err)

	err = client.Register(context.Background(), "id", "secret")
	assert.True(t, hasCode(err, "http_307"))
	assert.False(t, followed)
}
