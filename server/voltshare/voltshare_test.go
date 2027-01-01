package voltshare

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/db"
	"github.com/evcc-io/evcc/db/settings"
	"github.com/evcc-io/evcc/util"
	"github.com/gorilla/mux"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	waitFor = 5 * time.Second
	tick    = 10 * time.Millisecond
)

type completion struct {
	commandID string
	status    int
	body      json.RawMessage
}

type fakeBackend struct {
	mu              sync.Mutex
	controllers     map[string]string
	collideOnce     bool
	rejectRegisters bool
	failPolls       bool
	failCompletions int
	polls           int
	pairingCodes    []string
	linked          bool
	guestLoadpoints []int
	pendingCommands []Command
	completions     []completion
	states          []json.RawMessage
	sessionBatches  [][]json.RawMessage
}

func newFakeBackend(t *testing.T) (*fakeBackend, *httptest.Server) {
	backend := &fakeBackend{controllers: make(map[string]string)}
	server := httptest.NewServer(http.HandlerFunc(backend.serve))
	t.Cleanup(server.Close)
	return backend, server
}

func (b *fakeBackend) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("apikey") != "anon" {
		rpcError(w, "invalid_api_key")
		return
	}

	var params struct {
		ControllerID string            `json:"p_controller_id"`
		Secret       string            `json:"p_secret"`
		PairingCode  string            `json:"p_pairing_code"`
		CommandID    string            `json:"p_command_id"`
		Status       int               `json:"p_response_status"`
		Body         json.RawMessage   `json:"p_response_body"`
		State        json.RawMessage   `json:"p_state"`
		Sessions     []json.RawMessage `json:"p_sessions"`
	}
	if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
		rpcError(w, "bad_request")
		return
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	function := strings.TrimPrefix(r.URL.Path, "/rest/v1/rpc/")

	if function == "controller_register" {
		if b.collideOnce || b.rejectRegisters {
			b.collideOnce = false
			rpcError(w, "controller_exists")
			return
		}
		b.controllers[params.ControllerID] = params.Secret
		w.WriteHeader(http.StatusNoContent)
		return
	}

	if b.controllers[params.ControllerID] != params.Secret || params.Secret == "" {
		rpcError(w, "invalid_device")
		return
	}

	switch function {
	case "controller_set_pairing_code":
		b.pairingCodes = append(b.pairingCodes, params.PairingCode)
		_, _ = w.Write([]byte(`{"expiresAt":"` + time.Now().Add(30*time.Minute).UTC().Format(time.RFC3339) + `"}`))

	case "controller_poll":
		b.polls++
		if b.failPolls {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		result := PollResult{Linked: b.linked, GuestLoadpoints: b.guestLoadpoints, Commands: b.pendingCommands}
		if b.linked {
			result.ChargepointID = "cp-1"
		}
		b.pendingCommands = nil
		_ = json.NewEncoder(w).Encode(result)

	case "controller_complete_command":
		if b.failCompletions > 0 {
			b.failCompletions--
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		b.completions = append(b.completions, completion{params.CommandID, params.Status, params.Body})
		w.WriteHeader(http.StatusNoContent)

	case "controller_report_state":
		b.states = append(b.states, params.State)
		w.WriteHeader(http.StatusNoContent)

	case "controller_sync_sessions":
		b.sessionBatches = append(b.sessionBatches, params.Sessions)
		_, _ = w.Write([]byte(`{"stored":1}`))

	default:
		rpcError(w, "unknown_function")
	}
}

func rpcError(w http.ResponseWriter, code string) {
	w.WriteHeader(http.StatusBadRequest)
	_, _ = w.Write([]byte(`{"code":"P0001","message":"` + code + `"}`))
}

func (b *fakeBackend) link(commands []Command) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.linked = true
	b.pendingCommands = commands
}

type backendSnapshot struct {
	polls          int
	controllers    map[string]string
	pairingCodes   []string
	completions    []completion
	states         []json.RawMessage
	sessionBatches [][]json.RawMessage
}

