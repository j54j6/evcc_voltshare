package voltshare

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/mux"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testToken = "test-jwt"

type recordedRequest struct {
	method      string
	path        string
	query       string
	body        string
	cookie      string
	contentType string
	password    string
}

func newTestRouter(requests *[]recordedRequest) *mux.Router {
	router := mux.NewRouter()

	record := func(r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		cookie := ""
		if c, err := r.Cookie("auth"); err == nil {
			cookie = c.Value
		}
		*requests = append(*requests, recordedRequest{
			method:      r.Method,
			path:        r.URL.Path,
			query:       r.URL.RawQuery,
			body:        string(body),
			cookie:      cookie,
			contentType: r.Header.Get("Content-Type"),
			password:    r.Header.Get("X-Admin-Password"),
		})
	}

	requireCookie := func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			c, err := r.Cookie("auth")
			if err != nil || c.Value != testToken {
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}
			next(w, r)
		}
	}

	router.HandleFunc("/api/state", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		_, _ = w.Write([]byte(`{"loadpoints":[{"mode":"pv"}]}`))
	}).Methods(http.MethodGet)

	router.HandleFunc("/api/loadpoints/1/mode/{value}", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		_, _ = w.Write([]byte("plain text answer"))
	}).Methods(http.MethodPost)

	router.HandleFunc("/api/config/devices/{class}", requireCookie(func(w http.ResponseWriter, r *http.Request) {
		record(r)
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"id":7}`))
	})).Methods(http.MethodPost)

	router.HandleFunc("/api/system/shutdown", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		w.WriteHeader(http.StatusNoContent)
	}).Methods(http.MethodPost)

	router.HandleFunc("/api/gridsessions", func(w http.ResponseWriter, r *http.Request) {
		record(r)
		_, _ = w.Write([]byte(strings.Repeat("x", maxTextResponse+100)))
	}).Methods(http.MethodGet)

	router.PathPrefix("/").HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		record(r)
		_, _ = w.Write([]byte(`{"touched":true}`))
	})

	return router
}

func testTokenFunc(lifetime time.Duration) (string, error) {
	if lifetime != time.Minute {
		return "", errors.New("unexpected lifetime")
	}
	return testToken, nil
}

func authNotDisabled() bool {
	return false
}

func noScript(string, string, []byte) bool {
	return false
}

func TestExecutorScriptWithoutAuth(t *testing.T) {
	authDisabled := func() bool {
		return true
	}
	alwaysScript := func(string, string, []byte) bool {
		return true
	}
	body := json.RawMessage(`{"type":"custom","yaml":"power:\n  source: script\n  cmd: echo 1"}`)

	var requests []recordedRequest
	executor := NewExecutor(newTestRouter(&requests), testTokenFunc, authDisabled, alwaysScript)
	result := executor.Execute("POST", "/api/config/devices/meter", body, true)
	assert.Equal(t, http.StatusForbidden, result.Status)
	assert.JSONEq(t, `{"error":"script_not_allowed"}`, string(result.Body))
	assert.Empty(t, requests, "evcc must not be touched")

	result = executor.Execute("POST", "/api/loadpoints/1/mode/pv", nil, true)
	assert.Equal(t, http.StatusOK, result.Status, "only the config tier is checked")

	executor = NewExecutor(newTestRouter(&requests), testTokenFunc, authNotDisabled, alwaysScript)
	result = executor.Execute("POST", "/api/config/devices/meter", body, true)
	assert.Equal(t, http.StatusAccepted, result.Status, "with auth evcc itself asks for the admin password")

	executor = NewExecutor(newTestRouter(&requests), testTokenFunc, authDisabled, noScript)
	result = executor.Execute("POST", "/api/config/devices/meter", body, true)
	assert.Equal(t, http.StatusAccepted, result.Status)
}

func TestExecutorHandlerPanic(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("handler bug")
	})
	executor := NewExecutor(handler, testTokenFunc, authNotDisabled, noScript)

	result := executor.Execute("POST", "/api/loadpoints/1/mode/pv", nil, true)

	assert.Equal(t, http.StatusInternalServerError, result.Status)
	assert.JSONEq(t, `{"error":"handler_panic"}`, string(result.Body))
}

func TestExecutorJSONResponse(t *testing.T) {
	var requests []recordedRequest
	executor := NewExecutor(newTestRouter(&requests), testTokenFunc, authNotDisabled, noScript)

	result := executor.Execute("GET", "/api/state?jq=.loadpoints", nil, true)

	assert.Equal(t, http.StatusOK, result.Status)
	assert.JSONEq(t, `{"loadpoints":[{"mode":"pv"}]}`, string(result.Body))
	require.Len(t, requests, 1)
	assert.Equal(t, "/api/state", requests[0].path)
	assert.Equal(t, "jq=.loadpoints", requests[0].query)
	assert.Equal(t, testToken, requests[0].cookie)
	assert.Equal(t, "application/json", requests[0].contentType)
	assert.Empty(t, requests[0].password)
}

func TestExecutorTextResponse(t *testing.T) {
	var requests []recordedRequest
	executor := NewExecutor(newTestRouter(&requests), testTokenFunc, authNotDisabled, noScript)

	result := executor.Execute("POST", "/api/loadpoints/1/mode/pv", nil, false)

	assert.Equal(t, http.StatusOK, result.Status)
	assert.JSONEq(t, `{"text":"plain text answer"}`, string(result.Body))
}

func TestExecutorTruncatesText(t *testing.T) {
	var requests []recordedRequest
	executor := NewExecutor(newTestRouter(&requests), testTokenFunc, authNotDisabled, noScript)

	result := executor.Execute("GET", "/api/gridsessions", nil, true)

	var wrapped struct {
		Text string `json:"text"`
	}
	require.NoError(t, json.Unmarshal(result.Body, &wrapped))
	assert.Len(t, wrapped.Text, maxTextResponse)
}

func TestExecutorEmptyResponse(t *testing.T) {
	var requests []recordedRequest
	executor := NewExecutor(newTestRouter(&requests), testTokenFunc, authNotDisabled, noScript)

	result := executor.Execute("POST", "/api/system/shutdown", nil, true)

	assert.Equal(t, http.StatusNoContent, result.Status)
	assert.JSONEq(t, `{"text":""}`, string(result.Body))
}

func TestExecutorConfigWithCookie(t *testing.T) {
	var requests []recordedRequest
	executor := NewExecutor(newTestRouter(&requests), testTokenFunc, authNotDisabled, noScript)

	body := json.RawMessage(`{"type":"template","template":"demo-charger"}`)
	result := executor.Execute("POST", "/api/config/devices/charger", body, true)

	assert.Equal(t, http.StatusAccepted, result.Status)
	assert.JSONEq(t, `{"id":7}`, string(result.Body))
	require.Len(t, requests, 1)
	assert.Equal(t, string(body), requests[0].body)
	assert.Empty(t, requests[0].password)
}

func TestExecutorDenied(t *testing.T) {
	tests := []struct {
		method      string
		path        string
		allowConfig bool
		status      int
		body        string
	}{
		{"GET", "/api/auth/status", true, http.StatusForbidden, `{"error":"not_allowed"}`},
		{"GET", "/api/db/backup", true, http.StatusForbidden, `{"error":"not_allowed"}`},
		{"POST", "/api/config/voltshare/reset", true, http.StatusForbidden, `{"error":"not_allowed"}`},
		{"GET", "/api/config/service/../../auth/status", true, http.StatusForbidden, `{"error":"not_allowed"}`},
		{"POST", "/api/loadpoints/1/mode/pv?x=1", true, http.StatusForbidden, `{"error":"not_allowed"}`},
		{"POST", "/api/config/devices/charger", false, http.StatusForbidden, `{"error":"config_disabled"}`},
		{"POST", "/api/system/shutdown", false, http.StatusForbidden, `{"error":"config_disabled"}`},
	}

	for _, tc := range tests {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			var requests []recordedRequest
			executor := NewExecutor(newTestRouter(&requests), testTokenFunc, authNotDisabled, noScript)

			result := executor.Execute(tc.method, tc.path, nil, tc.allowConfig)

			assert.Equal(t, tc.status, result.Status)
			assert.JSONEq(t, tc.body, string(result.Body))
			assert.Empty(t, requests, "evcc must not be touched")
		})
	}
}

func TestExecutorControlAllowedWithoutConfig(t *testing.T) {
	var requests []recordedRequest
	executor := NewExecutor(newTestRouter(&requests), testTokenFunc, authNotDisabled, noScript)

	result := executor.Execute("POST", "/api/loadpoints/1/mode/pv", nil, false)

	assert.Equal(t, http.StatusOK, result.Status)
	assert.Len(t, requests, 1)
}

func TestExecutorBodyTooLarge(t *testing.T) {
	var requests []recordedRequest
	executor := NewExecutor(newTestRouter(&requests), testTokenFunc, authNotDisabled, noScript)

	body := json.RawMessage(`"` + strings.Repeat("a", maxCommandBody) + `"`)
	result := executor.Execute("POST", "/api/config/devices/charger", body, true)

	assert.Equal(t, http.StatusRequestEntityTooLarge, result.Status)
	assert.Empty(t, requests)
}

func TestExecutorTokenFailure(t *testing.T) {
	var requests []recordedRequest
	failing := func(time.Duration) (string, error) {
		return "", errors.New("no secret")
	}
	executor := NewExecutor(newTestRouter(&requests), failing, authNotDisabled, noScript)

	result := executor.Execute("GET", "/api/state", nil, true)

	assert.Equal(t, http.StatusInternalServerError, result.Status)
	assert.Empty(t, requests)
}

func TestExecutorNullBody(t *testing.T) {
	var requests []recordedRequest
	executor := NewExecutor(newTestRouter(&requests), testTokenFunc, authNotDisabled, noScript)

	executor.Execute("POST", "/api/loadpoints/1/mode/pv", json.RawMessage(`null`), false)

	require.Len(t, requests, 1)
	assert.Empty(t, requests[0].body)
}
