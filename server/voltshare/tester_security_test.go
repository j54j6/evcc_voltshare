package voltshare

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTesterClassifyBypassAttempts(t *testing.T) {
	tests := []struct {
		method string
		target string
		tier   Tier
	}{
		{"GET", "/API/state", TierDenied},
		{"GET", "/api/State", TierDenied},
		{"GET", "/Api/auth/status", TierDenied},
		{"POST", "/API/AUTH/password", TierDenied},
		{"Post", "/api/loadpoints/1/mode/pv", TierDenied},
		{"GET ", "/api/state", TierDenied},
		{"", "/api/state", TierDenied},

		{"GET", "//api/state", TierDenied},
		{"GET", "/api///state", TierDenied},
		{"GET", "/api/./state", TierDenied},
		{"GET", "/api/x/../state", TierDenied},
		{"GET", "/api/state/.", TierDenied},
		{"GET", "/api/state/..", TierDenied},
		{"GET", "/api/config/devices/charger/..", TierDenied},
		{"GET", "/api/config/devices/charger/.", TierDenied},
		{"PUT", "/api/config/devices/charger/1/", TierDenied},
		{"POST", "/api/loadpoints/1/mode/pv/", TierDenied},
		{"GET", "/api/config/service/x/..", TierDenied},
		{"GET", "/api/config/service/x/../../../auth/status", TierDenied},

		{"GET", "/api/%61uth/status", TierDenied},
		{"GET", "/api/state%3Fx", TierDenied},
		{"GET", "/api/config/%76oltshare", TierDenied},
		{"POST", "/api/vehicles/%252e%252e/db/reset", TierDenied},
		{"GET", "/api/state?x=%2F", TierDenied},
		{"GET", "/api/state?x=a b", TierDenied},
		{"GET", "/api/ſtate", TierDenied},
		{"GET", "/api/state\x00", TierDenied},
		{"GET", "/api/state\t", TierDenied},
		{"GET", "/api/state\r\nX-Admin-Password: x", TierDenied},
		{"GET", "/api/config/service/a;b", TierDenied},
		{"GET", "http://127.0.0.1/api/state", TierDenied},
		{"GET", "@evil.com/api/state", TierDenied},

		{"POST", "/api/loadpoints/1/mode/pv?", TierDenied},
		{"PUT", "/api/session/1?_method=GET", TierDenied},
		{"DELETE", "/api/config/devices/meter/1?x", TierDenied},
		{"GET", "/api/state?_method=DELETE", TierRead},
		{"GET", "/api/state?x=//", TierRead},

		{"GET", "/api/authx", TierDenied},
		{"GET", "/api/dbx", TierDenied},
		{"GET", "/api/system/logs", TierDenied},
		{"GET", "/api/config/remoteclients", TierDenied},
		{"POST", "/api/config/voltshare/pairingcode", TierDenied},
		{"GET", "/api/config/evcc.yaml?x=1", TierDenied},
		{"GET", "/api/config/mcp/x", TierDenied},
		{"GET", "/api/config/service/auth/redirecturi", TierDenied},

		{"POST", "/api/config/devices/charger", TierConfig},
		{"POST", "/api/config/devices/charger1", TierDenied},
		{"PUT", "/api/config/devices/charger/1.2", TierConfig},
		{"PATCH", "/api/config/devices/charger/1", TierDenied},
		{"PATCH", "/api/config/site", TierDenied},
		{"DELETE", "/api/config/site", TierDenied},
		{"GET", "/api/config/sponsortoken", TierDenied},
		{"PUT", "/api/system/shutdown", TierDenied},
		{"POST", "/api/system/shutdown/now", TierDenied},
		{"POST", "/api/config/interval/x", TierDenied},
	}

	for _, tc := range tests {
		t.Run(tc.method+" "+tc.target, func(t *testing.T) {
			assert.Equal(t, tc.tier, Classify(tc.method, tc.target))
		})
	}
}

