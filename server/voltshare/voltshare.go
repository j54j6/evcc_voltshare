package voltshare

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/evcc-io/evcc/api/globalconfig"
	"github.com/evcc-io/evcc/cmd/shutdown"
	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/util"
)

const (
	pollInterval     = 2 * time.Second
	stateInterval    = 10 * time.Second
	sessionInterval  = 5 * time.Minute
	sessionRetry     = 30 * time.Second
	maxBackoff       = 60 * time.Second
	connectedWindow  = 30 * time.Second
	republishPeriod  = 30 * time.Second
	sessionChunkSize = 500

	completionAttempts  = 3
	completionRetry     = time.Second
	maxRememberedResult = 200
)

var (
	ErrManaged       = errors.New("managed by the environment")
	ErrLinked        = errors.New("already linked")
	ErrNotRegistered = errors.New("not registered")

	errIdentityRejected = errors.New("identity rejected by the backend, reset the identity")
)

type Config struct {
	Enabled     bool   `json:"enabled"`
	BackendURL  string `json:"backendUrl"`
	AllowConfig bool   `json:"allowConfig"`
	Managed     bool   `json:"managed"`
}

type Status struct {
	Registered       bool      `json:"registered"`
	Connected        bool      `json:"connected"`
	Linked           bool      `json:"linked"`
	IdentityRejected bool      `json:"identityRejected"`
	ControllerID     string    `json:"controllerId,omitempty"`
	LastPoll         time.Time `json:"lastPoll,omitzero"`
	Error            string    `json:"error,omitempty"`
}

type Info struct {
	Enabled          bool   `json:"enabled"`
	BackendURL       string `json:"backendUrl"`
	AnonKey          string `json:"anonKey"`
	AllowConfig      bool   `json:"allowConfig"`
	Managed          bool   `json:"managed"`
	ControllerID     string `json:"controllerId"`
	Linked           bool   `json:"linked"`
	PairingCode      string `json:"pairingCode"`
	PairingExpiresAt string `json:"pairingExpiresAt"`
	QRPayload        string `json:"qrPayload"`
}

type Pairing struct {
	PairingCode      string `json:"pairingCode"`
	PairingExpiresAt string `json:"pairingExpiresAt"`
	QRPayload        string `json:"qrPayload"`
}

type Voltshare struct {
	mu        sync.Mutex
	log       *util.Logger
	executor  *Executor
	publisher chan<- util.Param

	settings Settings
	managed  bool

	pollInterval    time.Duration
	stateInterval   time.Duration
	sessionInterval time.Duration
	sessionRetry    time.Duration

	failsafeInterval time.Duration
	unplugGrace      time.Duration
	outageGrace      time.Duration
	// stoppedModes holds the modes the failsafe replaced, by loadpoint number.
	stoppedModes map[int]string

	// lifecycle is held across stop, settings change and start so at most one pair of loops runs.
	lifecycle sync.Mutex
	cancel    context.CancelFunc
	running   sync.WaitGroup

	freshIdentity    bool
	registered       bool
	linked           bool
	identityRejected bool
	lastPoll         time.Time
	loopError        string
	stateError       string
	sessionError     string
	pairingCode      string
	pairingExpiresAt time.Time

	lastPublished   Status
	lastPublishedAt time.Time
}

// New loads the settings and registers a shutdown hook; the backend loops run only after Start.
func New(handler http.Handler, generateToken func(time.Duration) (string, error), authDisabled func() bool, embedsScript func(method, path string, body []byte) bool, publisher chan<- util.Param) *Voltshare {
	v := newVoltshare(handler, generateToken, authDisabled, embedsScript, publisher)
	shutdown.Register(v.shutdown)
	return v
}

// Start begins polling the backend when enabled; call it once all API routes are registered.
func (v *Voltshare) Start() {
	v.lifecycle.Lock()
	defer v.lifecycle.Unlock()

	if v.settings.Enabled && v.cancel == nil {
		v.start()
	}
}

func newVoltshare(handler http.Handler, generateToken func(time.Duration) (string, error), authDisabled func() bool, embedsScript func(method, path string, body []byte) bool, publisher chan<- util.Param) *Voltshare {
	loaded, managed := loadSettings()

	return &Voltshare{
		log:             util.NewLogger("voltshare"),
		executor:        NewExecutor(handler, generateToken, authDisabled, embedsScript),
		publisher:       publisher,
		settings:        loaded,
		managed:         managed,
		pollInterval:    pollInterval,
		stateInterval:   stateInterval,
		sessionInterval: sessionInterval,
		sessionRetry:    sessionRetry,

		failsafeInterval: failsafeInterval,
		unplugGrace:      unplugGrace,
		outageGrace:      outageGrace,
		stoppedModes:     make(map[int]string),
	}
}

