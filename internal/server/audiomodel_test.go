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

const audioModelConfig = `macros:
  models: MODELS
  audio: /bin/audiocpp_server-vulkan --host 127.0.0.1 --port ${PORT} --no-ui --backend vulkan
  sd: /bin/sd-server-vulkan --listen-port ${PORT}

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
      voices: [af_heart, af_bella]
    capacities:
      a: 500

  "parakeet":
    cmd: |
      ${audio}
      --task asr --family parakeet_tdt --model-id parakeet
      --model ${models}/parakeet-q8_0.gguf
    capacities:
      a: 1500

  "voice-chat":
    cmd: |
      /bin/llama-server-vulkan --port ${PORT}
      -m ${models}/chat.gguf
      --mmproj ${models}/mmproj-audio.gguf
    capacities:
      a: 6000

  "image":
    cmd: |
      ${sd}
      --diffusion-model ${models}/image.gguf
    capacities:
      a: 36000

routing:
  router:
    use: capacity
    settings:
      capacity:
        pools:
          a: 90000
`

func TestServer_AudioModelAPI(t *testing.T) {
	dir := t.TempDir()
	audio := func(name, family string) {
		gguftest.Write(t, filepath.Join(dir, name),
			gguftest.Pair{Key: "general.architecture", Value: "audiocpp"},
			gguftest.Pair{Key: "audiocpp.model_spec.family", Value: family},
		)
	}
	audio("kokoro-q8_0.gguf", "kokoro_tts")
	audio("kokoro-f16.gguf", "kokoro_tts")
	audio("parakeet-q8_0.gguf", "parakeet_tdt")
	audio("parakeet-f16.gguf", "parakeet_tdt")
	audio("whisper-q8_0.gguf", "whisper")
	for _, name := range []string{"chat.gguf", "chat-q4.gguf"} {
		gguftest.Write(t, filepath.Join(dir, name), gguftest.Pair{Key: "general.architecture", Value: "llama"}, gguftest.Pair{Key: "llama.context_length", Value: uint32(4096)})
	}
	gguftest.Write(t, filepath.Join(dir, "mmproj-audio.gguf"), gguftest.Pair{Key: "general.architecture", Value: "clip"}, gguftest.Pair{Key: "clip.has_audio_encoder", Value: true})
	gguftest.Write(t, filepath.Join(dir, "image.gguf"), gguftest.Pair{Key: "general.architecture", Value: "hyvid"})

	path := filepath.Join(t.TempDir(), "config.yaml")
	text := strings.Replace(audioModelConfig, "MODELS", dir, 1)
	require.NoError(t, os.WriteFile(path, []byte(text), 0o644))
	cfg, err := config.LoadConfigSources(path, "")
	require.NoError(t, err)

	s := newTestServerWithConfig(cfg, newStubRouter([]string{"kokoro", "parakeet", "voice-chat", "image"}, "ok"), newStubRouter(nil, ""))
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
	draft := func(body string) apiModelDraft {
		t.Helper()
		w := do(http.MethodPost, "/api/config/models/draft", body)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var got apiModelDraft
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		return got
	}
	templates := func(d apiModelDraft) []string {
		ids := []string{}
		for _, tpl := range d.Templates {
			ids = append(ids, tpl.ID)
		}
		return ids
	}

	t.Run("status says what an audio model is", func(t *testing.T) {
		seen := 0
		for _, model := range s.modelStatus() {
			switch model.Id {
			case "kokoro":
				seen++
				require.NotNil(t, model.Info)
				assert.Equal(t, modelinfo.EngineAudio, model.Info.Engine)
				assert.Equal(t, modelinfo.KindAudio, model.Info.File.Kind)
				assert.Equal(t, "kokoro_tts", model.Info.File.Family)
				assert.Equal(t, []string{"audio_speech"}, model.Info.Capabilities)
				assert.Equal(t, "af_heart", model.Info.Options["audio-voice-id"])
			case "parakeet":
				seen++
				assert.Equal(t, []string{"audio_transcriptions"}, model.Info.Capabilities)
			case "voice-chat":
				seen++
				assert.Equal(t, modelinfo.EngineLlama, model.Info.Engine)
				assert.Empty(t, model.Info.Capabilities, "a projector that only hears gives no sight")
			}
		}
		assert.Equal(t, 3, seen)
	})

	t.Run("settings offer its own options and no projector", func(t *testing.T) {
		got := settings("kokoro")
		assert.Equal(t, modelinfo.EngineAudio, got.Engine)
		assert.Equal(t, map[string]string{"audio-backend": "vulkan", "audio-voice-id": "af_heart"}, got.Options)
		assert.Nil(t, got.Projectors)
		assert.Empty(t, got.ComponentSlots)
		assert.Equal(t, []string{"af_heart", "af_bella"}, got.Voices)
		assert.Empty(t, settings("parakeet").Voices)

		chat := settings("voice-chat")
		assert.Equal(t, modelinfo.EngineLlama, chat.Engine)
		assert.NotNil(t, chat.Projectors)
		assert.Empty(t, chat.Voices)

		image := settings("image")
		files := []string{}
		for _, f := range image.ComponentFiles {
			files = append(files, f.File)
		}
		assert.Equal(t, []string{"chat-q4.gguf", "chat.gguf", "image.gguf"}, files, "an audio.cpp model is not a file an image model loads")
	})

	t.Run("an option is saved, a llama-server argument is refused", func(t *testing.T) {
		w := do(http.MethodPut, "/api/config/models/kokoro?dry_run=true", `{"options":{"audio-voice-id":"af_bella","audio-output-gain-db":"3"}}`)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var changed configedit.Changed
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &changed))
		assert.Contains(t, changed.After, "--voice-id af_bella\n      --output-gain-db 3\n")

		for body, says := range map[string]string{
			`{"options":{"ctx-size":"4096"}}`:                "this model runs audiocpp_server",
			`{"options":{"audio-voice-id":"af_heart --ui"}}`: "is not a name that can be written into the cmd",
			`{"options":{"audio-speaking-rate":"1.5"}}`:      "is not an option that can be set",
			`{"projector":"mmproj-audio.gguf"}`:              "this model runs audiocpp_server",
			`{"components":{"vae":"image.gguf"}}`:            "belongs to an image model",
		} {
			w := do(http.MethodPut, "/api/config/models/kokoro", body)
			assert.Equal(t, http.StatusBadRequest, w.Code, body)
			assert.Contains(t, w.Body.String(), says, body)
		}
		after, _ := os.ReadFile(path)
		assert.Equal(t, text, string(after))
	})

	t.Run("another quant is drafted as a copy of the same family", func(t *testing.T) {
		got := draft(`{"file":"kokoro-f16.gguf"}`)
		assert.Empty(t, got.Problem)
		assert.Equal(t, "kokoro", got.From)
		assert.Equal(t, modelinfo.EngineAudio, got.Engine)
		assert.Equal(t, []string{"kokoro"}, templates(got), "only a model of the file's family can be copied")
		assert.Empty(t, got.Projectors)
		assert.Equal(t, []string{"af_heart", "af_bella"}, got.Voices)
		assert.Contains(t, got.Block, "--task tts --family kokoro_tts --model-id kokoro-f16\n")
		assert.Contains(t, got.Block, "--model ${models}/kokoro-f16.gguf\n")
	})

	t.Run("a file is not copied onto a server that cannot load it", func(t *testing.T) {
		for body, says := range map[string]string{
			`{"file":"kokoro-f16.gguf","from":"voice-chat","id":"k2"}`: "this file is an audio.cpp model, which only audiocpp_server loads",
			`{"file":"kokoro-f16.gguf","from":"parakeet","id":"k2"}`:   "parakeet runs the audio.cpp family parakeet_tdt and this file belongs to kokoro_tts",
			`{"file":"chat-q4.gguf","from":"kokoro","id":"chat-2"}`:    "kokoro runs audiocpp_server, which loads only audio.cpp models",
		} {
			got := draft(body)
			assert.Contains(t, got.Problem, says, body)
			assert.Empty(t, got.Block, body)
			w := do(http.MethodPost, "/api/config/models", body)
			assert.Equal(t, http.StatusBadRequest, w.Code, body)
			assert.Contains(t, w.Body.String(), says, body)
		}
		assert.Equal(t, []string{"voice-chat", "image"}, templates(draft(`{"file":"chat-q4.gguf"}`)), "a llama-server file is offered no audio model")

		got := draft(`{"file":"whisper-q8_0.gguf"}`)
		assert.Empty(t, got.From)
		assert.Empty(t, got.Templates)
		assert.Contains(t, got.Problem, "this file is an audio.cpp model of the family whisper")
		after, _ := os.ReadFile(path)
		assert.Equal(t, text, string(after))
	})

	t.Run("the copy is written with its own ID", func(t *testing.T) {
		w := do(http.MethodPost, "/api/config/models", `{"file":"parakeet-f16.gguf","id":"parakeet-f16"}`)
		require.Equal(t, http.StatusCreated, w.Code, w.Body.String())
		loaded, err := config.LoadConfigSources(path, "")
		require.NoError(t, err)
		cmd := loaded.Models["parakeet-f16"].Cmd
		assert.Contains(t, cmd, "--model-id parakeet-f16")
		assert.Contains(t, cmd, "--model "+filepath.Join(dir, "parakeet-f16.gguf"))
		assert.Contains(t, loaded.Models["parakeet"].Cmd, "--model-id parakeet\n", "the copied model keeps its own")
	})
}
