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

const editModelConfig = `macros:
  models: MODELS

models:
  "big-q6":
    name: "Big (Q6)"
    cmd: |
      /bin/llama-server-rocm --port ${PORT} --spec-type draft-mtp
      -m ${models}/Big-Q6_K.gguf
      --ctx-size 65536
    ttl: 3600
    capacities:
      a: 5000   # measured

  embed:
    cmd: /bin/llama-server --port ${PORT} -m ${models}/embed.gguf --embedding

  other:
    cmd: /bin/vllm serve org/model --port ${PORT}

routing:
  router:
    use: capacity
    settings:
      capacity:
        pools:
          a: 90000
`

func TestServer_ModelInfoAndEditAPI(t *testing.T) {
	dir := t.TempDir()
	gguftest.Write(t, filepath.Join(dir, "Big-Q6_K.gguf"),
		gguftest.Pair{Key: "general.architecture", Value: "qwen4exp"},
		gguftest.Pair{Key: "general.size_label", Value: "35B-A3B"},
		gguftest.Pair{Key: "qwen4exp.context_length", Value: uint32(1048576)},
		gguftest.Pair{Key: "qwen4exp.expert_count", Value: uint32(256)},
		gguftest.Pair{Key: "qwen4exp.nextn_predict_layers", Value: uint32(1)},
		gguftest.Pair{Key: "qwen4exp.ple.ngram_size", Value: uint32(3)},
	)
	gguftest.Write(t, filepath.Join(dir, "embed.gguf"),
		gguftest.Pair{Key: "general.architecture", Value: "bert"},
		gguftest.Pair{Key: "bert.pooling_type", Value: uint32(1)},
	)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "broken.gguf"), []byte("nope"), 0o644))

	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(strings.Replace(editModelConfig, "MODELS", dir, 1)), 0o644))
	cfg, err := config.LoadConfigSources(path, "")
	require.NoError(t, err)

	s := newTestServerWithConfig(cfg, newStubRouter([]string{"big-q6", "embed", "other"}, "ok"), newStubRouter(nil, ""))
	t.Cleanup(func() { s.store.Close() })
	m, err := modeldl.New(dir, &modeldl.Hub{})
	require.NoError(t, err)
	t.Cleanup(m.Close)
	s.SetDownloads(m)

	do := func(method, target, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(method, target, strings.NewReader(body)))
		return w
	}

	t.Run("model status carries what the file and cmd say", func(t *testing.T) {
		byID := map[string]apiModel{}
		for _, model := range s.modelStatus() {
			byID[model.Id] = model
		}
		big := byID["big-q6"]
		require.NotNil(t, big.Info)
		assert.Equal(t, 65536, big.Info.Context)
		assert.Equal(t, 3600, big.TTL)
		assert.Equal(t, map[string]int64{"a": 5000}, big.Capacities)
		require.NotNil(t, big.Info.File)
		assert.Equal(t, "35B-A3B", big.Info.File.SizeLabel)
		assert.Equal(t, "Q6_K", big.Info.File.Quant)
		labels := []string{}
		for _, f := range big.Info.Features {
			labels = append(labels, f.Label)
		}
		assert.Equal(t, []string{"ROCm", "MoE", "MTP", "N-gram auto"}, labels)
		assert.Equal(t, "draft-mtp", big.Info.Options["spec-type"])

		assert.Equal(t, []string{"embeddings"}, byID["embed"].Info.Capabilities)
		assert.Equal(t, modelinfo.KindEmbedding, byID["embed"].Info.File.Kind)
		assert.Nil(t, byID["other"].Info, "another server's flags are not read as llama-server's")
	})

	t.Run("downloads list what each file is", func(t *testing.T) {
		var got apiDownloads
		require.NoError(t, json.Unmarshal(do(http.MethodGet, "/api/downloads", "").Body.Bytes(), &got))
		info := map[string]*modelinfo.File{}
		for _, f := range got.Files {
			info[f.Path] = f.Info
		}
		require.NotNil(t, info["Big-Q6_K.gguf"])
		assert.True(t, info["Big-Q6_K.gguf"].MTPHead)
		assert.Equal(t, 3, info["Big-Q6_K.gguf"].NgramSize)
		assert.Nil(t, info["broken.gguf"])
	})

	t.Run("options catalog", func(t *testing.T) {
		var got apiModelOptions
		require.NoError(t, json.Unmarshal(do(http.MethodGet, "/api/config/options", "").Body.Bytes(), &got))
		keys := map[string]bool{}
		for _, o := range got.Options {
			keys[o.Key] = true
		}
		assert.True(t, keys["lazy-mode"] && keys["spec-type"] && keys["ctx-size"])
	})

	t.Run("off without -edit-config", func(t *testing.T) {
		for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete} {
			w := do(method, "/api/config/models/big-q6", `{}`)
			assert.Equal(t, http.StatusForbidden, w.Code, method)
			assert.Contains(t, w.Body.String(), "-edit-config")
		}
	})

	s.SetConfigEditor(&configedit.Editor{ConfigPath: path, Watching: true})

	t.Run("settings", func(t *testing.T) {
		w := do(http.MethodGet, "/api/config/models/big-q6", "")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var got configedit.Settings
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		assert.True(t, got.Editable)
		assert.Equal(t, 3600, got.TTL)
		assert.Equal(t, []configedit.Capacity{{Pool: "a", Value: 5000}}, got.Capacities)
		assert.Contains(t, got.Block, "--ctx-size 65536")

		assert.Equal(t, http.StatusNotFound, do(http.MethodGet, "/api/config/models/nope", "").Code)
	})

	t.Run("update", func(t *testing.T) {
		before, _ := os.ReadFile(path)
		body := `{"name":"Big","ttl":600,"capacities":{"a":4000},"options":{"lazy-mode":"on","ctx-size":"32768","spec-type":"none"}}`

		w := do(http.MethodPut, "/api/config/models/big-q6?dry_run=true", body)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var got configedit.Changed
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		assert.True(t, got.Changed)
		assert.Contains(t, got.After, "--lazy-mode on")
		after, _ := os.ReadFile(path)
		assert.Equal(t, string(before), string(after), "a dry run writes nothing")

		w = do(http.MethodPut, "/api/config/models/big-q6", body)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		reloaded, err := config.LoadConfigSources(path, "")
		require.NoError(t, err)
		model := reloaded.Models["big-q6"]
		assert.Equal(t, "Big", model.Name)
		assert.Equal(t, 600, model.UnloadAfter)
		assert.Equal(t, int64(4000), model.Capacities["a"])
		assert.Contains(t, model.Cmd, "--spec-type none")
		assert.Contains(t, model.Cmd, "--ctx-size 32768")
		text, _ := os.ReadFile(path)
		assert.Contains(t, string(text), "a: 4000   # set in the web UI on ")

		for body, status := range map[string]int{
			`{"options":{"log-file":"/tmp/x"}}`:      http.StatusBadRequest,
			`{"options":{"ctx-size":"1 --rpc h:1"}}`: http.StatusBadRequest,
			`{"cmd":"rm -rf /"}`:                     http.StatusBadRequest,
			`{"ttl":-1}`:                             http.StatusBadRequest,
			`not json`:                               http.StatusBadRequest,
		} {
			assert.Equal(t, status, do(http.MethodPut, "/api/config/models/big-q6", body).Code, body)
		}
		assert.Equal(t, http.StatusUnprocessableEntity, do(http.MethodPut, "/api/config/models/embed", `{"options":{"ctx-size":"512"}}`).Code)
		assert.Equal(t, http.StatusNotFound, do(http.MethodPut, "/api/config/models/nope", `{}`).Code)
	})

	t.Run("remove", func(t *testing.T) {
		w := do(http.MethodDelete, "/api/config/models/embed?dry_run=true", "")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		text, _ := os.ReadFile(path)
		assert.Contains(t, string(text), "embed:")

		w = do(http.MethodDelete, "/api/config/models/embed", "")
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		reloaded, err := config.LoadConfigSources(path, "")
		require.NoError(t, err)
		assert.NotContains(t, reloaded.Models, "embed")
		assert.Contains(t, reloaded.Models, "big-q6")
		assert.FileExists(t, filepath.Join(dir, "embed.gguf"), "the file stays")
	})
}
