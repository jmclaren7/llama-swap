package configedit

import (
	"strings"
	"testing"

	"github.com/mostlygeek/llama-swap/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func strp(s string) *string { return &s }
func intp(n int) *int       { return &n }

func loadModels(t *testing.T, path string) map[string]config.ModelConfig {
	t.Helper()
	cfg, err := config.LoadConfig(path)
	require.NoError(t, err)
	return cfg.Models
}

func TestConfigEdit_CmdOptions(t *testing.T) {
	block := []string{
		"cmd: |",
		"  ${server} --jinja",
		"  # --ctx-size 1 is a note, not an argument",
		"  -m ${models}/a.gguf",
		"  --ctx-size 65536 -np 2",
		"  --lazy-mode=auto",
		"",
	}
	set := func(lines []string, values map[string]string) string {
		t.Helper()
		out, err := setCmdOptions(lines, yaml.LiteralStyle, values)
		require.NoError(t, err)
		return strings.Join(out, "\n")
	}

	got := set(block, map[string]string{"ctx-size": "32768", "lazy-mode": "on", "jinja": "off", "temp": "0.7", "parallel": ""})
	assert.Equal(t, strings.Join([]string{
		"cmd: |",
		"  ${server} --no-jinja",
		"  # --ctx-size 1 is a note, not an argument",
		"  -m ${models}/a.gguf",
		"  --ctx-size 32768",
		"  --lazy-mode=on",
		"  --temp 0.7",
		"",
	}, "\n"), got)

	t.Run("a line left empty goes", func(t *testing.T) {
		got := set(block, map[string]string{"lazy-mode": "", "ctx-size": "", "parallel": ""})
		assert.Equal(t, "cmd: |\n  ${server} --jinja\n  # --ctx-size 1 is a note, not an argument\n  -m ${models}/a.gguf\n", got)
	})

	t.Run("the last use decides and the earlier ones go", func(t *testing.T) {
		got := set([]string{"cmd: |", "  srv -c 1 --ctx-size 2", "  -c 3 -m a.gguf"}, map[string]string{"ctx-size": "4"})
		assert.Equal(t, "cmd: |\n  srv\n  -c 4 -m a.gguf", got)
	})

	t.Run("a switch with no off spelling is taken out", func(t *testing.T) {
		got := set([]string{"cmd: |", "  srv --cpu-moe", "  -m a.gguf"}, map[string]string{"cpu-moe": "off"})
		assert.Equal(t, "cmd: |\n  srv\n  -m a.gguf", got)
		got = set([]string{"cmd: |", "  srv", "  -m a.gguf"}, map[string]string{"cpu-moe": "on"})
		assert.Equal(t, "cmd: |\n  srv\n  -m a.gguf\n  --cpu-moe", got)
	})

	t.Run("continuation lines", func(t *testing.T) {
		got := set([]string{"cmd: |", "  srv \\", "    --ctx-size 8192 \\", "    -m a.gguf"}, map[string]string{"ctx-size": "", "top-k": "20"})
		assert.Equal(t, "cmd: |\n  srv \\\n    -m a.gguf\n    --top-k 20", got)
	})

	t.Run("an argument on the key line is changed there", func(t *testing.T) {
		got := set([]string{"cmd: srv -m a.gguf --ctx-size 4096"}, map[string]string{"ctx-size": "8192"})
		assert.Equal(t, "cmd: srv -m a.gguf --ctx-size 8192", got)
	})

	for name, tc := range map[string]struct {
		lines  []string
		style  yaml.Style
		values map[string]string
		want   error
	}{
		"nothing to add to":  {[]string{"cmd: srv -m a.gguf"}, 0, map[string]string{"ctx-size": "8192"}, ErrUnsupported},
		"quoted cmd":         {[]string{`cmd: "srv`, `  -m a.gguf"`}, yaml.DoubleQuotedStyle, map[string]string{"ctx-size": "8192"}, ErrUnsupported},
		"quotes on the line": {[]string{"cmd: |", `  srv --ctx-size 1 --alias "my model"`}, yaml.LiteralStyle, map[string]string{"ctx-size": "8192"}, ErrUnsupported},
		"value on next line": {[]string{"cmd: |", "  srv --ctx-size", "  4096"}, yaml.LiteralStyle, map[string]string{"ctx-size": "8192"}, ErrUnsupported},
		"not in the catalog": {[]string{"cmd: |", "  srv"}, yaml.LiteralStyle, map[string]string{"log-file": "/etc/passwd"}, ErrInvalidModel},
		"only comment lines": {[]string{"cmd: |", "  # nothing"}, yaml.LiteralStyle, map[string]string{"ctx-size": "8192"}, ErrUnsupported},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := setCmdOptions(tc.lines, tc.style, tc.values)
			assert.ErrorIs(t, err, tc.want)
		})
	}
}

