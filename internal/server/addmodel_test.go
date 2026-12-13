package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mostlygeek/llama-swap/internal/config"
	"github.com/mostlygeek/llama-swap/internal/configedit"
	"github.com/mostlygeek/llama-swap/internal/modeldl"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const addModelConfig = `macros:
  models: MODELS

models:
  "big-q6":
    name: "Big (Q6)"
    aliases:
      - "big"
    cmd: |
      /bin/true --port ${PORT}
      -m ${models}/big-q6-00001-of-00002.gguf
    capacities:
      a: 5000   # measured

  embed:
    cmd: /bin/true --port ${PORT} -m /elsewhere/embed.gguf

routing:
  router:
    use: capacity
    settings:
      capacity:
        pools:
          a: 90000
`

func TestServer_AddModelAPI(t *testing.T) {
	dir := t.TempDir()
	sizes := map[string]int64{
		"big-q6-00001-of-00002.gguf": 2 << 20,
		"big-q6-00002-of-00002.gguf": 1 << 20,
		"Big-Q8-00001-of-00002.gguf": 3 << 20,
		"Big-Q8-00002-of-00002.gguf": 2 << 20,
		"other.gguf":                 10,
		"my model.gguf":              10,
		"lone-00001-of-00002.gguf":   10,
		"unfinished.gguf.part":       10,
		"notes.txt":                  10,
	}
	for name, size := range sizes {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), nil, 0o644))
		require.NoError(t, os.Truncate(filepath.Join(dir, name), size))
	}
	path := filepath.Join(t.TempDir(), "config.yaml")
	text := strings.Replace(addModelConfig, "MODELS", dir, 1)
	require.NoError(t, os.WriteFile(path, []byte(text), 0o644))
	cfg, err := config.LoadConfigSources(path, "")
	require.NoError(t, err)

	s := newTestServerWithConfig(cfg, newStubRouter([]string{"big-q6", "embed"}, "ok"), newStubRouter(nil, ""))
	t.Cleanup(func() { s.store.Close() })
	m, err := modeldl.New(dir, &modeldl.Hub{})
	require.NoError(t, err)
	t.Cleanup(m.Close)

	post := func(target, body string) (*httptest.ResponseRecorder, apiModelDraft) {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodPost, target, strings.NewReader(body)))
		var got apiModelDraft
		json.Unmarshal(w.Body.Bytes(), &got)
		return w, got
	}
	canAdd := func() bool {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/downloads", nil))
		var got apiDownloads
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		return got.CanAdd
	}
	const draftPath, addPath = "/api/config/models/draft", "/api/config/models"
	q8 := `{"file":"Big-Q8-00001-of-00002.gguf"}`

	t.Run("off without both flags", func(t *testing.T) {
		w, _ := post(draftPath, q8)
		assert.Equal(t, http.StatusForbidden, w.Code)
		assert.Contains(t, w.Body.String(), "-models-dir")

		s.SetDownloads(m)
		assert.False(t, canAdd())
		for _, target := range []string{draftPath, addPath} {
			w, _ = post(target, q8)
			assert.Equal(t, http.StatusForbidden, w.Code)
			assert.Contains(t, w.Body.String(), "-edit-config")
		}
	})

	s.SetDownloads(m)
	s.SetConfigEditor(&configedit.Editor{ConfigPath: path, Watching: true})
	require.True(t, canAdd())

	t.Run("drafts from the file alone", func(t *testing.T) {
		w, got := post(draftPath, q8)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		assert.Equal(t, "big-q6", got.From, "the other quant of the same model")
		assert.Equal(t, "big-q8", got.ID)
		assert.Equal(t, "Big-Q8", got.Name)
		assert.EqualValues(t, 5<<20, got.Size)
		assert.Contains(t, got.Description, "with the settings of big-q6")
		assert.Equal(t, []apiDraftCapacity{{Pool: "a", Value: 5100, Copied: 5000, Estimate: 5100}}, got.Capacities)
		assert.Equal(t, []apiTemplate{{ID: "big-q6", Name: "Big (Q6)"}, {ID: "embed"}}, got.Templates)
		assert.Equal(t, path, got.Source)
		assert.Empty(t, got.Problem)
		assert.Contains(t, got.Block, "      -m ${models}/Big-Q8-00001-of-00002.gguf\n")
		assert.Contains(t, got.Block, "      a: 5100   # estimated from big-q6 by file size, not measured")
		assert.NotContains(t, got.Block, "aliases")

		data, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, text, string(data), "a draft writes nothing")
	})

	t.Run("says where a capacity came from", func(t *testing.T) {
		_, got := post(draftPath, `{"file":"Big-Q8-00001-of-00002.gguf","capacities":{"a":7000}}`)
		assert.Contains(t, got.Block, "      a: 7000   # set when the model was added, not measured")
		assert.Equal(t, 5100, got.Capacities[0].Estimate)

		_, got = post(draftPath, `{"file":"Big-Q8-00001-of-00002.gguf","capacities":{"a":5000}}`)
		assert.Contains(t, got.Block, "      a: 5000   # copied from big-q6, not measured")
	})

	t.Run("a draft that cannot be saved says why", func(t *testing.T) {
		tests := []struct {
			name, body, problem string
		}{
			{"ID in use", `{"file":"Big-Q8-00001-of-00002.gguf","id":"big"}`, "alias of model"},
			{"nothing similar to copy", `{"file":"other.gguf"}`, "choose the model"},
			{"unsafe file name", `{"file":"my model.gguf","from":"embed"}`, "rename the file"},
			{"unknown pool", `{"file":"other.gguf","from":"big-q6","capacities":{"b":1}}`, `pool "b"`},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				w, got := post(draftPath, tt.body)
				require.Equal(t, http.StatusOK, w.Code, w.Body.String())
				assert.Contains(t, got.Problem, tt.problem)
				assert.Empty(t, got.Block)
				assert.Len(t, got.Templates, 2)

				w, _ = post(addPath, tt.body)
				assert.GreaterOrEqual(t, w.Code, 400)
				assert.Less(t, w.Code, 500)
			})
		}
	})

	t.Run("refuses what is not a model file", func(t *testing.T) {
		tests := []struct {
			name, body string
			status     int
		}{
			{"missing file", `{"file":"missing.gguf"}`, http.StatusNotFound},
			{"outside the directory", `{"file":"../config.yaml"}`, http.StatusNotFound},
			{"not a GGUF", `{"file":"notes.txt"}`, http.StatusBadRequest},
			{"unfinished download", `{"file":"unfinished.gguf.part"}`, http.StatusBadRequest},
			{"second part", `{"file":"Big-Q8-00002-of-00002.gguf"}`, http.StatusBadRequest},
			{"split with a part missing", `{"file":"lone-00001-of-00002.gguf"}`, http.StatusConflict},
			{"unknown model to copy", `{"file":"other.gguf","from":"missing"}`, http.StatusNotFound},
			{"no file", `{"from":"embed"}`, http.StatusBadRequest},
			{"a cmd of its own", `{"file":"other.gguf","from":"embed","cmd":"rm -rf /"}`, http.StatusBadRequest},
			{"not JSON", `file`, http.StatusBadRequest},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				for _, target := range []string{draftPath, addPath} {
					w, _ := post(target, tt.body)
					assert.Equal(t, tt.status, w.Code, target+": "+w.Body.String())
				}
			})
		}
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, text, string(data))
	})

	t.Run("adds the model", func(t *testing.T) {
		w, got := post(addPath, `{"file":"Big-Q8-00001-of-00002.gguf","name":"","description":"Q8 of Big."}`)
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		assert.Equal(t, "big-q8", got.ID)

		data, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Contains(t, string(data), `      a: 5000   # measured

  "big-q8":
    description: "Q8 of Big."
    cmd: |
      /bin/true --port ${PORT}
      -m ${models}/Big-Q8-00001-of-00002.gguf
    capacities:
      a: 5100   # estimated from big-q6 by file size, not measured

  embed:
`)
		loaded, err := config.LoadConfigSources(path, "")
		require.NoError(t, err)
		assert.Contains(t, loaded.Models["big-q8"].Cmd, "-m "+filepath.Join(dir, "Big-Q8-00001-of-00002.gguf"))

		w, _ = post(addPath, `{"file":"Big-Q8-00001-of-00002.gguf","id":"big-q8"}`)
		assert.Equal(t, http.StatusConflict, w.Code)
	})

	t.Run("writes a full path when the copied model's file is elsewhere", func(t *testing.T) {
		w, got := post(addPath, `{"file":"other.gguf","from":"embed"}`)
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		assert.Empty(t, got.Capacities)
		assert.Contains(t, got.Block, "  other:\n")
		assert.Contains(t, got.Block, "-m "+filepath.Join(dir, "other.gguf"))
	})
}

