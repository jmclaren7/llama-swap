package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writePortsConfig(t *testing.T, path string, body string) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte(body), 0o644))
}

func TestConfig_KeepingPortsAcrossReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writePortsConfig(t, path, `
startPort: 7000
models:
  b:
    cmd: server --port ${PORT}
  c:
    cmd: server --port ${PORT}
  fixed:
    cmd: server --port 9000
    proxy: http://127.0.0.1:9000
`)
	first, err := LoadConfigSourcesKeepingPorts(path, "", nil, Config{})
	require.NoError(t, err)
	// At startup the ports are upstream's: sorted model IDs from startPort.
	assert.Equal(t, map[string]int{"b": 7000, "c": 7001}, first.Ports())
	assert.Equal(t, "http://localhost:7001", first.Models["c"].Proxy)

	// "a" sorts first. Upstream's rule would move b and c up by one.
	writePortsConfig(t, path, `
startPort: 7000
models:
  a:
    cmd: server --port ${PORT}
  b:
    cmd: server --port ${PORT}
  c:
    cmd: server --port ${PORT}
  fixed:
    cmd: server --port 9000
    proxy: http://127.0.0.1:9000
`)
	second, err := LoadConfigSourcesKeepingPorts(path, "", nil, first)
	require.NoError(t, err)
	assert.Equal(t, map[string]int{"a": 7002, "b": 7000, "c": 7001}, second.Ports())
	assert.Equal(t, "server --port 7000", second.Models["b"].Cmd)

	// b goes. Its port is not given to a new model in the same reload, as b
	// may still be stopping.
	writePortsConfig(t, path, `
startPort: 7000
models:
  a:
    cmd: server --port ${PORT}
  c:
    cmd: server --port ${PORT}
  d:
    cmd: server --port ${PORT}
`)
	third, err := LoadConfigSourcesKeepingPorts(path, "", nil, second)
	require.NoError(t, err)
	assert.Equal(t, map[string]int{"a": 7002, "c": 7001, "d": 7003}, third.Ports())

	// The reload after that may use it again.
	writePortsConfig(t, path, `
startPort: 7000
models:
  a:
    cmd: server --port ${PORT}
  c:
    cmd: server --port ${PORT}
  d:
    cmd: server --port ${PORT}
  e:
    cmd: server --port ${PORT}
`)
	fourth, err := LoadConfigSourcesKeepingPorts(path, "", nil, third)
	require.NoError(t, err)
	assert.Equal(t, 7000, fourth.Ports()["e"])
}

func TestConfig_KeepingPortsNewStartPort(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writePortsConfig(t, path, "startPort: 7000\nmodels:\n  b:\n    cmd: server --port ${PORT}\n")
	first, err := LoadConfigSourcesKeepingPorts(path, "", nil, Config{})
	require.NoError(t, err)

	writePortsConfig(t, path, "startPort: 8000\nmodels:\n  a:\n    cmd: server --port ${PORT}\n  b:\n    cmd: server --port ${PORT}\n")
	second, err := LoadConfigSourcesKeepingPorts(path, "", nil, first)
	require.NoError(t, err)
	assert.Equal(t, map[string]int{"a": 8000, "b": 8001}, second.Ports())
}

func TestConfig_KeepingPortsWithReplacedSource(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	writePortsConfig(t, path, "models:\n  b:\n    cmd: server --port ${PORT}\n")
	first, err := LoadConfigSourcesKeepingPorts(path, "", nil, Config{})
	require.NoError(t, err)

	edit := []byte("models:\n  a:\n    cmd: server --port ${PORT}\n  b:\n    cmd: server --port ${PORT}\n")
	next, err := LoadConfigSourcesKeepingPorts(path, "", map[string][]byte{path: edit}, first)
	require.NoError(t, err)
	assert.Equal(t, map[string]int{"a": 5801, "b": 5800}, next.Ports())
}

func TestConfig_OtherLoadersRecordNoPorts(t *testing.T) {
	cfg, err := LoadConfigFromReader(strings.NewReader("models:\n  a:\n    cmd: server --port ${PORT}\n"))
	require.NoError(t, err)
	assert.Nil(t, cfg.Ports())
	assert.Equal(t, "server --port 5800", cfg.Models["a"].Cmd)
}
