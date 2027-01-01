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

func TestVoltshareHandlers(t *testing.T) {
	resetVoltshareEnvironment(t)
	v := voltshare.New(http.NotFoundHandler(), noToken(t), RemoteConfigAllowed, nil)
	router := newVoltshareRouter(v)

	w := serveVoltshare(router, "GET", "/api/config/voltshare", "")
	require.Equal(t, http.StatusOK, w.Code)

	var info map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &info))
	for _, key := range []string{"enabled", "backendUrl", "anonKey", "allowConfig", "managed", "controllerId", "linked", "pairingCode", "pairingExpiresAt", "qrPayload"} {
		assert.Contains(t, info, key)
	}
	assert.Equal(t, false, info["allowConfig"])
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
	v := voltshare.New(http.NotFoundHandler(), noToken(t), RemoteConfigAllowed, nil)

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

	v := voltshare.New(http.NotFoundHandler(), noToken(t), RemoteConfigAllowed, nil)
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

	executor := voltshare.NewExecutor(router, authObject.GenerateJwtToken, RemoteConfigAllowed)

	result := executor.Execute("GET", "/api/config/dirty", nil, true)
	assert.Equal(t, http.StatusOK, result.Status, "jwt cookie passes the secure tier")

	unauthenticated := httptest.NewRecorder()
	router.ServeHTTP(unauthenticated, httptest.NewRequest("GET", "/api/config/dirty", nil))
	assert.Equal(t, http.StatusUnauthorized, unauthenticated.Code)

	script := json.RawMessage(`{"type":"custom","yaml":"power:\n  source: script\n  cmd: echo 1"}`)
	result = executor.Execute("POST", "/api/config/test/meter", script, true)
	assert.Equal(t, http.StatusForbidden, result.Status)
}

func TestVoltshareExecutorRejectsScriptWithoutAuth(t *testing.T) {
	authObject := auth.New()
	authObject.SetAuthMode(auth.Disabled)

	touched := false
	router := mux.NewRouter()
	router.PathPrefix("/").HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		touched = true
	})

	executor := voltshare.NewExecutor(router, authObject.GenerateJwtToken, RemoteConfigAllowed)

	script := json.RawMessage(`{"type":"custom","yaml":"power:\n  source: script\n  cmd: echo 1"}`)
	result := executor.Execute("POST", "/api/config/test/meter", script, true)

	assert.Equal(t, http.StatusForbidden, result.Status)
	assert.JSONEq(t, `{"error":"device_not_allowed"}`, string(result.Body))
	assert.False(t, touched)
}

func TestRemoteConfigAllowed(t *testing.T) {
	const demo = `{"type":"template","template":"demo-meter","usage":"grid","power":100}`
	const custom = `{"type":"custom","yaml":"power:\n  source: http\n  uri: http://localhost"}`

	require.NoError(t, db.NewInstance("sqlite", ":memory:"))
	config.Reset()

	addStored := func(body string) string {
		stored, err := decodeDeviceConfig(strings.NewReader(body), templates.Meter)
		require.NoError(t, err)
		added, err := config.AddConfig(templates.Meter, stored.Serialise(), config.WithProperties(stored.Properties))
		require.NoError(t, err)
		return strconv.Itoa(added.ID)
	}
	storedTemplate := addStored(demo)
	storedCustom := addStored(custom)

	tests := []struct {
		name    string
		method  string
		path    string
		body    string
		allowed bool
	}{
		{"new template", "POST", "/api/config/devices/meter", demo, true},
		{"test template", "POST", "/api/config/test/meter", demo, true},
		{"update template", "PUT", "/api/config/devices/meter/" + storedTemplate, demo, true},
		{"test stored template", "POST", "/api/config/test/meter/merge/" + storedTemplate, demo, true},
		{"network template", "POST", "/api/config/devices/meter", `{"type":"template","template":"shelly-1pm","usage":"grid","host":"192.0.2.1","channel":0}`, true},

		{"custom yaml", "POST", "/api/config/devices/meter", custom, false},
		{"custom fields", "POST", "/api/config/test/meter", `{"type":"custom","power":{"source":"http","uri":"http://localhost"}}`, false},
		{"script", "POST", "/api/config/test/meter", `{"type":"custom","yaml":"power:\n  source: script\n  cmd: echo 1"}`, false},
		{"template with yaml", "POST", "/api/config/devices/meter", `{"type":"template","template":"demo-meter","yaml":"type: custom\npower:\n  source: http"}`, false},
		{"template with upper case yaml", "POST", "/api/config/devices/meter", `{"type":"template","template":"demo-meter","YAML":"type: custom"}`, false},
		{"custom circuit", "POST", "/api/config/devices/circuit", `{"type":"custom","yaml":"maxCurrent: 16"}`, false},
		{"missing type", "POST", "/api/config/devices/meter", `{"template":"demo-meter"}`, false},
		{"missing template", "POST", "/api/config/devices/meter", `{"type":"template"}`, false},
		{"unknown template", "POST", "/api/config/devices/meter", `{"type":"template","template":"unknown"}`, false},
		{"home assistant meter", "POST", "/api/config/test/meter", `{"type":"template","template":"homeassistant","usage":"grid","uri":"http://supervisor/core","power":"sensor.power"}`, false},
		{"home assistant charger", "POST", "/api/config/test/charger", `{"type":"template","template":"homeassistant-switch","uri":"http://supervisor/core","switch":"light.kitchen"}`, false},
		{"home assistant type", "POST", "/api/config/test/meter", `{"type":"homeassistant","uri":"http://supervisor/core","power":"sensor.power"}`, false},
		{"stored custom device updated as template", "PUT", "/api/config/devices/meter/" + storedCustom, demo, false},
		{"stored custom device tested as template", "POST", "/api/config/test/meter/merge/" + storedCustom, demo, false},
		{"unknown id", "PUT", "/api/config/devices/meter/99", demo, false},
		{"invalid class", "POST", "/api/config/devices/unknown", demo, false},
		{"invalid body", "POST", "/api/config/devices/meter", `not json`, false},
		{"circuits", "POST", "/api/config/circuits", "- name: main\n  maxCurrent: 16", false},

		{"delete device", "DELETE", "/api/config/devices/meter/1", "", true},
		{"delete circuits", "DELETE", "/api/config/circuits", "", true},
		{"site", "PUT", "/api/config/site", `{"title":"home"}`, true},
		{"restart", "POST", "/api/system/shutdown", "", true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.allowed, RemoteConfigAllowed(tc.method, tc.path, []byte(tc.body)))
		})
	}
}

func TestUsesHomeAssistant(t *testing.T) {
	assert.True(t, usesHomeAssistant(map[string]any{"power": map[string]any{"source": "HomeAssistant"}}))
	assert.True(t, usesHomeAssistant(map[string]any{"currents": []any{map[string]any{"source": "calc", "add": []any{map[string]any{"source": "homeassistant"}}}}}))
	assert.False(t, usesHomeAssistant(map[string]any{"topic": "homeassistant/sensor/state"}))
}

func TestUnquotedLineBreak(t *testing.T) {
	for _, class := range templates.ClassValues() {
		for _, template := range templates.ByClass(class) {
			for _, param := range template.Params {
				values := map[string]any{param.Name: []any{"1\nsource: http"}}
				assert.Equal(t, param.Type != templates.TypeString, hasUnquotedLineBreak(template, values), "%s %s", template.Template, param.Name)
			}
		}
	}
}