// Configure saves the settings and restarts the backend loops.
func (v *Voltshare) Configure(enabled bool, backendURL, anonKey string, allowConfig bool) error {
	if v.managed {
		return ErrManaged
	}

	if err := validateSettings(enabled, backendURL, anonKey); err != nil {
		return err
	}

	v.lifecycle.Lock()
	defer v.lifecycle.Unlock()

	v.stop()

	v.mu.Lock()
	v.settings.Enabled = enabled
	v.settings.BackendURL = backendURL
	v.settings.AnonKey = anonKey
	v.settings.AllowConfig = allowConfig
	err := saveSettings(v.settings, v.managed)
	v.mu.Unlock()

	if enabled {
		v.start()
	}

	v.publish()
	return err
}

// NewPairingCode creates a pairing code at the backend; the code is kept in memory only.
func (v *Voltshare) NewPairingCode(ctx context.Context) (Pairing, error) {
	if v.managed {
		return Pairing{}, ErrManaged
	}

	v.mu.Lock()
	registered := v.registered
	linked := v.linked
	current := v.settings
	v.mu.Unlock()

	if linked {
		return Pairing{}, ErrLinked
	}

	if !registered {
		return Pairing{}, ErrNotRegistered
	}

	client, err := NewClient(current.BackendURL, current.AnonKey, util.Version)
	if err != nil {
		return Pairing{}, err
	}

	return v.createPairingCode(ctx, client, current)
}

// Reset deletes the identity and the session cursor; the old link is dead afterwards.
func (v *Voltshare) Reset() error {
	if v.managed {
		return ErrManaged
	}

	v.lifecycle.Lock()
	defer v.lifecycle.Unlock()

	v.stop()

	v.mu.Lock()
	v.settings.ControllerID = ""
	v.settings.Secret = ""
	v.settings.SessionCursor = ""
	v.settings.GuestLoadpoints = nil
	clear(v.stoppedModes)
	err := saveSettings(v.settings, v.managed)
	enabled := v.settings.Enabled
	v.mu.Unlock()

	if enabled {
		v.start()
	}

	v.publish()
	return err
}

// Info returns the admin view; it contains the pairing code but never the secret.
func (v *Voltshare) Info() Info {
	v.mu.Lock()
	defer v.mu.Unlock()

	info := Info{
		Enabled:      v.settings.Enabled,
		BackendURL:   v.settings.BackendURL,
		AnonKey:      v.settings.AnonKey,
		AllowConfig:  v.settings.AllowConfig,
		Managed:      v.managed,
		ControllerID: v.settings.ControllerID,
		Linked:       v.linked,
	}

	if v.pairingValid() {
		info.PairingCode = v.pairingCode
		info.PairingExpiresAt = v.pairingExpiresAt.Format(time.RFC3339)
		info.QRPayload = qrPayload(v.settings.ControllerID, v.pairingCode)
	}

	return info
}

// pairingValid must be called with mu held.
func (v *Voltshare) pairingValid() bool {
	return !v.linked && v.pairingCode != "" && time.Now().Before(v.pairingExpiresAt)
}

// ConfigStatus returns the published voltshare key; it never contains the secret or the pairing code.
func (v *Voltshare) ConfigStatus() globalconfig.ConfigStatus {
	v.mu.Lock()
	defer v.mu.Unlock()

	return globalconfig.ConfigStatus{
		Config: v.config(),
		Status: v.status(),
	}
}

// config must be called with mu held.
func (v *Voltshare) config() Config {
	return Config{
		Enabled:     v.settings.Enabled,
		BackendURL:  v.settings.BackendURL,
		AllowConfig: v.settings.AllowConfig,
		Managed:     v.managed,
	}
}

// status must be called with mu held.
func (v *Voltshare) status() Status {
	connected := !v.lastPoll.IsZero() && time.Since(v.lastPoll) < connectedWindow

	return Status{
		Registered:       v.registered,
		Connected:        connected,
		Linked:           v.linked,
		IdentityRejected: v.identityRejected,
		ControllerID:     v.settings.ControllerID,
		LastPoll:         v.lastPoll,
		Error:            cmp.Or(v.loopError, v.stateError, v.sessionError),
	}
}

