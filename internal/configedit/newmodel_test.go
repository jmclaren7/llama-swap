package configedit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mostlygeek/llama-swap/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfigEdit_CreateConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	created, err := CreateConfig(path)
	require.NoError(t, err)
	assert.True(t, created)
	cfg, err := config.LoadConfig(path)
	require.NoError(t, err)
	assert.Empty(t, cfg.Models)

	require.NoError(t, os.WriteFile(path, []byte("mine"), 0o644))
	created, err = CreateConfig(path)
	require.NoError(t, err)
	assert.False(t, created)
	assert.Equal(t, "mine", readFile(t, path), "a file that is there is never touched")

	_, err = CreateConfig(filepath.Join(t.TempDir(), "missing", "config.yaml"))
	assert.Error(t, err)
}

func TestConfigEdit_AddNewModel(t *testing.T) {
	add := Addition{
		ID: "first", Name: "First", ModelArg: "/srv/models/first.gguf",
		Server: &NewServer{Path: "/usr/bin/llama-server"}, Options: map[string]string{"ctx-size": "8192"},
	}
	const block = `  "first":
    name: "First"
    cmd: |
      /usr/bin/llama-server --host 127.0.0.1 --port ${PORT}
      -m /srv/models/first.gguf
      --ctx-size 8192`

	for name, tc := range map[string]struct{ before, after string }{
		"an empty map":                {"# mine\nmodels: {}\nlogLevel: info\n", "# mine\nmodels:\n" + block + "\nlogLevel: info\n"},
		"an empty map with a comment": {"models: {}   # none yet\n", "models: # none yet\n" + block + "\n"},
		"a key with nothing under it": {"models:\n  # examples go here\nlogLevel: info\n", "models:\n" + block + "\n  # examples go here\nlogLevel: info\n"},
		"no models key":               {"logLevel: info\n", "logLevel: info\n\nmodels:\n" + block + "\n"},
		"no line break at the end":    {"logLevel: info", "logLevel: info\n\nmodels:\n" + block + "\n"},
		"a file with only comments":   {"# later\n\n", "# later\n\nmodels:\n" + block + "\n"},
		"an empty file":               {"", "models:\n" + block + "\n"},
		"windows line ends":           {"models: {}\r\nlogLevel: info\r\n", strings.ReplaceAll("models:\n"+block+"\nlogLevel: info\n", "\n", "\r\n")},
		"after the last model": {
			"models:\n    one:\n        cmd: serve ${PORT}\n\n# the rest\nlogLevel: info\n",
			"models:\n    one:\n        cmd: serve ${PORT}\n\n    first:\n        name: \"First\"\n        cmd: |\n          /usr/bin/llama-server --host 127.0.0.1 --port ${PORT}\n          -m /srv/models/first.gguf\n          --ctx-size 8192\n\n# the rest\nlogLevel: info\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			e, path := writeConfig(t, tc.before)
			drafted, err := e.AddModel(add, false)
			require.NoError(t, err)
			assert.Equal(t, tc.before, readFile(t, path), "a draft writes nothing")

			added, err := e.AddModel(add, true)
			require.NoError(t, err)
			assert.Equal(t, drafted.Block, added.Block)
			assert.Equal(t, tc.after, readFile(t, path))
			cmd := loadModels(t, path)["first"].Cmd
			assert.Contains(t, cmd, "-m /srv/models/first.gguf")

			second := add
			second.ID, second.ModelArg = "second", "/srv/models/second.gguf"
			_, err = e.AddModel(second, true)
			require.NoError(t, err, "another one fits after it")
			assert.Contains(t, loadModels(t, path), "second")
			_, err = e.AddModel(add, true)
			assert.ErrorIs(t, err, ErrModelExists)
		})
	}

	t.Run("embedding models, pools and a projector", func(t *testing.T) {
		e, path := writeConfig(t, "routing:\n  router:\n    use: capacity\n    settings:\n      capacity:\n        pools: {gpu: 100, ram: 100}\nmodels: {}\n")
		a := Addition{
			ID: "embed", ModelArg: "/srv/embed.gguf", Server: &NewServer{Path: "/usr/bin/llama-server", Embedding: true, Pools: []string{"gpu", "ram"}},
			Capacities: map[string]int{"gpu": 40, "ram": 0}, CapacityNote: "guess", Projector: strp("/srv/mmproj.gguf"),
		}
		added, err := e.AddModel(a, true)
		require.NoError(t, err)
		assert.Equal(t, `  "embed":
    cmd: |
      /usr/bin/llama-server --host 127.0.0.1 --port ${PORT}
      -m /srv/embed.gguf
      --embedding
      --mmproj /srv/mmproj.gguf
    capacities:
      gpu: 40   # guess
      ram: 0   # guess`, added.Block)
		assert.EqualValues(t, 40, loadModels(t, path)["embed"].Capacities["gpu"])
	})

	t.Run("what it refuses", func(t *testing.T) {
		text := "models: {}\n"
		e, path := writeConfig(t, text)
		for name, change := range map[string]func(a *Addition){
			"a server path that carries an argument": func(a *Addition) { a.Server = &NewServer{Path: "/bin/sh -c id"} },
			"a server path with a line break":        func(a *Addition) { a.Server = &NewServer{Path: "/bin/x\n      --rpc"} },
			"a file path that carries an argument":   func(a *Addition) { a.ModelArg = "/x.gguf --rpc h:1" },
			"another server's option":                func(a *Addition) { a.Options = map[string]string{"sd-steps": "4"} },
			"an ID with a space":                     func(a *Addition) { a.ID = "new model" },
		} {
			a := add
			change(&a)
			_, err := e.AddModel(a, true)
			assert.ErrorIs(t, err, ErrInvalidModel, name)
		}
		assert.Equal(t, text, readFile(t, path))

		e, _ = writeConfig(t, "models: {one: {cmd: 'serve ${PORT}'}}\n")
		_, err := e.AddModel(add, true)
		assert.ErrorIs(t, err, ErrUnsupported)
		e, _ = writeConfig(t, "{logLevel: info}\n")
		_, err = e.AddModel(add, true)
		assert.ErrorIs(t, err, ErrUnsupported)
	})
}
