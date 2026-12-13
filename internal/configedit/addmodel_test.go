package configedit

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mostlygeek/llama-swap/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const capacityConfig = `macros:
  models: /srv/models
  server: /bin/true --port ${PORT}

models:

  # ------------------------------------------------------------ pool a ----

  "big-q6":
    name: "Big (Q6)"
    description: "The big one."
    # a client asks for it by this name
    aliases:
      - "big"
    cmd: |
      ${server}
      -m ${models}/big-q6-00001-of-00002.gguf
      --ctx-size 65536
    ttl: 3600
    capacities:
      a: 52500   # 51.3 GiB measured
    # keep it loaded if possible
    evict_cost: 10

  # ------------------------------------------------------------ pool b ----
  # the card's models

  "small":
    cmd: ${server} --model=/srv/models/small.gguf
    capacities:
      b: 350


routing:
  router:
    use: capacity
    settings:
      capacity:
        pools:
          a: 90000
          b: 11800
`

func TestConfigEdit_Templates(t *testing.T) {
	e, path := writeConfig(t, capacityConfig)
	got, err := e.Templates()
	require.NoError(t, err)
	assert.Equal(t, []Template{
		{ID: "big-q6", Source: path, ModelArg: "${models}/big-q6-00001-of-00002.gguf", Capacities: []Capacity{{Pool: "a", Value: 52500}}},
		{ID: "small", Source: path, ModelArg: "/srv/models/small.gguf", Capacities: []Capacity{{Pool: "b", Value: 350}}},
	}, got)

	e, _ = writeConfig(t, `models:
  flow: {cmd: "/bin/true -m /a.gguf --port ${PORT}"}
  noarg:
    cmd: /bin/true --port ${PORT}
  quoted:
    cmd: /bin/true -m "/my models/a.gguf" --port ${PORT}
  anchored: &base
    cmd: /bin/true -m /a.gguf --port ${PORT}
  good:
    cmd: /bin/true --port ${PORT} --model /b.gguf
`)
	got, err = e.Templates()
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "good", got[0].ID)
	assert.Equal(t, "/b.gguf", got[0].ModelArg)
}

func TestConfigEdit_AddModel(t *testing.T) {
	e, path := writeConfig(t, capacityConfig)
	a := Addition{
		ID:           "big-q8",
		From:         "big-q6",
		Name:         `Big "Q8"`,
		Description:  "Added from the web UI.",
		ModelArg:     "${models}/Big-Q8-00001-of-00002.gguf",
		Capacities:   map[string]int{"a": 63400},
		CapacityNote: "estimated from big-q6, not measured",
		Check: func(m config.ModelConfig) error {
			if !strings.Contains(m.Cmd, "-m /srv/models/Big-Q8-00001-of-00002.gguf") {
				return errors.New("wrong file in " + m.Cmd)
			}
			return nil
		},
	}
	block := `  "big-q8":
    name: "Big \"Q8\""
    description: "Added from the web UI."
    cmd: |
      ${server}
      -m ${models}/Big-Q8-00001-of-00002.gguf
      --ctx-size 65536
    ttl: 3600
    capacities:
      a: 63400   # estimated from big-q6, not measured
    # keep it loaded if possible
    evict_cost: 10`

	got, err := e.AddModel(a, false)
	require.NoError(t, err)
	assert.Equal(t, Added{ID: "big-q8", Source: path, Block: block}, got)
	assert.Equal(t, capacityConfig, readFile(t, path), "a dry run writes nothing")

	_, err = e.AddModel(a, true)
	require.NoError(t, err)
	want := strings.Replace(capacityConfig,
		"    evict_cost: 10\n\n  # ----",
		"    evict_cost: 10\n\n"+block+"\n\n  # ----", 1)
	assert.Equal(t, want, readFile(t, path), "the new block sits below the copied one, in its section")

	cfg, err := config.LoadConfigSources(path, "")
	require.NoError(t, err)
	assert.Empty(t, cfg.Models["big-q8"].Aliases)
	assert.Equal(t, []string{"big"}, cfg.Models["big-q6"].Aliases)

	_, err = e.AddModel(a, true)
	assert.ErrorIs(t, err, ErrModelExists)
}

