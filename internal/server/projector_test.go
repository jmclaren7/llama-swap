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
	"github.com/mostlygeek/llama-swap/internal/gguf/gguftest"
	"github.com/mostlygeek/llama-swap/internal/modeldl"
	"github.com/mostlygeek/llama-swap/internal/modelinfo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const projectorConfig = `macros:
  models: MODELS

models:
  "big-q6":
    cmd: |
      /bin/llama-server --port ${PORT}
      -m ${models}/Big-Q6_K.gguf
      --ctx-size 65536
    capacities:
      a: 5000

  wide:
    cmd: |
      /bin/llama-server --port ${PORT}
      -m ${models}/Wide-Q4_K.gguf
      --mmproj ${models}/wide-mmproj.gguf
    capacities:
      a: 3000

routing:
  router:
    use: capacity
    settings:
      capacity:
        pools:
          a: 90000
`

func TestServer_ProjectorAPI(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "vision"), 0o755))
	gguftest.Write(t, filepath.Join(dir, "Big-Q6_K.gguf"),
		gguftest.Pair{Key: "general.architecture", Value: "qwen4exp"},
		gguftest.Pair{Key: "general.name", Value: "Qwen4-35B-A3B"},
		gguftest.Pair{Key: "qwen4exp.embedding_length", Value: uint32(2048)},
	)
	gguftest.Write(t, filepath.Join(dir, "Wide-Q4_K.gguf"),
		gguftest.Pair{Key: "general.architecture", Value: "gemma4"},
		gguftest.Pair{Key: "general.name", Value: "Gemma-4-31B-It"},
		gguftest.Pair{Key: "gemma4.embedding_length", Value: uint32(5376)},
	)
	gguftest.Write(t, filepath.Join(dir, "vision", "mmproj-F16.gguf"),
		gguftest.Pair{Key: "general.architecture", Value: "clip"},
		gguftest.Pair{Key: "general.type", Value: "mmproj"},
		gguftest.Pair{Key: "general.name", Value: "Qwen4-35B-A3B"},
		gguftest.Pair{Key: "clip.vision.projection_dim", Value: uint32(2048)},
	)
	gguftest.Write(t, filepath.Join(dir, "wide-mmproj.gguf"),
		gguftest.Pair{Key: "general.architecture", Value: "clip"},
		gguftest.Pair{Key: "general.name", Value: "Gemma-4-31B-It"},
		gguftest.Pair{Key: "clip.vision.projection_dim", Value: uint32(5376)},
	)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "mmproj-broken.gguf"), []byte("nope"), 0o644))

	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(strings.Replace(projectorConfig, "MODELS", dir, 1)), 0o644))
	cfg, err := config.LoadConfigSources(path, "")
	require.NoError(t, err)

	s := newTestServerWithConfig(cfg, newStubRouter([]string{"big-q6", "wide"}, "ok"), newStubRouter(nil, ""))
	t.Cleanup(func() { s.store.Close() })
	m, err := modeldl.New(dir, &modeldl.Hub{})
	require.NoError(t, err)
	t.Cleanup(m.Close)
	s.SetDownloads(m)
	s.SetConfigEditor(&configedit.Editor{ConfigPath: path, Watching: true})

	do := func(method, target, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(method, target, strings.NewReader(body)))
		return w
	}
	settings := func(id string) apiModelSettings {
		t.Helper()
		w := do(http.MethodGet, "/api/config/models/"+id, "")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var got apiModelSettings
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		return got
	}
	const made = "vision/mmproj-F16.gguf"

	t.Run("settings list the projectors, the fitting one first", func(t *testing.T) {
		big := settings("big-q6")
		assert.Empty(t, big.Projector)
		require.NotNil(t, big.Projectors)
		assert.Empty(t, big.Projectors.Current)
		require.Len(t, big.Projectors.Choices, 2, "a file that is not a GGUF is not a choice")
		assert.Equal(t, made, big.Projectors.Choices[0].File)
		assert.Equal(t, modelinfo.FitYes, big.Projectors.Choices[0].Fit)
		assert.Equal(t, "wide-mmproj.gguf", big.Projectors.Choices[1].File)
		assert.Equal(t, modelinfo.FitNo, big.Projectors.Choices[1].Fit)
		assert.Contains(t, big.Projectors.Choices[1].Note, "5376 wide")

		wide := settings("wide")
		assert.Equal(t, filepath.Join(dir, "wide-mmproj.gguf"), wide.Projector)
		assert.Equal(t, "wide-mmproj.gguf", wide.Projectors.Current)
		assert.Equal(t, "wide-mmproj.gguf", wide.Projectors.Choices[0].File)

		for _, model := range s.modelStatus() {
			if model.Id == "wide" {
				assert.Equal(t, filepath.Join(dir, "wide-mmproj.gguf"), model.Info.Projector)
				assert.Equal(t, []string{"vision"}, model.Info.Capabilities)
			}
		}
	})

	t.Run("a projector is set by its name in the models directory", func(t *testing.T) {
		before, _ := os.ReadFile(path)
		w := do(http.MethodPut, "/api/config/models/big-q6?dry_run=true", `{"projector":"`+made+`"}`)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var got configedit.Changed
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		assert.Contains(t, got.After, "      --ctx-size 65536\n      --mmproj ${models}/"+made, "the path keeps the macro of the model's own")
		after, _ := os.ReadFile(path)
		assert.Equal(t, string(before), string(after), "a dry run writes nothing")

		require.Equal(t, http.StatusOK, do(http.MethodPut, "/api/config/models/big-q6", `{"projector":"`+made+`"}`).Code)
		reloaded, err := config.LoadConfigSources(path, "")
		require.NoError(t, err)
		assert.Contains(t, reloaded.Models["big-q6"].Cmd, "--mmproj "+filepath.Join(dir, "vision", "mmproj-F16.gguf"))
		assert.Equal(t, made, settings("big-q6").Projectors.Current)
	})

	t.Run("what is not a fitting projector in the directory is refused", func(t *testing.T) {
		text, _ := os.ReadFile(path)
		for projector, status := range map[string]int{
			"wide-mmproj.gguf":       http.StatusBadRequest,
			"Big-Q6_K.gguf":          http.StatusNotFound,
			"mmproj-broken.gguf":     http.StatusNotFound,
			"missing.gguf":           http.StatusNotFound,
			"../outside.gguf":        http.StatusNotFound,
			"/etc/passwd":            http.StatusNotFound,
			made + " --rpc evil:1":   http.StatusNotFound,
			filepath.Join(dir, made): http.StatusNotFound,
		} {
			body, _ := json.Marshal(map[string]string{"projector": projector})
			w := do(http.MethodPut, "/api/config/models/big-q6", string(body))
			assert.Equal(t, status, w.Code, "%s: %s", projector, w.Body.String())
		}
		assert.Contains(t, do(http.MethodPut, "/api/config/models/big-q6", `{"projector":"wide-mmproj.gguf"}`).Body.String(), "does not fit this model")
		after, _ := os.ReadFile(path)
		assert.Equal(t, string(text), string(after))
	})

	t.Run("taken out again", func(t *testing.T) {
		require.Equal(t, http.StatusOK, do(http.MethodPut, "/api/config/models/big-q6", `{"projector":""}`).Code)
		text, _ := os.ReadFile(path)
		assert.Equal(t, strings.Replace(projectorConfig, "MODELS", dir, 1), string(text))
	})

	t.Run("a new model", func(t *testing.T) {
		draft := func(body string) (int, apiModelDraft, string) {
			w := do(http.MethodPost, "/api/config/models/draft", body)
			var got apiModelDraft
			json.Unmarshal(w.Body.Bytes(), &got)
			return w.Code, got, w.Body.String()
		}

		code, got, raw := draft(`{"file":"Wide-Q4_K.gguf","from":"wide","id":"wide-2"}`)
		require.Equal(t, http.StatusOK, code, raw)
		assert.Equal(t, "wide-mmproj.gguf", got.Projector, "the copied model's projector comes along")
		assert.Empty(t, got.ProjectorNote)
		assert.Contains(t, got.Block, "--mmproj ${models}/wide-mmproj.gguf")
		require.Len(t, got.Projectors, 2)
		assert.Equal(t, "wide-mmproj.gguf", got.Projectors[0].File)

		code, got, raw = draft(`{"file":"Big-Q6_K.gguf","from":"wide","id":"big-2"}`)
		require.Equal(t, http.StatusOK, code, raw)
		assert.Empty(t, got.Projector)
		assert.Contains(t, got.ProjectorNote, "wide loads the projector wide-mmproj.gguf, which does not fit this file")
		assert.NotContains(t, got.Block, "--mmproj")
		assert.Empty(t, got.Problem)

		code, got, raw = draft(`{"file":"Big-Q6_K.gguf","from":"wide","id":"big-2","projector":"` + made + `"}`)
		require.Equal(t, http.StatusOK, code, raw)
		assert.Equal(t, made, got.Projector)
		assert.Contains(t, got.Block, "--mmproj ${models}/"+made)
		assert.Equal(t, 1, strings.Count(got.Block, "--mmproj"))

		code, got, raw = draft(`{"file":"Wide-Q4_K.gguf","from":"wide","id":"wide-text","projector":""}`)
		require.Equal(t, http.StatusOK, code, raw)
		assert.NotContains(t, got.Block, "--mmproj")

		code, _, raw = draft(`{"file":"Big-Q6_K.gguf","from":"big-q6","id":"big-3","projector":"wide-mmproj.gguf"}`)
		assert.Equal(t, http.StatusBadRequest, code, raw)

		w := do(http.MethodPost, "/api/config/models", `{"file":"Big-Q6_K.gguf","from":"big-q6","id":"big-vision","projector":"`+made+`"}`)
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		reloaded, err := config.LoadConfigSources(path, "")
		require.NoError(t, err)
		assert.Contains(t, reloaded.Models["big-vision"].Cmd, "--mmproj "+filepath.Join(dir, "vision", "mmproj-F16.gguf"))
		assert.NotContains(t, reloaded.Models["big-q6"].Cmd, "--mmproj")
	})

	t.Run("without the models directory", func(t *testing.T) {
		s.SetDownloads(nil)
		t.Cleanup(func() { s.SetDownloads(m) })
		assert.Nil(t, settings("wide").Projectors)
		assert.Equal(t, filepath.Join(dir, "wide-mmproj.gguf"), settings("wide").Projector)
		w := do(http.MethodPut, "/api/config/models/big-q6", `{"projector":"`+made+`"}`)
		assert.Equal(t, http.StatusForbidden, w.Code)
		assert.Contains(t, w.Body.String(), "-models-dir")
		assert.Equal(t, http.StatusOK, do(http.MethodPut, "/api/config/models/wide?dry_run=true", `{"projector":""}`).Code, "taking one out needs no directory")
	})
}