func (b *fakeBackend) snapshot() backendSnapshot {
	b.mu.Lock()
	defer b.mu.Unlock()
	return backendSnapshot{
		polls:          b.polls,
		controllers:    copyMap(b.controllers),
		pairingCodes:   append([]string(nil), b.pairingCodes...),
		completions:    append([]completion(nil), b.completions...),
		states:         append([]json.RawMessage(nil), b.states...),
		sessionBatches: append([][]json.RawMessage(nil), b.sessionBatches...),
	}
}

func (b *fakeBackend) forget(controllerID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.controllers, controllerID)
}

func (b *fakeBackend) setRejectRegisters(reject bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.rejectRegisters = reject
}

func copyMap(source map[string]string) map[string]string {
	result := make(map[string]string)
	for key, value := range source {
		result[key] = value
	}
	return result
}

type fakeEvcc struct {
	mu           sync.Mutex
	sessions     string
	failSessions bool
	modes        []string
	connected    bool
}

func (e *fakeEvcc) setConnected(connected bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.connected = connected
}

func (e *fakeEvcc) sentModes() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.modes...)
}

// mode must be called with mu held.
func (e *fakeEvcc) mode() string {
	if len(e.modes) == 0 {
		return "pv"
	}
	return e.modes[len(e.modes)-1]
}

func (e *fakeEvcc) setFailSessions(fail bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.failSessions = fail
}

func (e *fakeEvcc) setSessions(sessions string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.sessions = sessions
}

func (e *fakeEvcc) router() *mux.Router {
	router := mux.NewRouter()

	router.HandleFunc("/api/state", func(w http.ResponseWriter, r *http.Request) {
		e.mu.Lock()
		defer e.mu.Unlock()
		_, _ = fmt.Fprintf(w, `{"loadpoints":[{"mode":"%s","connected":%t}]}`, e.mode(), e.connected)
	}).Methods(http.MethodGet)

	router.HandleFunc("/api/sessions", func(w http.ResponseWriter, r *http.Request) {
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.failSessions {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(e.sessions))
	}).Methods(http.MethodGet)

	router.HandleFunc("/api/loadpoints/1/mode/{value}", func(w http.ResponseWriter, r *http.Request) {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.modes = append(e.modes, mux.Vars(r)["value"])
		_, _ = w.Write([]byte(`"` + mux.Vars(r)["value"] + `"`))
	}).Methods(http.MethodPost)

	router.HandleFunc("/api/config/devices/{class}", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":1}`))
	}).Methods(http.MethodPost)

	return router
}

func resetEnvironment(t *testing.T) {
	require.NoError(t, settings.Delete(keys.Voltshare))
	t.Setenv("VOLTSHARE_CONTROLLER_ID", "")
	t.Setenv("VOLTSHARE_DEVICE_SECRET", "")
	t.Setenv("VOLTSHARE_ENABLED", "")
	t.Setenv("VOLTSHARE_BACKEND_URL", "")
	t.Setenv("VOLTSHARE_ANON_KEY", "")
}

func newTestVoltshare(t *testing.T, evcc *fakeEvcc, publisher chan<- util.Param) *Voltshare {
	v := newVoltshare(evcc.router(), testTokenFunc, authNotDisabled, noScript, publisher)
	v.pollInterval = 20 * time.Millisecond
	v.stateInterval = 50 * time.Millisecond
	v.sessionInterval = time.Hour
	v.sessionRetry = 50 * time.Millisecond
	t.Cleanup(v.shutdown)
	return v
}

func storedSettings(t *testing.T) string {
	stored, err := settings.String(keys.Voltshare)
	require.NoError(t, err)
	return stored
}

const testSessions = `[
	{"id":3,"created":"2026-11-03T08:00:00Z","finished":"0001-01-01T00:00:00Z","chargedEnergy":1},
	{"id":2,"created":"2026-11-02T08:00:00Z","finished":"2026-11-02T09:00:00.5Z","chargedEnergy":5},
	{"id":1,"created":"2026-11-01T08:00:00Z","finished":"2026-11-01T09:00:00Z","chargedEnergy":7}
]`

