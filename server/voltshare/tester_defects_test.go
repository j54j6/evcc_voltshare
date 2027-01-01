package voltshare

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefectExecutorContainsHandlerPanic(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic("handler bug")
	})
	executor := NewExecutor(handler, testTokenFunc, authNotDisabled, noScript)

	var result Result
	assert.NotPanics(t, func() {
		result = executor.Execute("POST", "/api/loadpoints/1/mode/pv", nil, true)
	})
	assert.Equal(t, http.StatusInternalServerError, result.Status)
}

func TestDefectConcurrentConfigureLeaksLoop(t *testing.T) {
	resetEnvironment(t)
	backend, _ := newFakeBackend(t)

	var polls atomic.Int64
	counting := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/controller_poll") {
			polls.Add(1)
		}
		backend.serve(w, r)
	}))
	t.Cleanup(counting.Close)

	evcc := &fakeEvcc{sessions: `[]`}
	v := newTestVoltshare(t, evcc, nil)

	for range 20 {
		var wg sync.WaitGroup
		for range 2 {
			wg.Go(func() {
				_ = v.Configure(true, counting.URL, "anon", true)
			})
		}
		wg.Wait()
	}

	require.NoError(t, v.Configure(false, counting.URL, "anon", true))

	time.Sleep(100 * time.Millisecond)
	before := polls.Load()
	time.Sleep(300 * time.Millisecond)
	assert.Equal(t, before, polls.Load(), "polls continue after disable: an orphaned loop is still running")
}