func TestConfigEdit_AddModelWithOptions(t *testing.T) {
	e, path := writeConfig(t, capacityConfig)
	added, err := e.AddModel(Addition{
		ID: "big-q6-ssd", From: "big-q6", Name: "Big, table on disk", ModelArg: "${models}/big-q6-00001-of-00002.gguf",
		TTL: intp(600), Options: map[string]string{"lazy-mode": "on", "ctx-size": " 32768 ", "jinja": "off"},
	}, true)
	require.NoError(t, err)
	assert.Equal(t, `  "big-q6-ssd":
    name: "Big, table on disk"
    cmd: |
      ${server}
      -m ${models}/big-q6-00001-of-00002.gguf
      --ctx-size 32768
      --no-jinja
      --lazy-mode on
    ttl: 600
    capacities:
      a: 52500
    # keep it loaded if possible
    evict_cost: 10`, added.Block)

	models := loadModels(t, path)
	assert.Contains(t, models["big-q6-ssd"].Cmd, "--lazy-mode on")
	assert.Equal(t, 600, models["big-q6-ssd"].UnloadAfter)
	assert.Equal(t, 3600, models["big-q6"].UnloadAfter, "the copied model keeps its own")

	for name, tc := range map[string]struct {
		options map[string]string
		ttl     *int
		want    error
	}{
		"unknown option": {map[string]string{"log-file": "/tmp/x"}, nil, ErrInvalidModel},
		"bad value":      {map[string]string{"lazy-mode": "sometimes"}, nil, ErrInvalidModel},
		"injection":      {map[string]string{"temp": "0.7 --rpc evil:1"}, nil, ErrInvalidModel},
		"negative ttl":   {nil, intp(-1), ErrInvalidModel},
	} {
		t.Run(name, func(t *testing.T) {
			before := readFile(t, path)
			_, err := e.AddModel(Addition{ID: "other", From: "big-q6", ModelArg: "/x.gguf", Options: tc.options, TTL: tc.ttl}, true)
			assert.ErrorIs(t, err, tc.want)
			assert.Equal(t, before, readFile(t, path))
		})
	}
}