func TestManagerFullCycle(t *testing.T) {
	resetEnvironment(t)
	backend, server := newFakeBackend(t)
	evcc := &fakeEvcc{sessions: testSessions}

	published := make(chan util.Param, 1000)
	v := newTestVoltshare(t, evcc, published)

	require.NoError(t, v.Configure(true, server.URL, "anon", true))

	assert.Eventually(t, func() bool {
		return len(backend.snapshot().pairingCodes) == 1 && v.Info().PairingCode != ""
	}, waitFor, tick)

	info := v.Info()
	assert.Regexp(t, controllerIDFormat, info.ControllerID)
	assert.Regexp(t, pairingCodeFormat, info.PairingCode)
	assert.Equal(t, backend.snapshot().pairingCodes[0], info.PairingCode)
	assert.Equal(t, "voltshare://pair?c="+info.ControllerID+"&p="+info.PairingCode, info.QRPayload)
	assert.NotEmpty(t, info.PairingExpiresAt)
	assert.False(t, info.Linked)

	secret := backend.snapshot().controllers[info.ControllerID]
	require.Len(t, secret, 43)
	assert.Contains(t, storedSettings(t), secret)

	statusJSON, err := json.Marshal(v.ConfigStatus())
	require.NoError(t, err)
	assert.NotContains(t, string(statusJSON), secret)
	assert.NotContains(t, string(statusJSON), info.PairingCode)
	assert.Contains(t, string(statusJSON), `"registered":true`)

	infoJSON, err := json.Marshal(info)
	require.NoError(t, err)
	assert.NotContains(t, string(infoJSON), secret)

	backend.link([]Command{
		{CommandID: "c1", Method: "POST", Path: "/api/loadpoints/1/mode/now"},
		{CommandID: "c2", Method: "GET", Path: "/api/db/backup"},
		{CommandID: "c3", Method: "POST", Path: "/api/config/devices/charger", Body: json.RawMessage(`{"type":"template"}`)},
	})

	assert.Eventually(t, func() bool {
		return len(backend.snapshot().completions) == 3
	}, waitFor, tick)

	completions := backend.snapshot().completions
	assert.Equal(t, "c1", completions[0].commandID)
	assert.Equal(t, http.StatusOK, completions[0].status)
	assert.JSONEq(t, `"now"`, string(completions[0].body))
	assert.Equal(t, "c2", completions[1].commandID)
	assert.Equal(t, http.StatusForbidden, completions[1].status)
	assert.JSONEq(t, `{"error":"not_allowed"}`, string(completions[1].body))
	assert.Equal(t, "c3", completions[2].commandID)
	assert.Equal(t, http.StatusOK, completions[2].status)

	assert.Eventually(t, func() bool {
		return len(backend.snapshot().states) >= 2 && len(backend.snapshot().sessionBatches) == 1
	}, waitFor, tick)

	assert.JSONEq(t, `{"loadpoints":[{"mode":"now","connected":false}]}`, string(backend.snapshot().states[0]))

	batch := backend.snapshot().sessionBatches[0]
	require.Len(t, batch, 2)
	assert.Contains(t, string(batch[0]), `"id":1`)
	assert.Contains(t, string(batch[1]), `"id":2`)

	var stored Settings
	require.NoError(t, settings.Json(keys.Voltshare, &stored))
	assert.Equal(t, "2026-11-02T09:00:00.5Z", stored.SessionCursor)

	info = v.Info()
	assert.True(t, info.Linked)
	assert.Empty(t, info.PairingCode)
	assert.Empty(t, info.QRPayload)

	_, err = v.NewPairingCode(context.Background())
	assert.ErrorIs(t, err, ErrLinked)

	status := v.ConfigStatus().Status.(Status)
	assert.True(t, status.Connected)
	assert.True(t, status.Linked)
	assert.Empty(t, status.Error)

	evcc.setSessions(`[
		{"id":4,"created":"2026-11-04T08:00:00Z","finished":"2026-11-04T09:00:00Z"},
		{"id":2,"created":"2026-11-02T08:00:00Z","finished":"2026-11-02T09:00:00.5Z"},
		{"id":1,"created":"2026-11-01T08:00:00Z","finished":"2026-11-01T09:00:00Z"}
	]`)

	require.NoError(t, v.Configure(true, server.URL, "anon", true))

	assert.Eventually(t, func() bool {
		return len(backend.snapshot().sessionBatches) == 2
	}, waitFor, tick)

	batch = backend.snapshot().sessionBatches[1]
	require.Len(t, batch, 1)
	assert.Contains(t, string(batch[0]), `"id":4`)
	assert.Len(t, backend.snapshot().controllers, 1, "identity survives a restart")

	assertPublished(t, published, secret, info.ControllerID)
}

