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

const imageModelConfig = `macros:
  models: MODELS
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
    capabilities:
      in: [text, image]
      out: [image]
    capacities:
      a: 36000

  chat:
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

func TestServer_ImageModelAPI(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "img"), 0o755))
	for _, name := range []string{"image-Q4.gguf", "image-Q8.gguf"} {
		gguftest.Write(t, filepath.Join(dir, name), gguftest.Pair{Key: "general.architecture", Value: "hyvid"})
	}
	gguftest.Write(t, filepath.Join(dir, "encoder.gguf"))
	gguftest.Write(t, filepath.Join(dir, "small.gguf"))
	gguftest.Write(t, filepath.Join(dir, "chat.gguf"), gguftest.Pair{Key: "general.architecture", Value: "llama"}, gguftest.Pair{Key: "llama.context_length", Value: uint32(4096)})
	gguftest.Write(t, filepath.Join(dir, "mmproj.gguf"), gguftest.Pair{Key: "general.architecture", Value: "clip"})
	require.NoError(t, os.WriteFile(filepath.Join(dir, "img", "vae.safetensors"), []byte("weights"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o644))

	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(strings.Replace(imageModelConfig, "MODELS", dir, 1)), 0o644))
	cfg, err := config.LoadConfigSources(path, "")
	require.NoError(t, err)

	s := newTestServerWithConfig(cfg, newStubRouter([]string{"image-q4", "chat"}, "ok"), newStubRouter(nil, ""))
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

	t.Run("status says what an image model is", func(t *testing.T) {
		for _, model := range s.modelStatus() {
			if model.Id != "image-q4" {
				continue
			}
			require.NotNil(t, model.Info)
			assert.Equal(t, modelinfo.EngineSD, model.Info.Engine)
			assert.Equal(t, filepath.Join(dir, "image-Q4.gguf"), model.Info.Path)
			assert.Equal(t, modelinfo.KindDiffusion, model.Info.File.Kind)
			assert.Len(t, model.Info.Components, 2)
			assert.Equal(t, "6", model.Info.Options["sd-steps"])
		}
		var got apiDownloads
		require.NoError(t, json.Unmarshal(do(http.MethodGet, "/api/downloads", "").Body.Bytes(), &got))
		used := map[string][]string{}
		for _, f := range got.Files {
			used[f.Path] = f.UsedBy
		}
		assert.Equal(t, []string{"image-q4"}, used["image-Q4.gguf"])
		assert.Equal(t, []string{"image-q4"}, used["img/vae.safetensors"])
		assert.Equal(t, []string{"image-q4"}, used["encoder.gguf"])
		assert.Empty(t, used["image-Q8.gguf"])
	})

	t.Run("settings list the files it loads and the ones to choose from", func(t *testing.T) {
		got := settings("image-q4")
		assert.Equal(t, modelinfo.EngineSD, got.Engine)
		assert.Nil(t, got.Projectors)
		assert.Equal(t, []apiComponentSlot{
			{Role: "vae", Label: "VAE", Path: filepath.Join(dir, "img", "vae.safetensors"), Current: "img/vae.safetensors"},
			{Role: "llm", Label: "Text encoder", Path: filepath.Join(dir, "encoder.gguf"), Current: "encoder.gguf"},
		}, got.ComponentSlots)
		files := []string{}
		for _, f := range got.ComponentFiles {
			files = append(files, f.File)
		}
		assert.Equal(t, []string{"chat.gguf", "encoder.gguf", "image-Q4.gguf", "image-Q8.gguf", "img/vae.safetensors", "small.gguf"}, files,
			"no projector and nothing that is not a model file")

		chat := settings("chat")
		assert.Equal(t, modelinfo.EngineLlama, chat.Engine)
		assert.Empty(t, chat.ComponentSlots)
		assert.NotNil(t, chat.Projectors)
	})

	t.Run("a component is set by its name in the models directory", func(t *testing.T) {
		before, _ := os.ReadFile(path)
		w := do(http.MethodPut, "/api/config/models/image-q4?dry_run=true", `{"components":{"llm":"small.gguf"},"options":{"sd-steps":"8"}}`)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var got configedit.Changed
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		assert.Contains(t, got.After, "      --llm ${models}/small.gguf\n      --cfg-scale 1.0 --steps 8\n")
		after, _ := os.ReadFile(path)
		assert.Equal(t, string(before), string(after))

		for body, status := range map[string]int{
			`{"components":{"vae":"../outside.safetensors"}}`: http.StatusNotFound,
			`{"components":{"vae":"mmproj.gguf"}}`:            http.StatusNotFound,
			`{"components":{"vae":"notes.txt"}}`:              http.StatusNotFound,
			`{"components":{"lora":"small.gguf"}}`:            http.StatusBadRequest,
			`{"projector":"mmproj.gguf"}`:                     http.StatusBadRequest,
			`{"options":{"ctx-size":"4096"}}`:                 http.StatusBadRequest,
		} {
			assert.Equal(t, status, do(http.MethodPut, "/api/config/models/image-q4", body).Code, body)
		}
		assert.Equal(t, http.StatusBadRequest, do(http.MethodPut, "/api/config/models/chat", `{"components":{"vae":"img/vae.safetensors"}}`).Code)
		assert.Equal(t, http.StatusBadRequest, do(http.MethodPut, "/api/config/models/chat", `{"options":{"sd-steps":"8"}}`).Code)
		after, _ = os.ReadFile(path)
		assert.Equal(t, string(before), string(after))
	})

	t.Run("another quant is drafted as a copy of the image model", func(t *testing.T) {
		w := do(http.MethodPost, "/api/config/models/draft", `{"file":"image-Q8.gguf"}`)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var got apiModelDraft
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		assert.Equal(t, "image-q4", got.From)
		assert.Equal(t, modelinfo.EngineSD, got.Engine)
		assert.Contains(t, got.Block, "--diffusion-model ${models}/image-Q8.gguf")
		assert.Contains(t, got.Block, "--llm ${models}/encoder.gguf")
		assert.Empty(t, got.Problem)
		require.Len(t, got.ComponentSlots, 2)
		assert.Equal(t, "encoder.gguf", got.ComponentSlots[1].Current)
		assert.NotEmpty(t, got.ComponentFiles)
		assert.Empty(t, got.Projectors)

		w = do(http.MethodPost, "/api/config/models", `{"file":"image-Q8.gguf","id":"image-q8","components":{"llm":"small.gguf","vae":""},"options":{"sd-steps":"8"}}`)
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		assert.Equal(t, "small.gguf", got.ComponentSlots[1].Current)
		assert.Empty(t, got.ComponentSlots[0].Path, "the VAE was taken out")
		reloaded, err := config.LoadConfigSources(path, "")
		require.NoError(t, err)
		cmd := reloaded.Models["image-q8"].Cmd
		assert.Contains(t, cmd, "--diffusion-model "+filepath.Join(dir, "image-Q8.gguf"))
		assert.Contains(t, cmd, "--llm "+filepath.Join(dir, "small.gguf"))
		assert.Contains(t, cmd, "--steps 8")
		assert.NotContains(t, cmd, "--vae")
		assert.Contains(t, reloaded.Models["image-q4"].Cmd, "--vae "+filepath.Join(dir, "img", "vae.safetensors"))
	})

	t.Run("without the models directory", func(t *testing.T) {
		s.SetDownloads(nil)
		t.Cleanup(func() { s.SetDownloads(m) })
		got := settings("image-q4")
		require.Len(t, got.ComponentSlots, 2)
		assert.Empty(t, got.ComponentSlots[0].Current)
		assert.Equal(t, filepath.Join(dir, "img", "vae.safetensors"), got.ComponentSlots[0].Path)
		assert.Empty(t, got.ComponentFiles)
		w := do(http.MethodPut, "/api/config/models/image-q4", `{"components":{"llm":"small.gguf"}}`)
		assert.Equal(t, http.StatusForbidden, w.Code)
		assert.Contains(t, w.Body.String(), "-models-dir")
		assert.Equal(t, http.StatusOK, do(http.MethodPut, "/api/config/models/image-q4?dry_run=true", `{"components":{"vae":""}}`).Code)
	})
}