func TestConfigEdit_AddModelPlacement(t *testing.T) {
	t.Run("after the last model, before the next section", func(t *testing.T) {
		e, path := writeConfig(t, capacityConfig)
		_, err := e.AddModel(Addition{ID: "small-2", From: "small", ModelArg: "/srv/models/other.gguf"}, true)
		require.NoError(t, err)
		assert.Contains(t, readFile(t, path), `    capacities:
      b: 350

  "small-2":
    cmd: ${server} --model=/srv/models/other.gguf
    capacities:
      b: 350


routing:
`)
	})

	t.Run("at the end of a file without a final newline", func(t *testing.T) {
		e, path := writeConfig(t, "models:\n  one:\n    cmd: /bin/true -m /a.gguf --port ${PORT}")
		_, err := e.AddModel(Addition{ID: "two", From: "one", ModelArg: "/b.gguf"}, true)
		require.NoError(t, err)
		assert.Equal(t, "models:\n  one:\n    cmd: /bin/true -m /a.gguf --port ${PORT}\n\n  two:\n    cmd: /bin/true -m /b.gguf --port ${PORT}", readFile(t, path))
	})

	t.Run("an unquoted ID that YAML would not read as text is quoted", func(t *testing.T) {
		e, path := writeConfig(t, "models:\n  one:\n    cmd: /bin/true -m /a.gguf --port ${PORT}\n")
		_, err := e.AddModel(Addition{ID: "123", From: "one", ModelArg: "/b.gguf"}, true)
		require.NoError(t, err)
		assert.Contains(t, readFile(t, path), "\n  \"123\":\n    cmd: /bin/true -m /b.gguf")
	})

	t.Run("CRLF line endings are kept", func(t *testing.T) {
		e, path := writeConfig(t, "models:\r\n  one:\r\n    cmd: /bin/true -m /a.gguf --port ${PORT}\r\n")
		_, err := e.AddModel(Addition{ID: "two", From: "one", ModelArg: "/b.gguf"}, true)
		require.NoError(t, err)
		assert.Equal(t, "models:\r\n  one:\r\n    cmd: /bin/true -m /a.gguf --port ${PORT}\r\n\r\n  two:\r\n    cmd: /bin/true -m /b.gguf --port ${PORT}\r\n", readFile(t, path))
	})

	t.Run("in the config-dir file that defines the copied model", func(t *testing.T) {
		dir := t.TempDir()
		main := filepath.Join(dir, "config.yaml")
		extra := filepath.Join(dir, "conf.d", "extra.yaml")
		require.NoError(t, os.Mkdir(filepath.Dir(extra), 0o755))
		require.NoError(t, os.WriteFile(main, []byte("models:\n  one:\n    cmd: /bin/true -m /a.gguf --port ${PORT}\n"), 0o644))
		require.NoError(t, os.WriteFile(extra, []byte("models:\n  two:\n    cmd: /bin/true -m /b.gguf --port ${PORT}\n"), 0o644))
		e := &Editor{ConfigPath: main, ConfigDir: filepath.Dir(extra), Watching: true}

		got, err := e.AddModel(Addition{ID: "three", From: "two", ModelArg: "/c.gguf"}, true)
		require.NoError(t, err)
		assert.Equal(t, extra, got.Source)
		assert.Contains(t, readFile(t, extra), "  three:\n    cmd: /bin/true -m /c.gguf")
		assert.NotContains(t, readFile(t, main), "three")
	})
}