func (v *Voltshare) publish() {
	if v.publisher == nil {
		return
	}

	v.mu.Lock()
	status := v.status()
	value := globalconfig.ConfigStatus{Config: v.config(), Status: status}
	v.lastPublished = status
	v.lastPublishedAt = time.Now()
	v.mu.Unlock()

	v.publisher <- util.Param{Key: keys.Voltshare, Val: value}
}

// publishIfChanged skips publishing when only lastPoll moved, but refreshes it every republishPeriod.
func (v *Voltshare) publishIfChanged() {
	v.mu.Lock()
	current := v.status()
	previous := v.lastPublished
	publishedAt := v.lastPublishedAt
	v.mu.Unlock()

	current.LastPoll = time.Time{}
	previous.LastPoll = time.Time{}

	if current == previous && time.Since(publishedAt) < republishPeriod {
		return
	}
	v.publish()
}

func (v *Voltshare) shutdown() {
	v.lifecycle.Lock()
	defer v.lifecycle.Unlock()

	v.stop()
}

// start must be called with lifecycle held.
func (v *Voltshare) start() {
	ctx, cancel := context.WithCancel(context.Background())

	v.mu.Lock()
	v.cancel = cancel
	v.mu.Unlock()

	v.running.Add(2)
	go v.run(ctx)
	go v.runFailsafe(ctx, time.Now())
}

// stop must be called with lifecycle held; it waits until a running command has been completed.
func (v *Voltshare) stop() {
	v.mu.Lock()
	cancel := v.cancel
	v.cancel = nil
	v.mu.Unlock()

	if cancel == nil {
		return
	}

	cancel()
	v.running.Wait()

	v.mu.Lock()
	v.registered = false
	v.linked = false
	v.identityRejected = false
	v.lastPoll = time.Time{}
	v.loopError = ""
	v.stateError = ""
	v.sessionError = ""
	v.pairingCode = ""
	v.pairingExpiresAt = time.Time{}
	v.mu.Unlock()
}

func (v *Voltshare) run(ctx context.Context) {
	defer v.running.Done()

	v.mu.Lock()
	current := v.settings
	v.mu.Unlock()

	client, err := NewClient(current.BackendURL, current.AnonKey, util.Version)
	if err != nil {
		v.setLoopError(err)
		v.publish()
		return
	}

	loop := &loopState{wantPairingCode: !v.managed, results: make(map[string]Result)}
	delay := v.pollInterval

	for {
		err := v.step(ctx, client, loop)
		if err != nil && ctx.Err() == nil {
			v.log.WARN.Println(shorten(err.Error()))
		}

		if errors.Is(err, errIdentityRejected) {
			v.setLoopError(err)
			v.publish()
			return
		}

		if err != nil {
			delay = min(delay*2, maxBackoff)
		} else {
			delay = v.pollInterval
		}

		if ctx.Err() == nil {
			v.setLoopError(err)
		}

		v.publishIfChanged()

		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}

type loopState struct {
	wantPairingCode bool
	reregistered    bool
	lastState       time.Time
	nextSessions    time.Time
	results         map[string]Result
}

func (v *Voltshare) step(ctx context.Context, client *Client, loop *loopState) error {
	if !v.isRegistered() {
		if err := v.register(ctx, client); err != nil {
			return fmt.Errorf("register: %w", err)
		}
	}

	identity := v.currentSettings()

	poll, err := client.Poll(ctx, identity.ControllerID, identity.Secret)
	if hasCode(err, codeInvalidDevice) {
		return v.handleInvalidDevice(loop)
	}

	if err != nil {
		return err
	}

	loop.reregistered = false
	justLinked := v.updateLink(poll)

	if err := v.updateGuests(poll.GuestLoadpoints); err != nil {
		v.log.ERROR.Printf("failsafe: %s", shorten(err.Error()))
	}

	if err := v.resumeGuests(poll.GuestLoadpoints); err != nil {
		v.log.ERROR.Printf("failsafe: %s", shorten(err.Error()))
	}

	for _, command := range poll.Commands {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		v.runCommand(client, identity, loop, command)
	}

	if !poll.Linked {
		if loop.wantPairingCode {
			if _, err := v.createPairingCode(ctx, client, identity); err != nil {
				return fmt.Errorf("pairing code: %w", err)
			}
			loop.wantPairingCode = false
		}
		return nil
	}

	if time.Since(loop.lastState) >= v.stateInterval {
		loop.lastState = time.Now()
		err := v.reportState(ctx, client, identity)
		v.recordSyncError(&v.stateError, err)
	}

	if justLinked {
		loop.nextSessions = time.Time{}
	}

	if !time.Now().Before(loop.nextSessions) {
		err := v.syncSessions(ctx, client, identity)
		v.recordSyncError(&v.sessionError, err)

		if err != nil {
			loop.nextSessions = time.Now().Add(v.sessionRetry)
		} else {
			loop.nextSessions = time.Now().Add(v.sessionInterval)
		}
	}

	return nil
}

// handleInvalidDevice registers the stored identity once more, since the backend deletes abandoned controllers.
func (v *Voltshare) handleInvalidDevice(loop *loopState) error {
	if loop.reregistered {
		v.rejectIdentity()
		return errIdentityRejected
	}

	loop.reregistered = true

	v.mu.Lock()
	v.registered = false
	v.mu.Unlock()

	return errors.New("poll: invalid_device, registering again")
}

func (v *Voltshare) rejectIdentity() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.identityRejected = true
}

