package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/mostlygeek/llama-swap/internal/config"
	"github.com/mostlygeek/llama-swap/internal/configedit"
	"github.com/mostlygeek/llama-swap/internal/logmon"
	"github.com/mostlygeek/llama-swap/internal/process"
	"github.com/mostlygeek/llama-swap/internal/router"
	"github.com/mostlygeek/llama-swap/internal/store/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func simpleResponder(t *testing.T) string {
	t.Helper()
	name := fmt.Sprintf("simple-responder_%s_%s", runtime.GOOS, runtime.GOARCH)
	if runtime.GOOS == "windows" {
		name = "simple-responder.exe"
	}
	binary, err := filepath.Abs(filepath.Join("..", "..", "build", name))
	require.NoError(t, err)
	if _, err := os.Stat(binary); os.IsNotExist(err) {
		t.Skip("run make simple-responder to test real processes")
	}
	return filepath.ToSlash(binary)
}

// freePorts finds n free ports in a row, so that ${PORT} from startPort
// does not land on a server that is already running on this machine.
func freePorts(t *testing.T, n int) int {
	t.Helper()
	for range 50 {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		start := l.Addr().(*net.TCPAddr).Port
		require.NoError(t, l.Close())
		ok := start+n < 65536
		for p := start; ok && p < start+n; p++ {
			l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p))
			if err != nil {
				ok = false
				break
			}
			l.Close()
		}
		if ok {
			return start
		}
	}
	t.Fatal("no free ports")
	return 0
}

// TestServer_ReloadKeepsUnchangedModels runs real processes through a reload
// that adds a model, changes one and relabels another.
func TestServer_ReloadKeepsUnchangedModels(t *testing.T) {
	binary := simpleResponder(t)
	start := freePorts(t, 6)
	path := filepath.Join(t.TempDir(), "config.yaml")
	write := func(body string) {
		t.Helper()
		body = strings.ReplaceAll(body, "BIN", binary)
		body = strings.ReplaceAll(body, "START", fmt.Sprint(start))
		require.NoError(t, os.WriteFile(path, []byte(body), 0o644))
	}
	write(`startPort: START
groups:
  all:
    swap: false
    members: [b, c]
models:
  b:
    cmd: '"BIN" -port ${PORT} -silent -respond b1'
    proxy: http://127.0.0.1:${PORT}
  c:
    cmd: '"BIN" -port ${PORT} -silent -respond c1'
    proxy: http://127.0.0.1:${PORT}
`)
	st, err := sqlite.New("", "")
	require.NoError(t, err)
	defer st.Close()
	logs := logmon.NewGroup(io.Discard, true, true, true)

	cfg1, err := config.LoadConfigSourcesKeepingPorts(path, "", nil, config.Config{})
	require.NoError(t, err)
	s1, err := New(cfg1, logs, nil, st, BuildInfo{}, nil, nil, nil, nil)
	require.NoError(t, err)

	ask := func(s *Server, id string) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(fmt.Sprintf(`{"model":%q,"messages":[]}`, id)))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		return w.Body.String()
	}
	assert.Contains(t, ask(s1, "b"), "b1")
	assert.Contains(t, ask(s1, "c"), "c1")
	require.Len(t, s1.local.RunningModels(), 2)
	bSince := s1.local.RunningStatus()["b"].ReadySince

	// a sorts first, which used to move b and c to other ports. b gets a new
	// description only; c runs with another argument.
	write(`startPort: START
groups:
  all:
    swap: false
    members: [a, b, c]
models:
  a:
    cmd: '"BIN" -port ${PORT} -silent -respond a1'
    proxy: http://127.0.0.1:${PORT}
  b:
    description: relabelled
    cmd: '"BIN" -port ${PORT} -silent -respond b1'
    proxy: http://127.0.0.1:${PORT}
  c:
    cmd: '"BIN" -port ${PORT} -silent -respond c2'
    proxy: http://127.0.0.1:${PORT}
`)
	cfg2, err := config.LoadConfigSourcesKeepingPorts(path, "", nil, s1.Config())
	require.NoError(t, err)
	handover := s1.HandoverTo(cfg2)
	assert.Equal(t, []string{"c"}, handover.Stops())

	s2, err := New(cfg2, logs, nil, st, BuildInfo{}, nil, nil, nil, nil, router.WithHandover(handover))
	require.NoError(t, err)
	handover.Commit()
	require.NoError(t, s1.Shutdown(3*time.Second))

	running := s2.local.RunningStatus()
	require.Equal(t, process.StateReady, running["b"].State, "b kept running")
	assert.Equal(t, bSince, running["b"].ReadySince, "b was not restarted")
	_, cRunning := running["c"]
	assert.False(t, cRunning, "c was stopped for its change")

	assert.Contains(t, ask(s2, "b"), "b1")
	assert.Contains(t, ask(s2, "a"), "a1")
	assert.Contains(t, ask(s2, "c"), "c2")
	assert.Equal(t, bSince, s2.local.RunningStatus()["b"].ReadySince)

	// The process b kept belongs to s2 now, and stops with it.
	bPort := cfg2.Ports()["b"]
	require.NoError(t, s2.Shutdown(3*time.Second))
	assert.Empty(t, s2.local.RunningModels())
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", bPort), time.Second)
	if err == nil {
		conn.Close()
		t.Errorf("b still listens on %d after the server that owns it shut down", bPort)
	}
}

