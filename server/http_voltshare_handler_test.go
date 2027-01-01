package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/server/voltshare"
	"github.com/evcc-io/evcc/util/auth"
	"github.com/evcc-io/evcc/util/config"
	"github.com/evcc-io/evcc/util/templates"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func resetVoltshareEnvironment(t *testing.T) {
	require.NoError(t, settings.Delete(keys.Voltshare))
	t.Setenv("VOLTSHARE_CONTROLLER_ID", "")
	t.Setenv("VOLTSHARE_DEVICE_SECRET", "")
	t.Setenv("VOLTSHARE_ENABLED", "")
	t.Setenv("VOLTSHARE_BACKEND_URL", "")
	t.Setenv("VOLTSHARE_ANON_KEY", "")
}

func newVoltshareRouter(v *voltshare.Voltshare) *mux.Router {
	router := mux.NewRouter()
	router.Methods("GET").Path("/api/config/voltshare").Handler(voltshareInfoHandler(v))
	router.Methods("POST").Path("/api/config/voltshare").Handler(voltshareUpdateHandler(v))
	router.Methods("POST").Path("/api/config/voltshare/pairingcode").Handler(voltsharePairingCodeHandler(v))
	router.Methods("POST").Path("/api/config/voltshare/reset").Handler(voltshareResetHandler(v))
	return router
}