func TestServer_EstimateCapacity(t *testing.T) {
	const gib = 1 << 30
	assert.Equal(t, 63400, estimateCapacity(52500, 58*gib+13<<20, 47*gib+400<<20))
	assert.Equal(t, 5000, estimateCapacity(5000, gib, gib))
	assert.Equal(t, 4000, estimateCapacity(5000, 2*gib, 3*gib), "a smaller file lowers it")
	assert.Equal(t, 0, estimateCapacity(500, gib, 3*gib), "no estimate below zero")
}

func TestServer_ClosestTemplate(t *testing.T) {
	templates := []modelTemplate{
		{Template: configedit.Template{ID: "qwen4-35b-a3b-ud-q6_k-ssd"}, file: "/m/qwen4-35b-a3b-ud-q6_k-ssd-00001-of-00002.gguf"},
		{Template: configedit.Template{ID: "qwen4-35b-a3b-ud-q6_k"}, file: "/m/qwen4-35b-a3b-ud-q6_k-00001-of-00002.gguf"},
		{Template: configedit.Template{ID: "gemma"}, file: "/m/Gemma-4-12B-Q8_0.gguf"},
	}
	assert.Equal(t, "qwen4-35b-a3b-ud-q6_k", closestTemplate(templates, "Qwen4-35B-A3B-UD-Q8_K_XL-00001-of-00002.gguf"), "the shorter ID of two equal matches")
	assert.Equal(t, "gemma", closestTemplate(templates, "sub/gemma-4-12b-Q4.gguf"), "matched on the file name")
	assert.Equal(t, "", closestTemplate(templates, "phi-4.gguf"))
}
