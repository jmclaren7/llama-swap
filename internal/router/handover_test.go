package router

import (
	"io"
	"strings"
	"testing"
	"time"

	"github.com/mostlygeek/llama-swap/internal/config"
	"github.com/mostlygeek/llama-swap/internal/logmon"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRouter_SameProcess(t *testing.T) {
	base := config.ModelConfig{Cmd: "server --port 9000", Proxy: "http://127.0.0.1:9000", UnloadAfter: 60}
	labels := base
	labels.Name, labels.Description, labels.Aliases = "Big", "the big one", []string{"big"}
	labels.Capacities, labels.EvictCost = map[string]int64{"ram": 10}, 5
	labels.Metadata = map[string]any{"note": "x"}
	labels.Filters = config.ModelFilters{StripParams: "temperature"}
	labels.Capabilities = config.ModelCapConfig{Tools: true, Context: 8192}
	assert.True(t, sameProcess(base, labels), "labels, aliases and scheduling are read from the new config")

	for name, change := range map[string]func(*config.ModelConfig){
		"cmd":   func(m *config.ModelConfig) { m.Cmd += " --ctx-size 4096" },
		"env":   func(m *config.ModelConfig) { m.Env = []string{"A=1"} },
		"proxy": func(m *config.ModelConfig) { m.Proxy = "http://127.0.0.1:9001" },
		"ttl":   func(m *config.ModelConfig) { m.UnloadAfter = 5 },
		// discovery runs when the process starts, and only with it on
		"capabilities.disableAuto": func(m *config.ModelConfig) { m.Capabilities.DisableAuto = true },
		"useModelName":             func(m *config.ModelConfig) { m.UseModelName = "other" },
	} {
		changed := base
		change(&changed)
		assert.False(t, sameProcess(base, changed), name)
	}
}

func TestRouter_HandoverAdoptsUnchangedProcesses(t *testing.T) {
	load := func(body string) config.Config {
		t.Helper()
		cfg, err := config.LoadConfigFromReader(strings.NewReader(body))
		require.NoError(t, err)
		return cfg
	}
	logs := logmon.NewGroup(io.Discard, true, true, true)
	first, err := NewGroup(load(`
models:
  a:
    cmd: server --port 9100
    proxy: http://127.0.0.1:9100
  b:
    cmd: server --port 9101
    proxy: http://127.0.0.1:9101
`), logs)
	require.NoError(t, err)
	next := load(`
models:
  a:
    name: A
    cmd: server --port 9100
    proxy: http://127.0.0.1:9100
  b:
    cmd: server --port 9101 --threads 4
    proxy: http://127.0.0.1:9101
`)
	h := first.HandoverTo(next)
	assert.Empty(t, h.Stops(), "nothing is loaded")

	second, err := NewGroup(next, logs, WithHandover(h))
	require.NoError(t, err)
	assert.Same(t, first.processes["a"], second.processes["a"])
	assert.NotSame(t, first.processes["b"], second.processes["b"])

	// Until it is committed the old router keeps everything.
	assert.False(t, first.handedOff("a"))
	h.Commit()
	assert.True(t, first.handedOff("a"))
	assert.False(t, first.handedOff("b"))
	// second keeps h; through it, it must not keep first and every router
	// before that.
	assert.Same(t, h, second.carry.from)
	assert.Nil(t, h.from)
	assert.Nil(t, h.offers)

	require.NoError(t, first.Shutdown(time.Second))
	// a's context was not cancelled with the router that made it.
	assert.NotEqual(t, "shutdown", string(second.processes["a"].State()))
	require.NoError(t, second.Shutdown(time.Second))
}
