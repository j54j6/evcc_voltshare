package voltshare

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"time"
)

const (
	failsafeInterval = 5 * time.Second
	unplugGrace      = time.Minute
	outageGrace      = 15 * time.Minute

	modeOff = "off"
)

type loadpointState struct {
	Mode      string `json:"mode"`
	Connected *bool  `json:"connected"`
}

// runFailsafe switches guest loadpoints off while the backend is unreachable: after unplugGrace without a vehicle, after outageGrace with one.
func (v *Voltshare) runFailsafe(ctx context.Context, startedAt time.Time) {
	defer v.running.Done()

	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(v.failsafeInterval):
		}

		if err := v.checkFailsafe(startedAt); err != nil {
			v.log.ERROR.Printf("failsafe: %s", shorten(err.Error()))
		}
	}
}

func (v *Voltshare) checkFailsafe(startedAt time.Time) error {
	v.mu.Lock()
	guests := v.settings.GuestLoadpoints
	stoppedCount := len(v.stoppedModes)
	lastContact := v.lastPoll
	v.mu.Unlock()

	if lastContact.IsZero() {
		lastContact = startedAt
	}
	outage := time.Since(lastContact)

	if outage < v.unplugGrace || len(guests)+stoppedCount == 0 {
		return nil
	}

	loadpoints, err := v.loadpoints()
	if err != nil {
		return err
	}

	v.forgetUnplugged(loadpoints)

	for _, number := range guests {
		loadpoint, ok := findLoadpoint(loadpoints, number)
		if !ok {
			continue
		}

		if *loadpoint.Connected && outage < v.outageGrace {
			continue
		}

		if err := v.stopGuest(number, loadpoint); err != nil {
			return err
		}
	}

	return nil
}

func (v *Voltshare) loadpoints() ([]loadpointState, error) {
	result := v.executor.Execute(http.MethodGet, "/api/state", nil, false)
	if result.Status != http.StatusOK {
		return nil, fmt.Errorf("state: status %d", result.Status)
	}

	var state struct {
		Loadpoints []loadpointState `json:"loadpoints"`
	}
	if err := json.Unmarshal(result.Body, &state); err != nil {
		return nil, fmt.Errorf("state: %w", err)
	}
	return state.Loadpoints, nil
}

// findLoadpoint returns false while evcc has not read the loadpoint yet.
func findLoadpoint(loadpoints []loadpointState, number int) (loadpointState, bool) {
	if number < 1 || number > len(loadpoints) {
		return loadpointState{}, false
	}

	loadpoint := loadpoints[number-1]
	return loadpoint, loadpoint.Connected != nil && loadpoint.Mode != ""
}

// forgetUnplugged prevents that the next vehicle continues the charge of the one that left.
func (v *Voltshare) forgetUnplugged(loadpoints []loadpointState) {
	v.mu.Lock()
	defer v.mu.Unlock()

	for number := range v.stoppedModes {
		loadpoint, ok := findLoadpoint(loadpoints, number)
		if ok && !*loadpoint.Connected {
			delete(v.stoppedModes, number)
		}
	}
}

// stopGuest releases the loadpoint only once evcc reports mode off, because evcc may apply its default mode at unplug.
func (v *Voltshare) stopGuest(number int, loadpoint loadpointState) error {
	if loadpoint.Mode == modeOff {
		return v.releaseGuest(number)
	}

	if err := v.setMode(number, modeOff); err != nil {
		return err
	}
	v.log.WARN.Printf("failsafe: no connection to the backend, loadpoint %d switched off", number)

	if *loadpoint.Connected {
		v.mu.Lock()
		v.stoppedModes[number] = loadpoint.Mode
		v.mu.Unlock()
	}
	return nil
}

func (v *Voltshare) releaseGuest(number int) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	var remaining []int
	for _, guest := range v.settings.GuestLoadpoints {
		if guest != number {
			remaining = append(remaining, guest)
		}
	}

	v.settings.GuestLoadpoints = remaining
	return saveSettings(v.settings, v.managed)
}

func (v *Voltshare) setMode(number int, mode string) error {
	path := fmt.Sprintf("/api/loadpoints/%d/mode/%s", number, mode)
	result := v.executor.Execute(http.MethodPost, path, nil, false)
	if result.Status != http.StatusOK {
		return fmt.Errorf("loadpoint %d mode %s: status %d", number, mode, result.Status)
	}
	return nil
}

// updateGuests stores the guest loadpoints, so the failsafe also works after a restart without a connection.
func (v *Voltshare) updateGuests(guests []int) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	if slices.Equal(guests, v.settings.GuestLoadpoints) {
		return nil
	}

	v.settings.GuestLoadpoints = guests
	return saveSettings(v.settings, v.managed)
}

// resumeGuests restores the mode of guests the failsafe stopped, when their session still runs and their vehicle never left.
func (v *Voltshare) resumeGuests(guests []int) error {
	v.mu.Lock()
	stoppedCount := len(v.stoppedModes)
	v.mu.Unlock()

	if stoppedCount == 0 {
		return nil
	}

	loadpoints, err := v.loadpoints()
	if err != nil {
		return err
	}
	v.forgetUnplugged(loadpoints)

	v.mu.Lock()
	stopped := v.stoppedModes
	v.stoppedModes = make(map[int]string)
	v.mu.Unlock()

	for number, mode := range stopped {
		loadpoint, ok := findLoadpoint(loadpoints, number)
		if !ok || loadpoint.Mode != modeOff || !slices.Contains(guests, number) {
			continue
		}

		if err := v.setMode(number, mode); err != nil {
			return err
		}
		v.log.INFO.Printf("failsafe: connection is back, loadpoint %d continues in mode %s", number, mode)
	}

	return nil
}