func TestConfigEdit_UpdateModel(t *testing.T) {
	e, path := writeConfig(t, capacityConfig)

	changed, err := e.UpdateModel(Update{
		ID: "big-q6", Name: strp("Big"), Description: strp(""), TTL: intp(0),
		Capacities: map[string]int{"a": 33000}, CapacityNote: "set by hand",
		Options: map[string]string{"ctx-size": "131072", "spec-type": "ngram-mod"},
	}, false)
	require.NoError(t, err)
	assert.True(t, changed.Changed)
	assert.Equal(t, capacityConfig, readFile(t, path), "a dry run writes nothing")

	changed, err = e.UpdateModel(Update{
		ID: "big-q6", Name: strp("Big"), Description: strp(""), TTL: intp(0),
		Capacities: map[string]int{"a": 33000}, CapacityNote: "set by hand",
		Options: map[string]string{"ctx-size": "131072", "spec-type": "ngram-mod"},
	}, true)
	require.NoError(t, err)
	want := `  "big-q6":
    name: "Big"
    # a client asks for it by this name
    aliases:
      - "big"
    cmd: |
      ${server}
      -m ${models}/big-q6-00001-of-00002.gguf
      --ctx-size 131072
      --spec-type ngram-mod
    ttl: 0
    capacities:
      a: 33000   # set by hand
    # keep it loaded if possible
    evict_cost: 10`
	assert.Equal(t, want, changed.After)
	assert.Contains(t, changed.Before, `a: 52500   # 51.3 GiB measured`)

	before, after, _ := strings.Cut(capacityConfig, changed.Before)
	assert.Equal(t, before+want+after, readFile(t, path), "nothing outside the block moves")

	models := loadModels(t, path)
	assert.Equal(t, "Big", models["big-q6"].Name)
	assert.Empty(t, models["big-q6"].Description)
	assert.Equal(t, []string{"big"}, models["big-q6"].Aliases)
	assert.Equal(t, int64(33000), models["big-q6"].Capacities["a"])

	t.Run("asking for what is there changes nothing", func(t *testing.T) {
		text := readFile(t, path)
		changed, err := e.UpdateModel(Update{ID: "big-q6", Name: strp("Big"), Capacities: map[string]int{"a": 33000}, CapacityNote: "another note", Options: map[string]string{"ctx-size": "131072"}}, true)
		require.NoError(t, err)
		assert.False(t, changed.Changed)
		assert.Equal(t, text, readFile(t, path))
	})

	t.Run("a comment stays on a capacity that does not change", func(t *testing.T) {
		changed, err := e.UpdateModel(Update{ID: "big-q6", TTL: intp(60), Capacities: map[string]int{"a": 33000}, CapacityNote: "new"}, true)
		require.NoError(t, err)
		assert.Contains(t, changed.After, "a: 33000   # set by hand")
		assert.Contains(t, changed.After, "ttl: 60")
	})

	t.Run("keys the model does not have are added", func(t *testing.T) {
		changed, err := e.UpdateModel(Update{ID: "small", Name: strp("Small"), Description: strp("The small one."), TTL: intp(120)}, true)
		require.NoError(t, err)
		assert.Equal(t, `  "small":
    name: "Small"
    description: "The small one."
    cmd: ${server} --model=/srv/models/small.gguf
    capacities:
      b: 350
    ttl: 120`, changed.After)
		assert.Equal(t, 120, loadModels(t, path)["small"].UnloadAfter)
		assert.Contains(t, readFile(t, path), "    ttl: 120\n\n\nrouting:", "the gap after the last model stays")
	})

	for name, tc := range map[string]struct {
		u    Update
		want error
	}{
		"unknown model":         {Update{ID: "nope", Name: strp("x")}, ErrModelNotFound},
		"cmd on one line":       {Update{ID: "small", Options: map[string]string{"ctx-size": "4096"}}, ErrUnsupported},
		"pool it does not have": {Update{ID: "big-q6", Capacities: map[string]int{"b": 1}}, ErrInvalidModel},
		"bad option":            {Update{ID: "big-q6", Options: map[string]string{"ctx-size": "lots"}}, ErrInvalidModel},
		"name on two lines":     {Update{ID: "big-q6", Name: strp("a\nb")}, ErrInvalidModel},
		"negative capacity":     {Update{ID: "big-q6", Capacities: map[string]int{"a": -1}}, ErrInvalidModel},
	} {
		t.Run(name, func(t *testing.T) {
			text := readFile(t, path)
			_, err := e.UpdateModel(tc.u, true)
			assert.ErrorIs(t, err, tc.want)
			assert.Equal(t, text, readFile(t, path))
		})
	}
}

func TestConfigEdit_UpdateModelAgainstMacros(t *testing.T) {
	e, path := writeConfig(t, `macros:
  server: /bin/true --port ${PORT} --jinja --spec-type draft-mtp
models:
  m:
    cmd: |
      ${server}
      -m /a.gguf
`)
	changed, err := e.UpdateModel(Update{ID: "m", Options: map[string]string{"jinja": "off", "spec-type": "none"}}, true)
	require.NoError(t, err)
	assert.Equal(t, "  m:\n    cmd: |\n      ${server}\n      -m /a.gguf\n      --no-jinja\n      --spec-type none", changed.After)
	assert.Contains(t, loadModels(t, path)["m"].Cmd, "--spec-type draft-mtp")

	// The macro still supplies the argument, so it cannot go back to the
	// default by taking the model's own line out.
	text := readFile(t, path)
	_, err = e.UpdateModel(Update{ID: "m", Options: map[string]string{"spec-type": ""}}, true)
	assert.ErrorIs(t, err, ErrUnsupported)
	assert.ErrorContains(t, err, "a macro in the cmd sets it")
	assert.Equal(t, text, readFile(t, path))

	// A model with no capacities gets the key.
	changed, err = e.UpdateModel(Update{ID: "m", Capacities: map[string]int{"gpu 0": 100}, CapacityNote: "a guess"}, false)
	require.NoError(t, err)
	assert.Contains(t, changed.After, "    capacities:\n      \"gpu 0\": 100   # a guess")
}

