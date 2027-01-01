package voltshare

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/evcc-io/evcc/util"
)

const (
	maxCommandBody   = 64 << 10
	maxTextResponse  = 64 << 10
	executionTimeout = 30 * time.Second
	tokenLifetime    = time.Minute
)

type Result struct {
	Status int
	Body   json.RawMessage
}

type Executor struct {
	log           *util.Logger
	handler       http.Handler
	generateToken func(time.Duration) (string, error)
	authDisabled  func() bool
	embedsScript  func(method, path string, body []byte) bool
}

// NewExecutor takes embedsScript to reject script plugin configs while evcc runs without auth.
func NewExecutor(handler http.Handler, generateToken func(time.Duration) (string, error), authDisabled func() bool, embedsScript func(method, path string, body []byte) bool) *Executor {
	executor := &Executor{
		log:           util.NewLogger("voltshare"),
		handler:       handler,
		generateToken: generateToken,
		authDisabled:  authDisabled,
		embedsScript:  embedsScript,
	}
	return executor
}

// Execute checks the allowlist and, when allowed, serves the call through the evcc router without an admin password.
func (e *Executor) Execute(method, target string, body json.RawMessage, allowConfig bool) Result {
	tier := Classify(method, target)
	if tier == TierDenied {
		return errorResult(http.StatusForbidden, "not_allowed")
	}

	if tier == TierConfig && !allowConfig {
		return errorResult(http.StatusForbidden, "config_disabled")
	}

	if len(body) > maxCommandBody {
		return errorResult(http.StatusRequestEntityTooLarge, "body_too_large")
	}

	if tier == TierConfig && e.authDisabled() && e.embedsScript(method, target, body) {
		return errorResult(http.StatusForbidden, "script_not_allowed")
	}

	token, err := e.generateToken(tokenLifetime)
	if err != nil {
		return errorResult(http.StatusInternalServerError, "token_failed")
	}

	ctx, cancel := context.WithTimeout(context.Background(), executionTimeout)
	defer cancel()

	var requestBody io.Reader = http.NoBody
	if hasBody(body) {
		requestBody = bytes.NewReader(body)
	}

	req, err := http.NewRequestWithContext(ctx, method, "http://127.0.0.1"+target, requestBody)
	if err != nil {
		return errorResult(http.StatusBadRequest, "invalid_request")
	}

	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: "auth", Value: token})

	return e.serve(req)
}

// serve contains handler panics, which net/http would recover for network requests.
func (e *Executor) serve(req *http.Request) (result Result) {
	defer func() {
		recovered := recover()
		if recovered == nil {
			return
		}

		e.log.ERROR.Println(shorten(fmt.Sprintf("handler panic on %s %s: %v", req.Method, req.URL.Path, recovered)))
		result = errorResult(http.StatusInternalServerError, "handler_panic")
	}()

	recorder := httptest.NewRecorder()
	e.handler.ServeHTTP(recorder, req)

	return Result{Status: recorder.Code, Body: wrapResponse(recorder.Body.Bytes())}
}

func hasBody(body json.RawMessage) bool {
	trimmed := bytes.TrimSpace(body)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
}

func wrapResponse(body []byte) json.RawMessage {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) > 0 && json.Valid(trimmed) {
		return trimmed
	}

	if len(body) > maxTextResponse {
		body = body[:maxTextResponse]
	}

	wrapped, _ := json.Marshal(map[string]string{"text": string(body)})
	return wrapped
}

func errorResult(status int, code string) Result {
	body, _ := json.Marshal(map[string]string{"error": code})
	return Result{Status: status, Body: body}
}
