package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/evcc-io/evcc/server/voltshare"
	"github.com/evcc-io/evcc/util/config"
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

// RemoteConfigAllowed reports whether a config call from Voltshare may reach evcc: devices only from evcc templates, and none that uses Home Assistant.
func RemoteConfigAllowed(method, path string, body []byte) bool {
	if method != http.MethodPost && method != http.MethodPut {
		return true
	}

	if path == "/api/config/circuits" {
		return false
	}

	segments := strings.Split(strings.TrimPrefix(path, "/api/config/"), "/")
	if segments[0] != "devices" && segments[0] != "test" {
		return true
	}

	if len(segments) < 2 {
		return false
	}

	class, err := templates.ClassString(segments[1])
	if err != nil {
		return false
	}

	// evcc instantiates an existing device with its stored type
	existing := len(segments) > 2
	if existing && !isStoredTemplate(segments[len(segments)-1]) {
		return false
	}

	req, err := decodeDeviceConfig(bytes.NewReader(body), class)
	if err != nil || req.Yaml != "" || !strings.EqualFold(req.Type, typeTemplate) {
		return false
	}

	return isRemoteTemplateAllowed(class, req)
}

func isStoredTemplate(id string) bool {
	number, err := strconv.Atoi(id)
	if err != nil {
		return false
	}

	stored, err := config.ConfigByID(number)
	return err == nil && strings.EqualFold(stored.Type, typeTemplate)
}

func isRemoteTemplateAllowed(class templates.Class, req configReq) bool {
	name, ok := req.Other[typeTemplate].(string)
	if !ok {
		return false
	}

	template, err := templates.ByName(class, name)
	if err != nil {
		return false
	}

	if hasUnquotedLineBreak(template, req.Other) || configHasCriticalPlugin(class, req) {
		return false
	}

	instance, err := templates.RenderInstance(context.Background(), class, req.Other)
	if err != nil {
		return false
	}

	return !isHomeAssistant(instance.Type) && !usesHomeAssistant(instance.Other)
}

// hasUnquotedLineBreak finds values that could add own yaml lines to the template, because evcc quotes only string parameters.
func hasUnquotedLineBreak(template templates.Template, values map[string]any) bool {
	for key, value := range values {
		index, param := template.ParamByName(key)
		if index == -1 || param.Type == templates.TypeString {
			continue
		}

		if strings.ContainsAny(fmt.Sprint(value), "\r\n") {
			return true
		}
	}
	return false
}

func usesHomeAssistant(value any) bool {
	switch typed := value.(type) {
	case map[string]any:
		for key, entry := range typed {
			if text, ok := entry.(string); ok && isPluginKey(key) && isHomeAssistant(text) {
				return true
			}
			if usesHomeAssistant(entry) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(typed, usesHomeAssistant)
	}
	return false
}

func isPluginKey(key string) bool {
	return strings.EqualFold(key, "source") || strings.EqualFold(key, "type") || strings.EqualFold(key, typeTemplate)
}

func isHomeAssistant(name string) bool {
	return strings.HasPrefix(strings.ToLower(name), "homeassistant")
}