func assertPublished(t *testing.T, published chan util.Param, secret, controllerID string) {
	t.Helper()

	found := false
	for len(published) > 0 {
		param := <-published
		require.Equal(t, keys.Voltshare, param.Key)

		encoded, err := json.Marshal(param.Val)
		require.NoError(t, err)
		assert.NotContains(t, string(encoded), secret)

		if strings.Contains(string(encoded), controllerID) {
			found = true
		}
	}
	assert.True(t, found)
}

func TestManagerConfigDisabled(t *testing.T) {
	resetEnvironment(t)
	backend, server := newFakeBackend(t)
	evcc := &fakeEvcc{sessions: `[]`}
	v := newTestVoltshare(t, evcc, nil)

	require.NoError(t, v.Configure(true, server.URL, "anon", false))

	assert.Eventually(t, func() bool {
		return len(backend.snapshot().pairingCodes) == 1
	}, waitFor, tick)

	backend.link([]Command{
		{CommandID: "c1", Method: "POST", Path: "/api/config/devices/charger", Body: json.RawMessage(`{}`)},
		{CommandID: "c2", Method: "POST", Path: "/api/loadpoints/1/mode/pv"},
	})

	assert.Eventually(t, func() bool {
		return len(backend.snapshot().completions) == 2
	}, waitFor, tick)

	completions := backend.snapshot().completions
	assert.Equal(t, http.StatusForbidden, completions[0].status)
	assert.JSONEq(t, `{"error":"config_disabled"}`, string(completions[0].body))
	assert.Equal(t, http.StatusOK, completions[1].status)
}

func TestManagerIdentityCollision(t *testing.T) {
	resetEnvironment(t)
	backend, server := newFakeBackend(t)
	backend.collideOnce = true
	v := newTestVoltshare(t, &fakeEvcc{sessions: `[]`}, nil)

	require.NoError(t, v.Configure(true, server.URL, "anon", true))

	assert.Eventually(t, func() bool {
		return v.ConfigStatus().Status.(Status).Registered
	}, waitFor, tick)

	controllerID := v.Info().ControllerID
	_, registered := backend.snapshot().controllers[controllerID]
	assert.True(t, registered)
}

func TestManagerNewPairingCodeAndReset(t *testing.T) {
	resetEnvironment(t)
	backend, server := newFakeBackend(t)
	v := newTestVoltshare(t, &fakeEvcc{sessions: `[]`}, nil)

	_, err := v.NewPairingCode(context.Background())
	assert.ErrorIs(t, err, ErrNotRegistered)

	require.NoError(t, v.Configure(true, server.URL, "anon", true))

	assert.Eventually(t, func() bool {
		return len(backend.snapshot().pairingCodes) == 1
	}, waitFor, tick)

	pairing, err := v.NewPairingCode(context.Background())
	require.NoError(t, err)
	assert.Regexp(t, pairingCodeFormat, pairing.PairingCode)
	assert.Equal(t, pairing.PairingCode, v.Info().PairingCode)
	assert.Len(t, backend.snapshot().pairingCodes, 2)

	oldID := v.Info().ControllerID
	require.NoError(t, v.Reset())

	assert.Eventually(t, func() bool {
		return len(backend.snapshot().controllers) == 2
	}, waitFor, tick)

	assert.NotEqual(t, oldID, v.Info().ControllerID)
	assert.NotContains(t, storedSettings(t), oldID)
}