func (v *Voltshare) recordSyncError(field *string, err error) {
	if err != nil {
		v.log.WARN.Println(shorten(err.Error()))
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	*field = ""
	if err != nil {
		*field = shorten(err.Error())
	}
}

func (v *Voltshare) isRegistered() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.registered
}

func (v *Voltshare) currentSettings() Settings {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.settings
}

// register retries once with a new identity when a freshly generated identity collides and rejects a stored one.
func (v *Voltshare) register(ctx context.Context, client *Client) error {
	identity, err := v.ensureIdentity()
	if err != nil {
		return err
	}

	err = client.Register(ctx, identity.ControllerID, identity.Secret)
	if hasCode(err, codeControllerExists) && v.isFreshIdentity() {
		identity = v.generateIdentity()
		err = client.Register(ctx, identity.ControllerID, identity.Secret)
	}

	if hasCode(err, codeControllerExists) && !v.isFreshIdentity() {
		v.rejectIdentity()
		return errIdentityRejected
	}

	if err != nil {
		return err
	}

	v.mu.Lock()
	v.registered = true
	v.freshIdentity = false
	v.mu.Unlock()

	v.log.INFO.Printf("registered as %s", identity.ControllerID)
	return nil
}

func (v *Voltshare) ensureIdentity() (Settings, error) {
	current := v.currentSettings()
	if current.ControllerID != "" && current.Secret != "" {
		return current, nil
	}

	if v.managed {
		return current, errors.New("managed instance without controller id or secret")
	}

	return v.generateIdentity(), nil
}

func (v *Voltshare) generateIdentity() Settings {
	v.mu.Lock()
	defer v.mu.Unlock()

	v.settings.ControllerID = newControllerID()
	v.settings.Secret = newSecret()
	v.settings.SessionCursor = ""
	v.freshIdentity = true

	if err := saveSettings(v.settings, v.managed); err != nil {
		v.log.ERROR.Println(shorten(err.Error()))
	}
	return v.settings
}

func (v *Voltshare) isFreshIdentity() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.freshIdentity
}

// updateLink records a successful poll and returns true when the controller became linked.
func (v *Voltshare) updateLink(poll PollResult) bool {
	v.mu.Lock()
	defer v.mu.Unlock()

	justLinked := poll.Linked && !v.linked

	v.linked = poll.Linked
	v.lastPoll = time.Now()

	if poll.Linked {
		v.pairingCode = ""
		v.pairingExpiresAt = time.Time{}
	}

	return justLinked
}

func (v *Voltshare) setLoopError(err error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	v.loopError = ""
	if err != nil {
		v.loopError = shorten(err.Error())
	}
}

func (v *Voltshare) allowConfig() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.settings.AllowConfig
}

// runCommand uses its own context so a command finishes and is completed even while stopping.
func (v *Voltshare) runCommand(client *Client, identity Settings, loop *loopState, command Command) {
	result, repeated := loop.results[command.CommandID]
	if !repeated {
		result = v.executor.Execute(command.Method, command.Path, command.Body, v.allowConfig())
		v.log.DEBUG.Printf("command %s %s: %d", command.Method, command.Path, result.Status)

		if len(loop.results) >= maxRememberedResult {
			clear(loop.results)
		}
		loop.results[command.CommandID] = result
	}

	v.completeCommand(client, identity, command, result)
}

