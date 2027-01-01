// Package voltshare connects evcc to the Voltshare backend: registration, pairing, allowlisted commands, state and session sync.
package voltshare

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/evcc-io/evcc/core/keys"
	"github.com/evcc-io/evcc/db/settings"
)

// DefaultBackendURL and DefaultAnonKey are set at build time via -ldflags -X.
var (
	DefaultBackendURL string
	DefaultAnonKey    string
)

const maxAnonKeyLength = 4096

var ErrInvalidSettings = errors.New("invalid settings")

type Settings struct {
	Enabled       bool   `json:"enabled"`
	BackendURL    string `json:"backendUrl"`
	AnonKey       string `json:"anonKey"`
	AllowConfig   bool   `json:"allowConfig"`
	ControllerID  string `json:"controllerId,omitempty"`
	Secret        string `json:"secret,omitempty"`
	SessionCursor string `json:"sessionCursor,omitempty"`

	GuestLoadpoints []int `json:"guestLoadpoints,omitempty"`
}

// loadSettings returns the stored settings, or the environment settings and managed=true when VOLTSHARE_CONTROLLER_ID is set.
func loadSettings() (Settings, bool) {
	stored := Settings{
		BackendURL:  DefaultBackendURL,
		AnonKey:     DefaultAnonKey,
		AllowConfig: true,
	}
	_ = settings.Json(keys.Voltshare, &stored)

	if stored.BackendURL == "" {
		stored.BackendURL = DefaultBackendURL
	}
	if stored.AnonKey == "" {
		stored.AnonKey = DefaultAnonKey
	}

	controllerID := strings.TrimSpace(os.Getenv("VOLTSHARE_CONTROLLER_ID"))
	if controllerID == "" {
		return stored, false
	}

	managed := Settings{
		Enabled:       envEnabled(),
		BackendURL:    envOrDefault("VOLTSHARE_BACKEND_URL", DefaultBackendURL),
		AnonKey:       envOrDefault("VOLTSHARE_ANON_KEY", DefaultAnonKey),
		AllowConfig:   true,
		ControllerID:  controllerID,
		Secret:        strings.TrimSpace(os.Getenv("VOLTSHARE_DEVICE_SECRET")),
		SessionCursor: stored.SessionCursor,

		GuestLoadpoints: stored.GuestLoadpoints,
	}
	return managed, true
}

func envEnabled() bool {
	value := strings.TrimSpace(os.Getenv("VOLTSHARE_ENABLED"))
	if value == "" {
		return true
	}

	enabled, err := strconv.ParseBool(value)
	if err != nil {
		return false
	}
	return enabled
}

func envOrDefault(key, fallback string) string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	return value
}

// saveSettings writes the settings to the database right away; a managed instance persists only the session cursor and the guest loadpoints.
func saveSettings(s Settings, managed bool) error {
	stored := s
	if managed {
		stored = Settings{SessionCursor: s.SessionCursor, GuestLoadpoints: s.GuestLoadpoints}
	}

	if err := settings.SetJson(keys.Voltshare, stored); err != nil {
		return err
	}
	return settings.Persist()
}

func validateSettings(enabled bool, backendURL, anonKey string) error {
	if enabled || backendURL != "" {
		if err := ValidateBackendURL(backendURL); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidSettings, err)
		}
	}

	if enabled && anonKey == "" {
		return fmt.Errorf("%w: anon key missing", ErrInvalidSettings)
	}

	if len(anonKey) > maxAnonKeyLength {
		return fmt.Errorf("%w: anon key too long", ErrInvalidSettings)
	}

	for _, char := range anonKey {
		if char < '!' || char > '~' {
			return fmt.Errorf("%w: anon key contains invalid characters", ErrInvalidSettings)
		}
	}

	return nil
}