func TestManagerConfigureValidation(t *testing.T) {
	resetEnvironment(t)
	v := newTestVoltshare(t, &fakeEvcc{sessions: `[]`}, nil)

	assert.ErrorIs(t, v.Configure(true, "http://example.com", "anon", true), ErrInvalidSettings)
	assert.ErrorIs(t, v.Configure(true, "https://example.com", "", true), ErrInvalidSettings)
	assert.ErrorIs(t, v.Configure(true, "https://example.com", "anon key", true), ErrInvalidSettings)
	assert.ErrorIs(t, v.Configure(false, "ftp://example.com", "", true), ErrInvalidSettings)
	assert.NoError(t, v.Configure(false, "", "", true))
}

func TestManagerPollErrorBackoff(t *testing.T) {
	resetEnvironment(t)
	backend, server := newFakeBackend(t)
	backend.failPolls = true
	v := newTestVoltshare(t, &fakeEvcc{sessions: `[]`}, nil)

	require.NoError(t, v.Configure(true, server.URL, "anon", true))

	assert.Eventually(t, func() bool {
		return v.ConfigStatus().Status.(Status).Error == "http_500"
	}, waitFor, tick)

	status := v.ConfigStatus().Status.(Status)
	assert.False(t, status.Connected)
	assert.True(t, status.Registered)
}

func TestManagedMode(t *testing.T) {
	resetEnvironment(t)
	backend, server := newFakeBackend(t)

	const controllerID = "VS-ABCDEFGHJKMN"
	secret := newSecret()
	backend.controllers[controllerID] = secret

	t.Setenv("VOLTSHARE_CONTROLLER_ID", controllerID)
	t.Setenv("VOLTSHARE_DEVICE_SECRET", secret)
	t.Setenv("VOLTSHARE_BACKEND_URL", server.URL)
	t.Setenv("VOLTSHARE_ANON_KEY", "anon")

	v := newTestVoltshare(t, &fakeEvcc{sessions: testSessions}, nil)
	assert.True(t, v.managed)
	assert.True(t, v.settings.Enabled)

	assert.ErrorIs(t, v.Configure(false, server.URL, "anon", true), ErrManaged)
	assert.ErrorIs(t, v.Reset(), ErrManaged)
	_, err := v.NewPairingCode(context.Background())
	assert.ErrorIs(t, err, ErrManaged)

	v.lifecycle.Lock()
	v.start()
	v.lifecycle.Unlock()
	backend.link(nil)

	assert.Eventually(t, func() bool {
		return len(backend.snapshot().sessionBatches) == 1
	}, waitFor, tick)

	assert.Empty(t, backend.snapshot().pairingCodes)

	info := v.Info()
	assert.True(t, info.Managed)
	assert.Equal(t, controllerID, info.ControllerID)
	assert.Equal(t, server.URL, info.BackendURL)

	stored := storedSettings(t)
	assert.NotContains(t, stored, secret)
	assert.NotContains(t, stored, controllerID)
	assert.Contains(t, stored, "2026-11-02T09:00:00.5Z")

	statusJSON, err := json.Marshal(v.ConfigStatus())
	require.NoError(t, err)
	assert.NotContains(t, string(statusJSON), secret)
	assert.Contains(t, string(statusJSON), `"managed":true`)
}

func TestManagedModeDisabledByEnvironment(t *testing.T) {
	resetEnvironment(t)
	t.Setenv("VOLTSHARE_CONTROLLER_ID", "VS-ABCDEFGHJKMN")
	t.Setenv("VOLTSHARE_ENABLED", "false")

	loaded, managed := loadSettings()
	assert.True(t, managed)
	assert.False(t, loaded.Enabled)
}