func TestTesterClassifyVeryLongInput(t *testing.T) {
	long := "/api/config/service/" + strings.Repeat("a", 1<<20)
	assert.Equal(t, TierDenied, Classify("GET", long))

	query := "/api/state?" + strings.Repeat("a", 1<<20)
	assert.Equal(t, TierDenied, Classify("GET", query))

	vehicle := "/api/vehicles/" + strings.Repeat("v", maxPathLength) + "/mode/pv"
	assert.Equal(t, TierDenied, Classify("POST", vehicle))
}

func TestTesterValidateBackendURL(t *testing.T) {
	tests := []struct {
		url string
		ok  bool
	}{
		{"https://abc.supabase.co", true},
		{"https://abc.supabase.co/", true},
		{"HTTPS://abc.supabase.co", true},
		{"http://localhost:54321", true},
		{"http://LOCALHOST:54321", true},
		{"http://127.0.0.1:54321", true},
		{"http://kong.internal:8000", true},
		{"http://backend.test", true},

		{"http://example.com", false},
		{"HTTP://example.com", false},
		{"http://localhost.evil.com", false},
		{"http://127.0.0.1.nip.io", false},
		{"http://evil.test.com", false},
		{"http://127.0.0.2", false},
		{"http://[::1]:54321", false},
		{"http://0.0.0.0", false},
		{"http://evil.com#.test", false},
		{"http://evil.com?.test", false},
		{"http://localhost@evil.com", false},
		{"http://evil.com:80@localhost", false},
		{"http://user:pass@localhost", false},
		{"//evil.com", false},
		{"evil.com", false},
		{"ftp://evil.com", false},
		{"ws://localhost", false},
		{"https://", false},
		{"", false},
		{"javascript:alert(1)", false},
		{"https:evil.com", false},
	}

	for _, tc := range tests {
		t.Run(tc.url, func(t *testing.T) {
			err := ValidateBackendURL(tc.url)
			if tc.ok {
				assert.NoError(t, err)
			} else {
				assert.Error(t, err)
			}
		})
	}
}

type headerCapture struct {
	headers http.Header
	host    string
	remote  string
	cookies []*http.Cookie
}

func TestTesterExecutorSendsOnlyExpectedHeaders(t *testing.T) {
	var captured headerCapture
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured = headerCapture{headers: r.Header.Clone(), host: r.Host, remote: r.RemoteAddr, cookies: r.Cookies()}
		_, _ = w.Write([]byte(`{}`))
	})

	var lifetimes []time.Duration
	token := func(lifetime time.Duration) (string, error) {
		lifetimes = append(lifetimes, lifetime)
		return "jwt-value", nil
	}

	executor := NewExecutor(handler, token, authNotDisabled, noScript)
	result := executor.Execute("POST", "/api/loadpoints/1/mode/pv", json.RawMessage(`{"a":1}`), true)
	require.Equal(t, http.StatusOK, result.Status)

	assert.Equal(t, []time.Duration{time.Minute}, lifetimes)
	assert.Equal(t, "127.0.0.1", captured.host)
	assert.Empty(t, captured.headers.Get("X-Admin-Password"))
	assert.Empty(t, captured.headers.Get("Authorization"))
	assert.Empty(t, captured.headers.Get("X-HTTP-Method-Override"))
	assert.Equal(t, "application/json", captured.headers.Get("Content-Type"))

	require.Len(t, captured.cookies, 1)
	assert.Equal(t, "auth", captured.cookies[0].Name)
	assert.Equal(t, "jwt-value", captured.cookies[0].Value)

	allowed := map[string]bool{"Content-Type": true, "Cookie": true}
	for name := range captured.headers {
		assert.True(t, allowed[name], "unexpected header %s", name)
	}
}