func TestConfigEdit_RemoveModel(t *testing.T) {
	e, path := writeConfig(t, capacityConfig)

	changed, err := e.RemoveModel("big-q6", false)
	require.NoError(t, err)
	assert.Contains(t, changed.Before, `"big-q6":`)
	assert.Equal(t, capacityConfig, readFile(t, path), "a dry run writes nothing")

	_, err = e.RemoveModel("big-q6", true)
	require.NoError(t, err)
	assert.Equal(t, `macros:
  models: /srv/models
  server: /bin/true --port ${PORT}

models:

  # ------------------------------------------------------------ pool a ----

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
`, readFile(t, path))
	models := loadModels(t, path)
	assert.NotContains(t, models, "big-q6")
	assert.Contains(t, models["small"].Cmd, "--port", "the model that is left was renumbered, which is not a change")

	_, err = e.RemoveModel("big-q6", true)
	assert.ErrorIs(t, err, ErrModelNotFound)

	t.Run("a model something else refers to stays", func(t *testing.T) {
		e, path := writeConfig(t, `models:
  a:
    cmd: /bin/true -m /a.gguf --port ${PORT}
  b:
    cmd: /bin/true -m /b.gguf --port ${PORT}
groups:
  pair:
    members: [a, b]
`)
		text := readFile(t, path)
		_, err := e.RemoveModel("a", true)
		assert.ErrorIs(t, err, ErrInvalidModel)
		assert.ErrorContains(t, err, "something else in it refers to the model")
		assert.Equal(t, text, readFile(t, path))
	})

	t.Run("the last model in the file", func(t *testing.T) {
		e, path := writeConfig(t, "models:\n  a:\n    cmd: /bin/true -m /a.gguf --port ${PORT}\n\n  b:\n    cmd: /bin/true -m /b.gguf --port ${PORT}\n")
		_, err := e.RemoveModel("b", true)
		require.NoError(t, err)
		assert.Equal(t, "models:\n  a:\n    cmd: /bin/true -m /a.gguf --port ${PORT}\n", readFile(t, path))
	})
}

func TestConfigEdit_ModelSettings(t *testing.T) {
	e, path := writeConfig(t, capacityConfig)
	s, err := e.ModelSettings("big-q6")
	require.NoError(t, err)
	assert.True(t, s.Editable)
	assert.Equal(t, path, s.Source)
	assert.Equal(t, "Big (Q6)", s.Name)
	assert.Equal(t, "The big one.", s.Description)
	assert.Equal(t, 3600, s.TTL)
	assert.Equal(t, []Capacity{{Pool: "a", Value: 52500}}, s.Capacities)
	assert.Equal(t, map[string]string{"ctx-size": "65536"}, s.Options)
	assert.True(t, strings.HasPrefix(s.Block, `  "big-q6":`))
	assert.True(t, strings.HasSuffix(s.Block, "evict_cost: 10"))

	_, err = e.ModelSettings("nope")
	assert.ErrorIs(t, err, ErrModelNotFound)

	e, _ = writeConfig(t, "models:\n  flow: {cmd: \"/bin/true -m /a.gguf --port ${PORT}\", name: Flow}\n")
	s, err = e.ModelSettings("flow")
	require.NoError(t, err)
	assert.False(t, s.Editable)
	assert.Equal(t, "Flow", s.Name)
	assert.Contains(t, s.Reason, "not written as a block of keys")
}