func TestLoadSettingsDefaults(t *testing.T) {
	resetEnvironment(t)

	DefaultBackendURL = "https://default.example.com"
	DefaultAnonKey = "default-anon"
	t.Cleanup(func() {
		DefaultBackendURL = ""
		DefaultAnonKey = ""
	})

	loaded, managed := loadSettings()
	assert.False(t, managed)
	assert.False(t, loaded.Enabled)
	assert.True(t, loaded.AllowConfig)
	assert.Equal(t, "https://default.example.com", loaded.BackendURL)
	assert.Equal(t, "default-anon", loaded.AnonKey)

	require.NoError(t, settings.SetJson(keys.Voltshare, Settings{Enabled: true, BackendURL: "https://own.example.com", AllowConfig: false}))

	loaded, _ = loadSettings()
	assert.True(t, loaded.Enabled)
	assert.False(t, loaded.AllowConfig)
	assert.Equal(t, "https://own.example.com", loaded.BackendURL)
	assert.Equal(t, "default-anon", loaded.AnonKey)
}

func TestManagerConcurrentLifecycle(t *testing.T) {
	resetEnvironment(t)
	backend, server := newFakeBackend(t)
	v := newTestVoltshare(t, &fakeEvcc{sessions: `[]`}, nil)

	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			_ = v.Configure(true, server.URL, "anon", true)
		})
		wg.Go(func() {
			_ = v.Reset()
		})
		wg.Go(func() {
			_ = v.Configure(true, server.URL, "anon", false)
		})
	}
	wg.Wait()

	require.NoError(t, v.Configure(false, server.URL, "anon", true))

	time.Sleep(100 * time.Millisecond)
	before := backend.snapshot().polls
	time.Sleep(200 * time.Millisecond)
	assert.Equal(t, before, backend.snapshot().polls, "no loop may survive a disable")
}

func TestManagerSessionRetryAfterFailure(t *testing.T) {
	resetEnvironment(t)
	backend, server := newFakeBackend(t)
	evcc := &fakeEvcc{sessions: testSessions, failSessions: true}
	v := newTestVoltshare(t, evcc, nil)

	require.NoError(t, v.Configure(true, server.URL, "anon", true))
	backend.link(nil)

	assert.Eventually(t, func() bool {
		return v.ConfigStatus().Status.(Status).Error == "sessions: status 404"
	}, waitFor, tick)

	evcc.setFailSessions(false)

	assert.Eventually(t, func() bool {
		return len(backend.snapshot().sessionBatches) == 1
	}, waitFor, tick, "a failed sync is retried after sessionRetry, not after sessionInterval")

	assert.Eventually(t, func() bool {
		return v.ConfigStatus().Status.(Status).Error == ""
	}, waitFor, tick)
}

func TestManagerReregistersDeletedController(t *testing.T) {
	resetEnvironment(t)
	backend, server := newFakeBackend(t)
	v := newTestVoltshare(t, &fakeEvcc{sessions: `[]`}, nil)

	require.NoError(t, v.Configure(true, server.URL, "anon", true))

	assert.Eventually(t, func() bool {
		return v.ConfigStatus().Status.(Status).Registered
	}, waitFor, tick)

	controllerID := v.Info().ControllerID
	backend.forget(controllerID)

	assert.Eventually(t, func() bool {
		_, registered := backend.snapshot().controllers[controllerID]
		return registered
	}, waitFor, tick)

	assert.Equal(t, controllerID, v.Info().ControllerID, "the stored identity is kept")
	assert.False(t, v.ConfigStatus().Status.(Status).IdentityRejected)
}