func (v *Voltshare) completeCommand(client *Client, identity Settings, command Command, result Result) {
	for attempt := 1; attempt <= completionAttempts; attempt++ {
		err := client.CompleteCommand(context.Background(), identity.ControllerID, identity.Secret, command.CommandID, result.Status, result.Body)
		if err == nil {
			return
		}

		v.log.WARN.Printf("complete command %s: %s", command.CommandID, shorten(err.Error()))
		if attempt < completionAttempts {
			time.Sleep(completionRetry)
		}
	}
}

func (v *Voltshare) createPairingCode(ctx context.Context, client *Client, identity Settings) (Pairing, error) {
	code := newPairingCode()

	expiresAt, err := client.SetPairingCode(ctx, identity.ControllerID, identity.Secret, code)
	if err != nil {
		return Pairing{}, err
	}

	v.mu.Lock()
	v.pairingCode = code
	v.pairingExpiresAt = expiresAt
	v.mu.Unlock()

	pairing := Pairing{
		PairingCode:      code,
		PairingExpiresAt: expiresAt.Format(time.RFC3339),
		QRPayload:        qrPayload(identity.ControllerID, code),
	}
	return pairing, nil
}

func (v *Voltshare) reportState(ctx context.Context, client *Client, identity Settings) error {
	result := v.executor.Execute(http.MethodGet, "/api/state", nil, false)
	if result.Status != http.StatusOK {
		return fmt.Errorf("state: status %d", result.Status)
	}

	if err := client.ReportState(ctx, identity.ControllerID, identity.Secret, result.Body); err != nil {
		return fmt.Errorf("state: %w", err)
	}
	return nil
}

type session struct {
	finished time.Time
	raw      json.RawMessage
}

func (v *Voltshare) syncSessions(ctx context.Context, client *Client, identity Settings) error {
	cursor, err := v.sessionCursor()
	if err != nil {
		return err
	}

	pending, err := v.pendingSessions(cursor)
	if err != nil {
		return err
	}

	for chunk := range slices.Chunk(pending, sessionChunkSize) {
		raws := make([]json.RawMessage, 0, len(chunk))
		for _, s := range chunk {
			raws = append(raws, s.raw)
		}

		if _, err := client.SyncSessions(ctx, identity.ControllerID, identity.Secret, raws); err != nil {
			return fmt.Errorf("sessions: %w", err)
		}

		newest := chunk[len(chunk)-1].finished
		if err := v.saveSessionCursor(newest); err != nil {
			return fmt.Errorf("sessions: %w", err)
		}
	}

	return nil
}

func (v *Voltshare) sessionCursor() (time.Time, error) {
	v.mu.Lock()
	stored := v.settings.SessionCursor
	v.mu.Unlock()

	if stored == "" {
		return time.Time{}, nil
	}

	cursor, err := time.Parse(time.RFC3339Nano, stored)
	if err != nil {
		return time.Time{}, fmt.Errorf("sessions: invalid cursor: %w", err)
	}
	return cursor, nil
}

func (v *Voltshare) pendingSessions(cursor time.Time) ([]session, error) {
	result := v.executor.Execute(http.MethodGet, "/api/sessions", nil, false)
	if result.Status != http.StatusOK {
		return nil, fmt.Errorf("sessions: status %d", result.Status)
	}

	var raws []json.RawMessage
	if err := json.Unmarshal(result.Body, &raws); err != nil {
		return nil, fmt.Errorf("sessions: %w", err)
	}

	var pending []session
	for _, raw := range raws {
		var fields struct {
			Finished time.Time `json:"finished"`
		}
		if err := json.Unmarshal(raw, &fields); err != nil {
			return nil, fmt.Errorf("sessions: %w", err)
		}

		if !fields.Finished.IsZero() && fields.Finished.After(cursor) {
			pending = append(pending, session{finished: fields.Finished, raw: raw})
		}
	}

	slices.SortFunc(pending, func(a, b session) int {
		return a.finished.Compare(b.finished)
	})

	return pending, nil
}

func (v *Voltshare) saveSessionCursor(finished time.Time) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	v.settings.SessionCursor = finished.UTC().Format(time.RFC3339Nano)
	return saveSettings(v.settings, v.managed)
}
