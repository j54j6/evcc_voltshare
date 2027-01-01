package voltshare

import (
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (b *fakeBackend) setGuestLoadpoints(loadpoints []int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.guestLoadpoints = loadpoints
}

func (b *fakeBackend) setFailPolls(fail bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.failPolls = fail
}

// startGuestCharging links the controller and runs mode now for a guest session on loadpoint 1.
func startGuestCharging(t *testing.T, allowConfig bool) (*Voltshare, *fakeBackend, *httptest.Server, *fakeEvcc) {
	resetEnvironment(t)
	backend, server := newFakeBackend(t)
	evcc := &fakeEvcc{sessions: `[]`, connected: true}
	v := newTestVoltshare(t, evcc, nil)
	v.failsafeInterval = tick
	v.unplugGrace = 200 * time.Millisecond
	v.outageGrace = 600 * time.Millisecond

	backend.setGuestLoadpoints([]int{1})
	backend.link([]Command{{CommandID: "c1", Method: "POST", Path: "/api/loadpoints/1/mode/now"}})
	require.NoError(t, v.Configure(true, server.URL, "anon", allowConfig))

	require.Eventually(t, func() bool {
		return len(evcc.sentModes()) == 1 && len(v.currentSettings().GuestLoadpoints) == 1
	}, waitFor, tick)
	return v, backend, server, evcc
}

func assertModes(t *testing.T, evcc *fakeEvcc, want ...string) {
	t.Helper()
	assert.Eventually(t, func() bool {
		return len(evcc.sentModes()) >= len(want)
	}, waitFor, tick)
	assert.Equal(t, want, evcc.sentModes())
}

func TestFailsafeStopsAfterTheOutageGraceAndResumes(t *testing.T) {
	for _, allowConfig := range []bool{true, false} {
		_, backend, _, evcc := startGuestCharging(t, allowConfig)

		backend.setFailPolls(true)
		time.Sleep(300 * time.Millisecond)
		assertModes(t, evcc, "now")
		assertModes(t, evcc, "now", "off")

		backend.setFailPolls(false)
		assertModes(t, evcc, "now", "off", "now")
	}
}

func TestFailsafeKeepsChargingWhileConnected(t *testing.T) {
	_, _, _, evcc := startGuestCharging(t, true)

	time.Sleep(900 * time.Millisecond)
	assertModes(t, evcc, "now")
}

func TestFailsafeLocksEarlyWhenTheVehicleLeaves(t *testing.T) {
	v, backend, _, evcc := startGuestCharging(t, true)
	v.outageGrace = time.Hour

	backend.setFailPolls(true)
	evcc.setConnected(false)
	assertModes(t, evcc, "now", "off")

	evcc.setConnected(true)
	backend.setFailPolls(false)
	time.Sleep(time.Second)
	assertModes(t, evcc, "now", "off")
}

func TestFailsafeDoesNotResumeAnotherVehicle(t *testing.T) {
	v, backend, _, evcc := startGuestCharging(t, true)

	backend.setFailPolls(true)
	assertModes(t, evcc, "now", "off")

	evcc.setConnected(false)
	require.Eventually(t, func() bool {
		v.mu.Lock()
		defer v.mu.Unlock()
		return len(v.stoppedModes) == 0
	}, waitFor, tick)

	evcc.setConnected(true)
	backend.setFailPolls(false)
	time.Sleep(time.Second)
	assertModes(t, evcc, "now", "off")
}

func TestFailsafeDoesNotResumeAnEndedSession(t *testing.T) {
	_, backend, _, evcc := startGuestCharging(t, true)

	backend.setFailPolls(true)
	assertModes(t, evcc, "now", "off")

	backend.setGuestLoadpoints(nil)
	backend.setFailPolls(false)
	time.Sleep(time.Second)
	assertModes(t, evcc, "now", "off")
}

func TestFailsafeLeavesLocalChangesAlone(t *testing.T) {
	v, backend, _, evcc := startGuestCharging(t, true)

	backend.setFailPolls(true)
	assertModes(t, evcc, "now", "off")
	require.Eventually(t, func() bool {
		return len(v.currentSettings().GuestLoadpoints) == 0
	}, waitFor, tick)

	v.executor.Execute("POST", "/api/loadpoints/1/mode/pv", nil, false)
	time.Sleep(300 * time.Millisecond)
	assertModes(t, evcc, "now", "off", "pv")
}

func TestFailsafeIgnoresLoadpointsWithoutGuest(t *testing.T) {
	v, backend, _, evcc := startGuestCharging(t, true)

	backend.setGuestLoadpoints([]int{})
	require.Eventually(t, func() bool {
		return len(v.currentSettings().GuestLoadpoints) == 0
	}, waitFor, tick)

	backend.setFailPolls(true)
	time.Sleep(900 * time.Millisecond)
	assertModes(t, evcc, "now")
}

func TestFailsafeSurvivesARestart(t *testing.T) {
	v, backend, _, evcc := startGuestCharging(t, true)
	backend.setFailPolls(true)
	v.shutdown()

	restarted := newTestVoltshare(t, evcc, nil)
	restarted.failsafeInterval = tick
	restarted.unplugGrace = 100 * time.Millisecond
	restarted.outageGrace = 300 * time.Millisecond
	restarted.Start()

	assertModes(t, evcc, "now", "off")
}