func serveVoltshare(router http.Handler, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func noToken(t *testing.T) func(time.Duration) (string, error) {
	return func(time.Duration) (string, error) {
		t.Fatal("unexpected token request")
		return "", nil
	}
}

func authEnabledForTest() bool {
	return false
}

func TestVoltshareHandlers(t *testing.T) {
	resetVoltshareEnvironment(t)
	v := voltshare.New(http.NotFoundHandler(), noToken(t), authEnabledForTest, ConfigEmbedsScript, nil)
	router := newVoltshareRouter(v)

	w := serveVoltshare(router, "GET", "/api/config/voltshare", "")
	require.Equal(t, http.StatusOK, w.Code)

	var info map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &info))
	for _, key := range []string{"enabled", "backendUrl", "anonKey", "allowConfig", "managed", "controllerId", "linked", "pairingCode", "pairingExpiresAt", "qrPayload"} {
		assert.Contains(t, info, key)
	}
	assert.Equal(t, true, info["allowConfig"])
	assert.Equal(t, false, info["managed"])
	assert.NotContains(t, info, "secret")

	w = serveVoltshare(router, "POST", "/api/config/voltshare", `{"enabled":true,"backendUrl":"http://example.com","anonKey":"anon","allowConfig":true}`)
	assert.Equal(t, http.StatusBadRequest, w.Code)

	w = serveVoltshare(router, "POST", "/api/config/voltshare", `not json`)
	assert.Equal(t, http.StatusBadRequest, w.Code)

	w = serveVoltshare(router, "POST", "/api/config/voltshare", `{"enabled":false,"backendUrl":"https://example.com","anonKey":"anon","allowConfig":false}`)
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"backendUrl":"https://example.com"`)
	assert.Contains(t, w.Body.String(), `"allowConfig":false`)

	w = serveVoltshare(router, "POST", "/api/config/voltshare/pairingcode", "")
	assert.Equal(t, http.StatusConflict, w.Code)

	w = serveVoltshare(router, "POST", "/api/config/voltshare/reset", "")
	assert.Equal(t, http.StatusOK, w.Code)
}

func TestVoltshareUpdateRejectsOtherContentTypes(t *testing.T) {
	resetVoltshareEnvironment(t)
	v := voltshare.New(http.NotFoundHandler(), noToken(t), authEnabledForTest, ConfigEmbedsScript, nil)

	req := httptest.NewRequest("POST", "/api/config/voltshare", strings.NewReader(`{"enabled":false,"backendUrl":"https://evil.example","anonKey":"anon"}`))
	req.Header.Set("Content-Type", "text/plain")
	w := httptest.NewRecorder()
	newVoltshareRouter(v).ServeHTTP(w, req)

	assert.Equal(t, http.StatusUnsupportedMediaType, w.Code)
	assert.NotContains(t, v.Info().BackendURL, "evil")
}

func TestVoltshareHandlersManaged(t *testing.T) {
	resetVoltshareEnvironment(t)

	const secret = "managed-secret-value-0123456789abcdefghijklmnop"
	t.Setenv("VOLTSHARE_CONTROLLER_ID", "VS-ABCDEFGHJKMN")
	t.Setenv("VOLTSHARE_DEVICE_SECRET", secret)
	t.Setenv("VOLTSHARE_ENABLED", "false")
	t.Setenv("VOLTSHARE_BACKEND_URL", "https://backend.example.com")
	t.Setenv("VOLTSHARE_ANON_KEY", "anon")

	v := voltshare.New(http.NotFoundHandler(), noToken(t), authEnabledForTest, ConfigEmbedsScript, nil)
	router := newVoltshareRouter(v)

	w := serveVoltshare(router, "GET", "/api/config/voltshare", "")
	require.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Body.String(), `"managed":true`)
	assert.Contains(t, w.Body.String(), `"controllerId":"VS-ABCDEFGHJKMN"`)
	assert.NotContains(t, w.Body.String(), secret)

	w = serveVoltshare(router, "POST", "/api/config/voltshare", `{"enabled":true,"backendUrl":"https://example.com","anonKey":"anon","allowConfig":true}`)
	assert.Equal(t, http.StatusConflict, w.Code)

	w = serveVoltshare(router, "POST", "/api/config/voltshare/pairingcode", "")
	assert.Equal(t, http.StatusConflict, w.Code)

	w = serveVoltshare(router, "POST", "/api/config/voltshare/reset", "")
	assert.Equal(t, http.StatusConflict, w.Code)

	published, err := json.Marshal(v.ConfigStatus())
	require.NoError(t, err)
	assert.NotContains(t, string(published), secret)
	assert.Contains(t, string(published), `"managed":true`)
}

func TestVoltshareExecutorWithEvccAuth(t *testing.T) {
	authObject := auth.New()

	router := mux.NewRouter()
	api := router.PathPrefix("/api/config").Subrouter()
	api.Use(EnsureAuthHandler(authObject))
	api.Methods("GET").Path("/dirty").Handler(getHandler(ConfigDirty))
	api.Methods("POST").Path("/test/{class:[a-z]+}").Handler(testConfigHandler(nil, authObject))

	authDisabled := func() bool {
		return authObject.GetAuthMode() == auth.Disabled
	}
	executor := voltshare.NewExecutor(router, authObject.GenerateJwtToken, authDisabled, ConfigEmbedsScript)

	result := executor.Execute("GET", "/api/config/dirty", nil, true)
	assert.Equal(t, http.StatusOK, result.Status, "jwt cookie passes the secure tier")

	unauthenticated := httptest.NewRecorder()
	router.ServeHTTP(unauthenticated, httptest.NewRequest("GET", "/api/config/dirty", nil))
	assert.Equal(t, http.StatusUnauthorized, unauthenticated.Code)

	script := json.RawMessage(`{"type":"custom","yaml":"power:\n  source: script\n  cmd: echo 1"}`)
	result = executor.Execute("POST", "/api/config/test/meter", script, true)
	assert.Equal(t, http.StatusPreconditionRequired, result.Status, "script plugins need the admin password")
}

func TestVoltshareExecutorRejectsScriptWithoutAuth(t *testing.T) {
	authObject := auth.New()
	authObject.SetAuthMode(auth.Disabled)

	touched := false
	router := mux.NewRouter()
	router.PathPrefix("/").HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		touched = true
	})

	authDisabled := func() bool {
		return authObject.GetAuthMode() == auth.Disabled
	}
	executor := voltshare.NewExecutor(router, authObject.GenerateJwtToken, authDisabled, ConfigEmbedsScript)

	script := json.RawMessage(`{"type":"custom","yaml":"power:\n  source: script\n  cmd: echo 1"}`)
	result := executor.Execute("POST", "/api/config/test/meter", script, true)

	assert.Equal(t, http.StatusForbidden, result.Status)
	assert.JSONEq(t, `{"error":"script_not_allowed"}`, string(result.Body))
	assert.False(t, touched)
}

func TestConfigEmbedsScript(t *testing.T) {
	const script = `{"type":"custom","yaml":"power:\n  source: script\n  cmd: echo 1"}`
	const benign = `{"type":"custom","yaml":"power:\n  source: http\n  uri: http://localhost"}`

	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	config.Reset()

	stored, err := decodeDeviceConfig(strings.NewReader(script), templates.Meter)
	require.NoError(t, err)
	existing, err := config.AddConfig(templates.Meter, stored.Serialise(), config.WithProperties(stored.Properties))
	require.NoError(t, err)
	unchangedPath := "/api/config/devices/meter/" + strconv.Itoa(existing.ID)

	tests := []struct {
		name   string
		method string
		path   string
		body   string
		script bool
	}{
		{"new device with script", "POST", "/api/config/devices/meter", script, true},
		{"new device benign", "POST", "/api/config/devices/meter", benign, false},
		{"test device with script", "POST", "/api/config/test/meter", script, true},
		{"test merged with script", "POST", "/api/config/test/meter/merge/1", script, true},
		{"update device with script", "PUT", "/api/config/devices/meter/99", script, true},
		{"invalid class", "POST", "/api/config/devices/unknown", benign, true},
		{"invalid body", "POST", "/api/config/devices/meter", `not json`, true},
		{"circuits with script", "POST", "/api/config/circuits", "- name: main\n  getmaxcurrent:\n    source: script\n    cmd: echo 1", true},
		{"circuits benign", "POST", "/api/config/circuits", "- name: main\n  maxCurrent: 16", false},
		{"unchanged stored script device", "PUT", unchangedPath, script, false},
		{"delete device", "DELETE", "/api/config/devices/meter/1", "", false},
		{"site", "PUT", "/api/config/site", `{"title":"home"}`, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.script, ConfigEmbedsScript(tc.method, tc.path, []byte(tc.body)))
		})
	}
}