func TestTesterExecutorOddBodies(t *testing.T) {
	var bodies []string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(body))
		_, _ = w.Write([]byte("\xff\xfe not utf8"))
	})

	executor := NewExecutor(handler, testTokenFunc, authNotDisabled, noScript)

	for _, body := range []string{``, `null`, ` null `, `"x"`, `123`, `[1,2]`, `{"nested":{"deep":[[[]]]}}`, `true`} {
		result := executor.Execute("PUT", "/api/session/1", json.RawMessage(body), true)
		assert.Equal(t, http.StatusOK, result.Status, body)
		assert.True(t, json.Valid(result.Body), body)
	}

	assert.Equal(t, []string{"", "", "", `"x"`, `123`, `[1,2]`, `{"nested":{"deep":[[[]]]}}`, `true`}, bodies)
}

func TestTesterExecutorBodyLimitBoundary(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	executor := NewExecutor(handler, testTokenFunc, authNotDisabled, noScript)

	exact := json.RawMessage(`"` + strings.Repeat("a", maxCommandBody-2) + `"`)
	assert.Equal(t, http.StatusNoContent, executor.Execute("PUT", "/api/session/1", exact, true).Status)

	over := json.RawMessage(`"` + strings.Repeat("a", maxCommandBody-1) + `"`)
	assert.Equal(t, http.StatusRequestEntityTooLarge, executor.Execute("PUT", "/api/session/1", over, true).Status)
}

func TestTesterExecutorConfigTierDisabled(t *testing.T) {
	touched := false
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		touched = true
	})
	executor := NewExecutor(handler, noToken(t), authNotDisabled, noScript)

	for _, call := range [][2]string{
		{"POST", "/api/config/devices/charger"},
		{"PUT", "/api/config/devices/charger/1"},
		{"DELETE", "/api/config/devices/charger/1"},
		{"POST", "/api/config/test/charger"},
		{"PUT", "/api/config/site"},
		{"POST", "/api/config/loadpoints"},
		{"POST", "/api/config/circuits"},
		{"POST", "/api/config/sponsortoken"},
		{"POST", "/api/system/shutdown"},
	} {
		result := executor.Execute(call[0], call[1], nil, false)
		assert.Equal(t, http.StatusForbidden, result.Status, call[1])
		assert.JSONEq(t, `{"error":"config_disabled"}`, string(result.Body), call[1])
	}

	result := executor.Execute("GET", "/api/auth/status", nil, false)
	assert.JSONEq(t, `{"error":"not_allowed"}`, string(result.Body))
	assert.False(t, touched)
}

func noToken(t *testing.T) func(time.Duration) (string, error) {
	return func(time.Duration) (string, error) {
		t.Fatal("unexpected token request")
		return "", nil
	}
}

func TestTesterPublishedStatusHasNoSecrets(t *testing.T) {
	resetEnvironment(t)
	backend, server := newFakeBackend(t)

	evcc := &fakeEvcc{sessions: `[]`}
	v := newTestVoltshare(t, evcc, nil)
	require.NoError(t, v.Configure(true, server.URL, "anon", true))

	require.Eventually(t, func() bool {
		return len(backend.snapshot().pairingCodes) == 1
	}, waitFor, tick)

	stored := v.currentSettings()
	code := backend.snapshot().pairingCodes[0]

	published, err := json.Marshal(v.ConfigStatus())
	require.NoError(t, err)
	assert.NotContains(t, string(published), stored.Secret)
	assert.NotContains(t, string(published), code)
	assert.NotContains(t, string(published), "anon")

	info, err := json.Marshal(v.Info())
	require.NoError(t, err)
	assert.NotContains(t, string(info), stored.Secret)
	assert.Contains(t, string(info), code)

	var decoded map[string]map[string]any
	require.NoError(t, json.Unmarshal(published, &decoded))
	assert.ElementsMatch(t, []string{"enabled", "backendUrl", "allowConfig", "managed"}, keysOf(decoded["config"]))
	for key := range decoded["status"] {
		assert.Contains(t, []string{"registered", "connected", "linked", "identityRejected", "controllerId", "lastPoll", "error"}, key)
	}
}

func keysOf(m map[string]any) []string {
	var result []string
	for key := range m {
		result = append(result, key)
	}
	return result
}