func TestConfigEdit_Projector(t *testing.T) {
	e, path := writeConfig(t, capacityConfig)

	changed, err := e.UpdateModel(Update{ID: "big-q6", Projector: strp("${models}/vision/mmproj-F16.gguf")}, true)
	require.NoError(t, err)
	original := changed.Before
	assert.Contains(t, changed.After, "      --ctx-size 65536\n      --mmproj ${models}/vision/mmproj-F16.gguf\n    ttl: 3600")
	assert.Contains(t, loadModels(t, path)["big-q6"].Cmd, "--mmproj /srv/models/vision/mmproj-F16.gguf")
	settings, err := e.ModelSettings("big-q6")
	require.NoError(t, err)
	assert.Equal(t, "/srv/models/vision/mmproj-F16.gguf", settings.Projector)

	t.Run("another projector takes its place", func(t *testing.T) {
		changed, err := e.UpdateModel(Update{ID: "big-q6", Projector: strp("${models}/other.gguf"), Options: map[string]string{"ctx-size": "32768"}}, true)
		require.NoError(t, err)
		assert.Contains(t, changed.After, "      --ctx-size 32768\n      --mmproj ${models}/other.gguf\n    ttl: 3600")
		assert.Equal(t, 1, strings.Count(changed.After, "--mmproj"))
	})

	t.Run("the check sees the loaded model and can refuse", func(t *testing.T) {
		text := readFile(t, path)
		var seen string
		_, err := e.UpdateModel(Update{ID: "big-q6", Projector: strp("${models}/third.gguf"), Check: func(m config.ModelConfig) error {
			seen, _ = ProjectorArg(m.Cmd)
			return assert.AnError
		}}, true)
		assert.ErrorIs(t, err, ErrUnsupported)
		assert.Equal(t, "/srv/models/third.gguf", seen)
		assert.Equal(t, text, readFile(t, path))
	})

	t.Run("taken out", func(t *testing.T) {
		changed, err := e.UpdateModel(Update{ID: "big-q6", Projector: strp(""), Options: map[string]string{"ctx-size": "65536"}}, true)
		require.NoError(t, err)
		assert.Equal(t, original, changed.After)
		assert.Equal(t, capacityConfig, readFile(t, path))
		settings, err := e.ModelSettings("big-q6")
		require.NoError(t, err)
		assert.Empty(t, settings.Projector)
	})

	t.Run("a new model with one, and a copy without it", func(t *testing.T) {
		added, err := e.AddModel(Addition{
			ID: "big-vision", From: "big-q6", ModelArg: "${models}/big-q6-00001-of-00002.gguf", Projector: strp("${models}/mmproj.gguf"),
		}, true)
		require.NoError(t, err)
		assert.Contains(t, added.Block, "      --ctx-size 65536\n      --mmproj ${models}/mmproj.gguf\n")

		added, err = e.AddModel(Addition{ID: "big-kept", From: "big-vision", ModelArg: "${models}/big-q6-00001-of-00002.gguf"}, false)
		require.NoError(t, err)
		assert.Contains(t, added.Block, "--mmproj ${models}/mmproj.gguf", "a copy keeps the copied model's projector")

		added, err = e.AddModel(Addition{ID: "big-text", From: "big-vision", ModelArg: "${models}/big-q6-00001-of-00002.gguf", Projector: strp("")}, false)
		require.NoError(t, err)
		assert.NotContains(t, added.Block, "--mmproj")
	})

	for name, tc := range map[string]struct {
		id, projector string
		want          error
	}{
		"a path with a space":                  {"big-q6", "/srv/my models/p.gguf", ErrInvalidModel},
		"a path that carries an argument":      {"big-q6", "/p.gguf --rpc evil:1", ErrInvalidModel},
		"a path that starts a comment":         {"big-q6", "/p.gguf#x", ErrInvalidModel},
		"a cmd on one line cannot be added to": {"small", "/srv/models/p.gguf", ErrUnsupported},
	} {
		t.Run(name, func(t *testing.T) {
			text := readFile(t, path)
			_, err := e.UpdateModel(Update{ID: tc.id, Projector: strp(tc.projector)}, true)
			assert.ErrorIs(t, err, tc.want)
			assert.Equal(t, text, readFile(t, path))
		})
	}

	t.Run("a projector a macro names cannot be taken out", func(t *testing.T) {
		e, path := writeConfig(t, "macros:\n  server: /bin/true --port ${PORT} --mmproj /p.gguf\nmodels:\n  m:\n    cmd: |\n      ${server}\n      -m /a.gguf\n")
		text := readFile(t, path)
		_, err := e.UpdateModel(Update{ID: "m", Projector: strp("")}, true)
		assert.ErrorIs(t, err, ErrUnsupported)
		assert.ErrorContains(t, err, "a macro in the cmd names it")
		assert.Equal(t, text, readFile(t, path))

		changed, err := e.UpdateModel(Update{ID: "m", Projector: strp("/q.gguf")}, true)
		require.NoError(t, err)
		assert.Contains(t, changed.After, "      -m /a.gguf\n      --mmproj /q.gguf")
		got, _ := ProjectorArg(loadModels(t, path)["m"].Cmd)
		assert.Equal(t, "/q.gguf", got, "the model's own line comes after the macro's")
	})
}