// TestServer_ModelEditDryRunSaysWhatStops checks the stops list a dry run of
// the Settings tab gets.
func TestServer_ModelEditDryRunSaysWhatStops(t *testing.T) {
	binary := simpleResponder(t)
	start := freePorts(t, 4)
	path := filepath.Join(t.TempDir(), "config.yaml")
	body := strings.NewReplacer("BIN", binary, "START", fmt.Sprint(start)).Replace(`startPort: START
models:
  b:
    name: B
    cmd: '"BIN" -port ${PORT} -silent'
    proxy: http://127.0.0.1:${PORT}
    ttl: 600
  c:
    cmd: '"BIN" -port ${PORT} -silent'
    proxy: http://127.0.0.1:${PORT}
    ttl: 600
`)
	require.NoError(t, os.WriteFile(path, []byte(body), 0o644))
	st, err := sqlite.New("", "")
	require.NoError(t, err)
	defer st.Close()
	cfg, err := config.LoadConfigSourcesKeepingPorts(path, "", nil, config.Config{})
	require.NoError(t, err)
	s, err := New(cfg, logmon.NewGroup(io.Discard, true, true, true), nil, st, BuildInfo{}, nil, nil, nil, nil)
	require.NoError(t, err)
	defer s.Shutdown(3 * time.Second)
	s.SetConfigEditor(&configedit.Editor{ConfigPath: path, Watching: true})

	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"b","messages":[]}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())

	stops := func(method, target, body string) []string {
		t.Helper()
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(method, target, strings.NewReader(body)))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Contains(t, w.Body.String(), `"stops":`)
		var got apiModelChange
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		return got.Stops
	}
	assert.Empty(t, stops(http.MethodPut, "/api/config/models/b?dry_run=true", `{"name":"Bee"}`), "a label does not touch the process")
	assert.Equal(t, []string{"b"}, stops(http.MethodPut, "/api/config/models/b?dry_run=true", `{"ttl":300}`))
	assert.Empty(t, stops(http.MethodPut, "/api/config/models/c?dry_run=true", `{"ttl":300}`), "c is not loaded")
	assert.Equal(t, []string{"b"}, stops(http.MethodDelete, "/api/config/models/b?dry_run=true", ""))
	assert.Empty(t, stops(http.MethodDelete, "/api/config/models/c?dry_run=true", ""))
	assert.Equal(t, process.StateReady, s.local.RunningModels()["b"], "a dry run stops nothing")
}