func TestConfigEdit_AddModelRejects(t *testing.T) {
	ok := Addition{ID: "new", From: "big-q6", ModelArg: "${models}/new.gguf"}
	with := func(change func(*Addition)) Addition {
		a := ok
		change(&a)
		return a
	}
	tests := []struct {
		name string
		a    Addition
		want error
	}{
		{"ID with a space", with(func(a *Addition) { a.ID = "two words" }), ErrInvalidModel},
		{"empty ID", with(func(a *Addition) { a.ID = "" }), ErrInvalidModel},
		{"ID of a model", with(func(a *Addition) { a.ID = "small" }), ErrModelExists},
		{"ID that is an alias", with(func(a *Addition) { a.ID = "big" }), ErrModelExists},
		{"unknown model to copy", with(func(a *Addition) { a.From = "missing" }), ErrModelNotFound},
		{"path with a space", with(func(a *Addition) { a.ModelArg = "/srv/my model.gguf" }), ErrInvalidModel},
		{"path that adds an argument", with(func(a *Addition) { a.ModelArg = "/a.gguf\n--rpc" }), ErrInvalidModel},
		{"path that starts a comment", with(func(a *Addition) { a.ModelArg = "/a.gguf#" }), ErrInvalidModel},
		{"name over two lines", with(func(a *Addition) { a.Name = "a\nb: c" }), ErrInvalidModel},
		{"description over two lines", with(func(a *Addition) { a.Description = "a\nb" }), ErrInvalidModel},
		{"note over two lines", with(func(a *Addition) { a.CapacityNote = "a\nb" }), ErrInvalidModel},
		{"pool the copied model lacks", with(func(a *Addition) { a.Capacities = map[string]int{"b": 1} }), ErrInvalidModel},
		{"negative capacity", with(func(a *Addition) { a.Capacities = map[string]int{"a": -1} }), ErrInvalidModel},
		{"check refuses", with(func(a *Addition) { a.Check = func(config.ModelConfig) error { return errors.New("no") } }), ErrUnsupported},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, path := writeConfig(t, capacityConfig)
			_, err := e.AddModel(tt.a, true)
			assert.ErrorIs(t, err, tt.want)
			assert.Equal(t, capacityConfig, readFile(t, path))
		})
	}

	t.Run("config that does not load", func(t *testing.T) {
		e, _ := writeConfig(t, "models:\n  one:\n    cmd: /bin/true -m /a.gguf\n    proxy: http://x:${PORT}\n")
		_, err := e.AddModel(Addition{ID: "two", From: "one", ModelArg: "/b.gguf"}, true)
		assert.ErrorIs(t, err, ErrUnsupported)
	})
}

func TestConfigEdit_AddModelReload(t *testing.T) {
	e, _ := writeConfig(t, capacityConfig)
	reloaded := make(chan struct{}, 1)
	e.Watching = false
	e.Reload = func() { reloaded <- struct{}{} }

	_, err := e.AddModel(Addition{ID: "dry", From: "small", ModelArg: "/a.gguf"}, false)
	require.NoError(t, err)
	_, err = e.AddModel(Addition{ID: "new", From: "small", ModelArg: "/a.gguf"}, true)
	require.NoError(t, err)
	<-reloaded
	assert.Empty(t, reloaded, "only the write reloads")
}

func TestConfigEdit_ModelArg(t *testing.T) {
	tests := []struct {
		cmd  string
		want string
		ok   bool
	}{
		{"llama-server -m /a.gguf --port 1", "/a.gguf", true},
		{"llama-server\n--model\n/a.gguf", "/a.gguf", true},
		{"llama-server --model=/a.gguf", "/a.gguf", true},
		{"llama-server --model-draft /d.gguf -md /e.gguf", "", false},
		{`llama-server -m "/my models/a.gguf"`, "", false},
		{"llama-server --port 1", "", false},
	}
	for _, tt := range tests {
		got, ok := ModelArg(tt.cmd)
		assert.Equal(t, tt.want, got, tt.cmd)
		assert.Equal(t, tt.ok, ok, tt.cmd)
	}
}