const imageConfig = `macros:
  models: /srv/models
  sd: /bin/sd-server-vulkan --listen-port ${PORT}

models:
  "image-q4":
    cmd: |
      ${sd}
      --diffusion-model ${models}/image-Q4.gguf
      --vae ${models}/img/vae.safetensors
      --llm ${models}/encoder.gguf
      --cfg-scale 1.0 --steps 6
    checkEndpoint: /v1/models
    capacities:
      a: 36000   # measured

  "chat":
    cmd: |
      /bin/llama-server --port ${PORT}
      -m ${models}/chat.gguf

routing:
  router:
    use: capacity
    settings:
      capacity:
        pools:
          a: 90000
`

func TestConfigEdit_ImageModel(t *testing.T) {
	e, path := writeConfig(t, imageConfig)

	settings, err := e.ModelSettings("image-q4")
	require.NoError(t, err)
	assert.Equal(t, "sd-server", settings.Engine)
	assert.Equal(t, map[string]string{"sd-cfg-scale": "1.0", "sd-steps": "6"}, settings.Options)
	require.Len(t, settings.Components, 2)
	assert.Equal(t, "vae", settings.Components[0].Role)
	assert.Equal(t, "/srv/models/img/vae.safetensors", settings.Components[0].Path)
	assert.Equal(t, "/srv/models/encoder.gguf", settings.Components[1].Path)
	chat, err := e.ModelSettings("chat")
	require.NoError(t, err)
	assert.Equal(t, "llama-server", chat.Engine)
	assert.Empty(t, chat.Components)

	templates, err := e.Templates()
	require.NoError(t, err)
	require.Len(t, templates, 2)
	assert.Equal(t, "${models}/image-Q4.gguf", templates[0].ModelArg, "the diffusion model is the file a copy swaps")

	t.Run("its own options are set, the other server's are refused", func(t *testing.T) {
		changed, err := e.UpdateModel(Update{ID: "image-q4", Options: map[string]string{"sd-steps": "8", "sd-weight-residency-ttl": "0"}}, false)
		require.NoError(t, err)
		assert.Contains(t, changed.After, "      --cfg-scale 1.0 --steps 8\n      --weight-residency-ttl 0\n    checkEndpoint: /v1/models")

		_, err = e.UpdateModel(Update{ID: "image-q4", Options: map[string]string{"ctx-size": "4096"}}, false)
		assert.ErrorIs(t, err, ErrInvalidModel)
		assert.ErrorContains(t, err, "is an option of llama-server, and this model runs sd-server")
		_, err = e.UpdateModel(Update{ID: "chat", Options: map[string]string{"sd-steps": "8"}}, false)
		assert.ErrorIs(t, err, ErrInvalidModel)
		assert.ErrorContains(t, err, "is an option of sd-server, and this model runs llama-server")
	})

	t.Run("component files", func(t *testing.T) {
		changed, err := e.UpdateModel(Update{ID: "image-q4", Components: map[string]string{
			"llm": "${models}/small.gguf", "connectors": "${models}/connector.safetensors", "vae": "",
		}}, false)
		require.NoError(t, err)
		assert.Equal(t, `  "image-q4":
    cmd: |
      ${sd}
      --diffusion-model ${models}/image-Q4.gguf
      --llm ${models}/small.gguf
      --cfg-scale 1.0 --steps 6
      --embeddings-connectors ${models}/connector.safetensors
    checkEndpoint: /v1/models
    capacities:
      a: 36000   # measured`, changed.After)

		for name, u := range map[string]Update{
			"a role that does not exist":        {ID: "image-q4", Components: map[string]string{"lora": "/x.gguf"}},
			"a path that carries an argument":   {ID: "image-q4", Components: map[string]string{"vae": "/x.gguf --rpc h:1"}},
			"a projector on an image model":     {ID: "image-q4", Projector: strp("/srv/models/mmproj.gguf")},
			"a component on a llama-server one": {ID: "chat", Components: map[string]string{"vae": "/srv/models/vae.safetensors"}},
		} {
			_, err := e.UpdateModel(u, true)
			assert.ErrorIs(t, err, ErrInvalidModel, name)
		}
		assert.Equal(t, imageConfig, readFile(t, path))
	})

	t.Run("another quant is added as a copy", func(t *testing.T) {
		added, err := e.AddModel(Addition{
			ID: "image-q8", From: "image-q4", Name: "Image (Q8)", ModelArg: "${models}/image-Q8.gguf",
			Capacities: map[string]int{"a": 44000}, CapacityNote: "estimated",
			Options: map[string]string{"sd-steps": "8"}, Components: map[string]string{"llm": "${models}/other.gguf"},
		}, true)
		require.NoError(t, err)
		assert.Equal(t, `  "image-q8":
    name: "Image (Q8)"
    cmd: |
      ${sd}
      --diffusion-model ${models}/image-Q8.gguf
      --vae ${models}/img/vae.safetensors
      --llm ${models}/other.gguf
      --cfg-scale 1.0 --steps 8
    checkEndpoint: /v1/models
    capacities:
      a: 44000   # estimated`, added.Block)
		models := loadModels(t, path)
		assert.Contains(t, models["image-q8"].Cmd, "--diffusion-model /srv/models/image-Q8.gguf")
		assert.Contains(t, models["image-q4"].Cmd, "--llm /srv/models/encoder.gguf", "the copied model keeps its own")

		_, err = e.AddModel(Addition{ID: "image-x", From: "image-q4", ModelArg: "/x.gguf", Options: map[string]string{"ctx-size": "1"}}, false)
		assert.ErrorIs(t, err, ErrInvalidModel)
	})
}

