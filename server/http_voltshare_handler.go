package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/evcc-io/evcc/server/voltshare"
	"github.com/evcc-io/evcc/util/templates"
)

const maxVoltshareRequestBody = 64 << 10

func voltshareInfoHandler(v *voltshare.Voltshare) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		jsonWrite(w, v.Info())
	}
}

func voltshareUpdateHandler(v *voltshare.Voltshare) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		// a foreign website cannot send this content type without a CORS preflight
		mediaType, _, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
		if err != nil || mediaType != "application/json" {
			jsonError(w, http.StatusUnsupportedMediaType, errors.New("application/json required"))
			return
		}

		var body struct {
			Enabled     bool   `json:"enabled"`
			BackendURL  string `json:"backendUrl"`
			AnonKey     string `json:"anonKey"`
			AllowConfig bool   `json:"allowConfig"`
		}

		decoder := json.NewDecoder(http.MaxBytesReader(w, req.Body, maxVoltshareRequestBody))
		if err := decoder.Decode(&body); err != nil {
			jsonError(w, http.StatusBadRequest, err)
			return
		}

		err = v.Configure(body.Enabled, body.BackendURL, body.AnonKey, body.AllowConfig)
		if err != nil {
			jsonError(w, voltshareErrorStatus(err), err)
			return
		}

		jsonWrite(w, v.Info())
	}
}

func voltsharePairingCodeHandler(v *voltshare.Voltshare) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		pairing, err := v.NewPairingCode(req.Context())
		if err != nil && voltshareErrorStatus(err) == http.StatusConflict {
			jsonError(w, http.StatusConflict, err)
			return
		}

		if err != nil {
			jsonError(w, http.StatusBadGateway, err)
			return
		}

		jsonWrite(w, pairing)
	}
}

func voltshareResetHandler(v *voltshare.Voltshare) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		if err := v.Reset(); err != nil {
			jsonError(w, voltshareErrorStatus(err), err)
			return
		}

		jsonWrite(w, v.Info())
	}
}

func voltshareErrorStatus(err error) int {
	if errors.Is(err, voltshare.ErrManaged) || errors.Is(err, voltshare.ErrLinked) || errors.Is(err, voltshare.ErrNotRegistered) {
		return http.StatusConflict
	}

	if errors.Is(err, voltshare.ErrInvalidSettings) {
		return http.StatusBadRequest
	}

	return http.StatusInternalServerError
}

// ConfigEmbedsScript reports whether a config call would instantiate a script plugin, using the detection of the admin password check; undecodable bodies count as script.
func ConfigEmbedsScript(method, path string, body []byte) bool {
	if method != http.MethodPost && method != http.MethodPut {
		return false
	}

	if path == "/api/config/circuits" {
		return configHasCriticalPlugin(templates.Circuit, configReq{Yaml: string(body)})
	}

	segments := strings.Split(strings.TrimPrefix(path, "/api/config/"), "/")
	if len(segments) < 2 || (segments[0] != "devices" && segments[0] != "test") {
		return false
	}

	class, err := templates.ClassString(segments[1])
	if err != nil {
		return true
	}

	req, err := decodeDeviceConfig(bytes.NewReader(body), class)
	if err != nil {
		return true
	}

	if segments[0] == "devices" && len(segments) == 3 && storedConfigUnchanged(segments[2], req) {
		return false
	}

	return configHasCriticalPlugin(class, req)
}

func storedConfigUnchanged(id string, req configReq) bool {
	number, err := strconv.Atoi(id)
	if err != nil {
		return false
	}
	return configUnchanged(number, req)
}
