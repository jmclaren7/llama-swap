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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServer_AddFirstModel(t *testing.T) {
	servers := []string{"/usr/bin/llama-server", "/opt/other/llama-server"}
	old := findLlamaServers
	findLlamaServers = func() []string { return servers }
	t.Cleanup(func() { findLlamaServers = old })

	dir := t.TempDir()
	arch := func(name, arch string, extra ...gguftest.Pair) {
		gguftest.Write(t, filepath.Join(dir, name), append([]gguftest.Pair{{Key: "general.architecture", Value: arch}}, extra...)...)
	}
	arch("Chat-Q4_K_M.gguf", "llama", gguftest.Pair{Key: "llama.context_length", Value: uint32(4096)})
	arch("embed.gguf", "bert", gguftest.Pair{Key: "bert.pooling_type", Value: uint32(1)})
	arch("speech.gguf", "audiocpp")
	arch("image.gguf", "flux")
	require.NoError(t, os.Truncate(filepath.Join(dir, "Chat-Q4_K_M.gguf"), 1000<<20))

	start := func(t *testing.T, text string) (string, func(target, body string) (int, apiModelDraft, string)) {
		path := filepath.Join(t.TempDir(), "config.yaml")
		require.NoError(t, os.WriteFile(path, []byte(text), 0o644))
		cfg, err := config.LoadConfigSources(path, "")
		require.NoError(t, err)
		s := newTestServerWithConfig(cfg, newStubRouter(nil, ""), newStubRouter(nil, ""))
		t.Cleanup(func() { s.store.Close() })
		m, err := modeldl.New(dir, &modeldl.Hub{})
		require.NoError(t, err)
		t.Cleanup(m.Close)
		s.SetDownloads(m)
		s.SetConfigEditor(&configedit.Editor{ConfigPath: path, Watching: true})
		return path, func(target, body string) (int, apiModelDraft, string) {
			w := httptest.NewRecorder()
			s.ServeHTTP(w, httptest.NewRequest(http.MethodPost, target, strings.NewReader(body)))
			var got apiModelDraft
			json.Unmarshal(w.Body.Bytes(), &got)
			return w.Code, got, w.Body.String()
		}
	}
	const draftPath, addPath = "/api/config/models/draft", "/api/config/models"

	t.Run("with nothing to copy, a server on the machine runs it", func(t *testing.T) {
		path, post := start(t, "models: {}\n")
		code, got, raw := post(draftPath, `{"file":"Chat-Q4_K_M.gguf"}`)
		require.Equal(t, http.StatusOK, code, raw)
		assert.Empty(t, got.Problem)
		assert.Equal(t, servers, got.Servers)
		assert.Equal(t, servers[0], got.Server)
		assert.Equal(t, "llama-server", got.Engine)
		assert.Empty(t, got.From)
		assert.Empty(t, got.Capacities)
		assert.Contains(t, got.Block, "      /usr/bin/llama-server --host 127.0.0.1 --port ${PORT}\n      -m "+dir+"/Chat-Q4_K_M.gguf")

		code, _, raw = post(addPath, `{"file":"Chat-Q4_K_M.gguf","server":"/opt/other/llama-server","id":"chat","ttl":600,"options":{"ctx-size":"4096"}}`)
		require.Equal(t, http.StatusCreated, code, raw)
		model, err := config.LoadConfig(path)
		require.NoError(t, err)
		assert.Contains(t, model.Models["chat"].Cmd, "/opt/other/llama-server --host 127.0.0.1")
		assert.Contains(t, model.Models["chat"].Cmd, "--ctx-size 4096")
		assert.Equal(t, 600, model.Models["chat"].UnloadAfter)
	})

	t.Run("an embedding model is started as one", func(t *testing.T) {
		_, post := start(t, "models: {}\n")
		_, got, _ := post(draftPath, `{"file":"embed.gguf"}`)
		assert.Contains(t, got.Block, "--embedding")
	})

	t.Run("only a server from the list is run", func(t *testing.T) {
		path, post := start(t, "models: {}\n")
		for _, server := range []string{"/bin/sh", "llama-server", "/usr/bin/llama-server --rpc x"} {
			code, _, raw := post(addPath, `{"file":"Chat-Q4_K_M.gguf","server":"`+server+`"}`)
			assert.Equal(t, http.StatusBadRequest, code, raw)
		}
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, "models: {}\n", string(data))
	})

	t.Run("files that need another server say so", func(t *testing.T) {
		_, post := start(t, "models: {}\n")
		for _, file := range []string{"speech.gguf", "image.gguf"} {
			_, got, _ := post(draftPath, `{"file":"`+file+`"}`)
			assert.Empty(t, got.Servers, file)
			assert.Contains(t, got.Problem, "by hand", file)
			code, _, _ := post(addPath, `{"file":"`+file+`","server":"/usr/bin/llama-server"}`)
			assert.Equal(t, http.StatusBadRequest, code, file)
		}
	})

	t.Run("without a server it says how to get one", func(t *testing.T) {
		findLlamaServers = func() []string { return []string{} }
		t.Cleanup(func() { findLlamaServers = func() []string { return servers } })
		_, post := start(t, "models: {}\n")
		_, got, _ := post(draftPath, `{"file":"Chat-Q4_K_M.gguf"}`)
		assert.Contains(t, got.Problem, "llama-server was not found")
		assert.Contains(t, got.Problem, "github.com/ggml-org/llama.cpp/releases")
		code, _, _ := post(addPath, `{"file":"Chat-Q4_K_M.gguf"}`)
		assert.Equal(t, http.StatusBadRequest, code)
	})

	const chat = "models:\n  chat-q8:\n    cmd: |\n      /bin/llama-server --port ${PORT}\n      -m /elsewhere/Chat-Q8_0.gguf\n"
	t.Run("a model that can be copied comes first, starting new stays possible", func(t *testing.T) {
		_, post := start(t, chat)
		_, got, _ := post(draftPath, `{"file":"Chat-Q4_K_M.gguf"}`)
		assert.Equal(t, "chat-q8", got.From)
		assert.Empty(t, got.Server)
		assert.Equal(t, servers, got.Servers)
		_, got, _ = post(draftPath, `{"file":"Chat-Q4_K_M.gguf","server":"/usr/bin/llama-server"}`)
		assert.Empty(t, got.From)
		assert.Len(t, got.Templates, 1)
		assert.Contains(t, got.Block, "/usr/bin/llama-server")
		code, _, _ := post(draftPath, `{"file":"Chat-Q4_K_M.gguf","server":"/usr/bin/llama-server","from":"chat-q8"}`)
		assert.Equal(t, http.StatusBadRequest, code)
	})

	t.Run("capacity pools", func(t *testing.T) {
		router := func(pools string) string {
			return "routing:\n  router:\n    use: capacity\n    settings:\n      capacity:\n        pools: {" + pools + "}\nmodels: {}\n"
		}
		_, post := start(t, router("gpu: 9000"))
		_, got, raw := post(draftPath, `{"file":"Chat-Q4_K_M.gguf"}`)
		assert.Empty(t, got.Problem, raw)
		assert.Equal(t, []apiDraftCapacity{{Pool: "gpu", Value: 1100, Estimate: 1100}}, got.Capacities)
		assert.Contains(t, got.Block, "gpu: 1100   # estimated from the file size, not measured")

		_, post = start(t, router("gpu: 9000, ram: 9000"))
		_, got, _ = post(draftPath, `{"file":"Chat-Q4_K_M.gguf"}`)
		assert.Contains(t, got.Problem, "from the pool it runs in")
		assert.Len(t, got.Capacities, 2)
		_, got, _ = post(draftPath, `{"file":"Chat-Q4_K_M.gguf","capacities":{"gpu":1500}}`)
		assert.Empty(t, got.Problem)
		assert.Contains(t, got.Block, "gpu: 1500   # set when the model was added, not measured\n      ram: 0")
	})
}