const audioConfig = `macros:
  models: /srv/models
  audio: /bin/audiocpp_server-vulkan --host 127.0.0.1 --port ${PORT} --no-ui --backend vulkan
  named: /bin/audiocpp_server-vulkan --port ${PORT} --model-id fixed

models:
  "kokoro":
    cmd: |
      ${audio}
      --task tts --family kokoro_tts --model-id kokoro
      --model ${models}/kokoro-q8_0.gguf
      --voice-id af_heart
    capabilities:
      in: [text]
      out: [audio]
    capacities:
      a: 500   # measured

  "parakeet":
    cmd: |
      ${audio}
      --task asr --family parakeet_tdt --model-id parakeet-tdt
      --model ${models}/parakeet-q8_0.gguf
    useModelName: parakeet-tdt
    capacities:
      a: 1500

  "fixed":
    cmd: |
      ${named}
      --task tts --family kokoro_tts
      --model ${models}/kokoro-q8_0.gguf
    capacities:
      a: 500

  "chat":
    cmd: |
      /bin/llama-server --port ${PORT}
      -m ${models}/chat.gguf

routing:
  router:
    use: capacity
    settings:
      capacity:
        pools:
          a: 90000
`

func TestConfigEdit_AudioModel(t *testing.T) {
	e, path := writeConfig(t, audioConfig)

	settings, err := e.ModelSettings("kokoro")
	require.NoError(t, err)
	assert.Equal(t, "audiocpp_server", settings.Engine)
	assert.Equal(t, map[string]string{"audio-backend": "vulkan", "audio-voice-id": "af_heart"}, settings.Options)
	assert.Empty(t, settings.Projector)
	assert.Empty(t, settings.Components)

	t.Run("its own options are set, the other servers' are refused", func(t *testing.T) {
		changed, err := e.UpdateModel(Update{ID: "kokoro", Options: map[string]string{
			"audio-voice-id": "af_heart(1)+af_bella(0.5)", "audio-output-gain-db": "3", "audio-backend": "cpu",
		}}, false)
		require.NoError(t, err)
		assert.Equal(t, `  "kokoro":
    cmd: |
      ${audio}
      --task tts --family kokoro_tts --model-id kokoro
      --model ${models}/kokoro-q8_0.gguf
      --voice-id af_heart(1)+af_bella(0.5)
      --backend cpu
      --output-gain-db 3
    capabilities:
      in: [text]
      out: [audio]
    capacities:
      a: 500   # measured`, changed.After, "the macro's backend stays, and the one after it wins")

		_, err = e.UpdateModel(Update{ID: "kokoro", Options: map[string]string{"audio-backend": ""}}, false)
		assert.ErrorIs(t, err, ErrUnsupported)
		assert.ErrorContains(t, err, "a macro in the cmd sets it")

		for name, tc := range map[string]struct {
			update Update
			says   string
		}{
			"a llama-server option":            {Update{ID: "kokoro", Options: map[string]string{"ctx-size": "4096"}}, "is an option of llama-server, and this model runs audiocpp_server"},
			"an sd-server option":              {Update{ID: "kokoro", Options: map[string]string{"sd-steps": "8"}}, "is an option of sd-server, and this model runs audiocpp_server"},
			"its option on another server":     {Update{ID: "chat", Options: map[string]string{"audio-voice-id": "af_heart"}}, "is an option of audiocpp_server, and this model runs llama-server"},
			"a voice that carries an argument": {Update{ID: "kokoro", Options: map[string]string{"audio-voice-id": "af_heart --voice-ref /etc/passwd"}}, "is not a name that can be written into the cmd"},
			"a projector":                      {Update{ID: "kokoro", Projector: strp("/srv/models/mmproj.gguf")}, "a vision projector is a llama-server argument, and this model runs audiocpp_server"},
			"an image model's file":            {Update{ID: "kokoro", Components: map[string]string{"vae": "/srv/models/vae.safetensors"}}, "belongs to an image model"},
		} {
			_, err := e.UpdateModel(tc.update, true)
			assert.ErrorIs(t, err, ErrInvalidModel, name)
			assert.ErrorContains(t, err, tc.says, name)
		}
		assert.Equal(t, audioConfig, readFile(t, path))
	})

	t.Run("a copy answers to its own ID", func(t *testing.T) {
		added, err := e.AddModel(Addition{
			ID: "kokoro-f16", From: "kokoro", Name: "Kokoro (F16)", ModelArg: "${models}/kokoro-f16.gguf",
			Capacities: map[string]int{"a": 700}, CapacityNote: "estimated", Options: map[string]string{"audio-voice-id": "bf_emma"},
		}, false)
		require.NoError(t, err)
		assert.Equal(t, `  "kokoro-f16":
    name: "Kokoro (F16)"
    cmd: |
      ${audio}
      --task tts --family kokoro_tts --model-id kokoro-f16
      --model ${models}/kokoro-f16.gguf
      --voice-id bf_emma
    capabilities:
      in: [text]
      out: [audio]
    capacities:
      a: 700   # estimated`, added.Block)
	})

	t.Run("a copy keeps the ID that useModelName sends", func(t *testing.T) {
		added, err := e.AddModel(Addition{ID: "parakeet-f16", From: "parakeet", ModelArg: "${models}/parakeet-f16.gguf"}, false)
		require.NoError(t, err)
		assert.Contains(t, added.Block, "--model-id parakeet-tdt\n")
		assert.Contains(t, added.Block, "useModelName: parakeet-tdt")
	})

	t.Run("an ID that a macro sets cannot be changed", func(t *testing.T) {
		_, err := e.AddModel(Addition{ID: "fixed-2", From: "fixed", ModelArg: "${models}/kokoro-f16.gguf"}, true)
		assert.ErrorIs(t, err, ErrUnsupported)
		assert.ErrorContains(t, err, `would still name the model "fixed" for audiocpp_server`)
		assert.Equal(t, audioConfig, readFile(t, path))
	})

	t.Run("a llama-server copy is left alone", func(t *testing.T) {
		added, err := e.AddModel(Addition{ID: "chat-2", From: "chat", ModelArg: "${models}/chat-2.gguf"}, false)
		require.NoError(t, err)
		assert.NotContains(t, added.Block, "--model-id")
	})
}