func TestManagerIdentityRejected(t *testing.T) {
	resetEnvironment(t)
	backend, server := newFakeBackend(t)
	v := newTestVoltshare(t, &fakeEvcc{sessions: `[]`}, nil)

	require.NoError(t, v.Configure(true, server.URL, "anon", true))

	assert.Eventually(t, func() bool {
		return v.ConfigStatus().Status.(Status).Registered
	}, waitFor, tick)

	oldID := v.Info().ControllerID
	backend.setRejectRegisters(true)
	backend.forget(oldID)

	assert.Eventually(t, func() bool {
		return v.ConfigStatus().Status.(Status).IdentityRejected
	}, waitFor, tick)

	status := v.ConfigStatus().Status.(Status)
	assert.NotEmpty(t, status.Error)

	time.Sleep(50 * time.Millisecond)
	before := backend.snapshot().polls
	time.Sleep(200 * time.Millisecond)
	assert.Equal(t, before, backend.snapshot().polls, "polling stops until reset")

	backend.setRejectRegisters(false)
	require.NoError(t, v.Reset())

	assert.Eventually(t, func() bool {
		status := v.ConfigStatus().Status.(Status)
		return status.Registered && !status.IdentityRejected
	}, waitFor, tick)
	assert.NotEqual(t, oldID, v.Info().ControllerID)
}

func TestManagerResetWhileLinked(t *testing.T) {
	resetEnvironment(t)
	backend, server := newFakeBackend(t)
	v := newTestVoltshare(t, &fakeEvcc{sessions: `[]`}, nil)

	require.NoError(t, v.Configure(true, server.URL, "anon", true))
	backend.link(nil)

	assert.Eventually(t, func() bool {
		return v.Info().Linked
	}, waitFor, tick)

	oldID := v.Info().ControllerID
	require.NoError(t, v.Reset())
	assert.NotEqual(t, oldID, v.Info().ControllerID)
}

func TestSaveSettingsPersistsImmediately(t *testing.T) {
	resetEnvironment(t)
	require.NoError(t, db.NewInstance("sqlite", ":memory:"))

	require.NoError(t, saveSettings(Settings{ControllerID: "VS-ABCDEFGHJKMN", SessionCursor: "2026-11-01T09:00:00Z"}, false))

	var value string
	require.NoError(t, db.Instance.Raw("select value from settings where key = ?", keys.Voltshare).Scan(&value).Error)
	assert.Contains(t, value, "VS-ABCDEFGHJKMN")
	assert.Contains(t, value, "2026-11-01T09:00:00Z")
}

func TestRunCommandRepeatsTheAnswerButNotTheAction(t *testing.T) {
	resetEnvironment(t)
	backend, server := newFakeBackend(t)
	evcc := &fakeEvcc{sessions: `[]`}
	v := newTestVoltshare(t, evcc, nil)
	backend.controllers["VS-TEST"] = "secret"
	backend.failCompletions = 1

	client, err := NewClient(server.URL, "anon", "test")
	require.NoError(t, err)
	identity := Settings{ControllerID: "VS-TEST", Secret: "secret"}
	loop := &loopState{results: make(map[string]Result)}
	command := Command{CommandID: "c1", Method: "POST", Path: "/api/loadpoints/1/mode/now"}

	v.runCommand(client, identity, loop, command)
	v.runCommand(client, identity, loop, command)

	assert.Equal(t, []string{"now"}, evcc.modes)
	completions := backend.snapshot().completions
	require.Len(t, completions, 2)
	assert.Equal(t, http.StatusOK, completions[1].status)
}

func TestStepRunsNoCommandAfterStop(t *testing.T) {
	resetEnvironment(t)
	evcc := &fakeEvcc{sessions: `[]`}
	v := newTestVoltshare(t, evcc, nil)
	ctx, cancel := context.WithCancel(context.Background())

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "controller_poll") {
			_, _ = w.Write([]byte(`{"linked":true,"commands":[{"commandId":"c1","method":"POST","path":"/api/loadpoints/1/mode/now"},{"commandId":"c2","method":"POST","path":"/api/loadpoints/1/mode/now"}]}`))
			return
		}
		cancel()
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)

	client, err := NewClient(server.URL, "anon", "test")
	require.NoError(t, err)
	v.registered = true

	err = v.step(ctx, client, &loopState{results: make(map[string]Result)})
	assert.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, []string{"now"}, evcc.modes)
}
