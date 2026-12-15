package server

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/mostlygeek/llama-swap/internal/config"
	"github.com/mostlygeek/llama-swap/internal/configedit"
	"github.com/mostlygeek/llama-swap/internal/engines"
	"github.com/mostlygeek/llama-swap/internal/gguf/gguftest"
	"github.com/mostlygeek/llama-swap/internal/hw"
	"github.com/mostlygeek/llama-swap/internal/modeldl"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// llamaReleases stands in for llama.cpp's releases on GitHub with a CPU and
// a Vulkan build of two tags. The version release names the older one.
func llamaReleases(t *testing.T) *httptest.Server {
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tw := tar.NewWriter(gz)
	const script = "#!/bin/sh\necho 'Available devices:'\necho '  GPU0: Test GPU (1024 MiB, 512 MiB free)'\n"
	require.NoError(t, tw.WriteHeader(&tar.Header{Name: "llama/llama-server", Mode: 0o755, Size: int64(len(script)), Typeflag: tar.TypeReg}))
	_, err := tw.Write([]byte(script))
	require.NoError(t, err)
	require.NoError(t, tw.Close())
	require.NoError(t, gz.Close())
	sum := sha256.Sum256(archive.Bytes())

	var srv *httptest.Server
	build := func(tag string) string {
		assets := []string{}
		for _, middle := range []string{"ubuntu-x64", "ubuntu-vulkan-x64", "ubuntu-arm64", "ubuntu-vulkan-arm64", "macos-arm64", "macos-x64"} {
			assets = append(assets, fmt.Sprintf(`{"name":"llama-%s-bin-%s.tar.gz","size":%d,"digest":"sha256:%s","browser_download_url":"%s/archive"}`,
				tag, middle, archive.Len(), hex.EncodeToString(sum[:]), srv.URL))
		}
		return fmt.Sprintf(`{"tag_name":"%s","published_at":"2026-12-04T00:00:00Z","assets":[%s]}`, tag, strings.Join(assets, ","))
	}
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			fmt.Fprintf(w, `{"tag_name":"v1.0.0","assets":[{"name":"nightly-tag.txt","browser_download_url":"%s/tag"}]}`, srv.URL)
		case "/tag":
			fmt.Fprintln(w, "b100")
		case "/releases":
			fmt.Fprintf(w, "[%s,%s]", build("b200"), build("b100"))
		case "/releases/tags/b100", "/releases/tags/b200":
			fmt.Fprint(w, build(filepath.Base(r.URL.Path)))
		case "/archive":
			_, _ = w.Write(archive.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestServer_EngineUsedByPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses links")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	variant := filepath.Join(root, "engines", "llama.cpp", "vulkan")
	for _, build := range []string{"b100", "b200"} {
		require.NoError(t, os.MkdirAll(filepath.Join(variant, build), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(variant, build, "llama-server"), nil, 0o755))
	}
	require.NoError(t, os.Symlink("b200", filepath.Join(variant, "current")))
	require.NoError(t, os.Symlink(filepath.Join(root, "engines"), filepath.Join(root, "link")))
	require.NoError(t, os.Symlink(filepath.Join(variant, "b100", "llama-server"), filepath.Join(root, "my-server")))
	t.Chdir(root)

	for program, want := range map[string][]string{
		filepath.Join(variant, "current", "llama-server"):              {"current", "b200"},
		"./engines/llama.cpp/vulkan/current/llama-server":              {"current", "b200"},
		"engines/llama.cpp/vulkan/b100/llama-server":                   {"b100", "b100"},
		filepath.Join(root, "link/llama.cpp/vulkan/b100/llama-server"): {"b100"},
		"./my-server": {"b100"},
		filepath.Join(variant, "b999", "llama-server"):  {"b999"},
		filepath.Join(variant+"-old", "b100", "server"): nil,
		"engines/llama.cpp/cpu/current/llama-server":    nil,
		"llama-server":          nil,
		"/usr/bin/llama-server": nil,
	} {
		assert.Equal(t, want, buildsNamed(variant, program), program)
	}
}

func TestServer_EnginesAPI(t *testing.T) {
	if !engines.LlamaCpp.Supports(runtime.GOOS, runtime.GOARCH) {
		t.Skip("llama.cpp builds are not installed on " + runtime.GOOS + "/" + runtime.GOARCH)
	}
	old := findLlamaServers
	findLlamaServers = func() []string { return []string{"/usr/bin/llama-server"} }
	t.Cleanup(func() { findLlamaServers = old })

	dir, models := t.TempDir(), t.TempDir()
	gguftest.Write(t, filepath.Join(models, "chat.gguf"), gguftest.Pair{Key: "general.architecture", Value: "llama"}, gguftest.Pair{Key: "llama.context_length", Value: uint32(4096)})
	variant := "vulkan"
	if runtime.GOOS == "darwin" {
		variant = "metal"
	}
	server := filepath.Join(dir, "llama.cpp", variant, "current", "llama-server")

	start := func(t *testing.T, text string) (*Server, func(method, target, body string) *httptest.ResponseRecorder) {
		path := filepath.Join(t.TempDir(), "config.yaml")
		require.NoError(t, os.WriteFile(path, []byte(text), 0o644))
		cfg, err := config.LoadConfigSources(path, "")
		require.NoError(t, err)
		s := newTestServerWithConfig(cfg, newStubRouter(nil, ""), newStubRouter(nil, ""))
		t.Cleanup(func() { s.store.Close() })
		amd := "AMD"
		s.hardware = &hw.HardwareSnapshot{Accelerators: []hw.Accelerator{{Vendor: &amd}}}
		dl, err := modeldl.New(models, &modeldl.Hub{})
		require.NoError(t, err)
		t.Cleanup(dl.Close)
		s.SetDownloads(dl)
		s.SetConfigEditor(&configedit.Editor{ConfigPath: path, Watching: true})
		return s, func(method, target, body string) *httptest.ResponseRecorder {
			w := httptest.NewRecorder()
			s.ServeHTTP(w, httptest.NewRequest(method, target, strings.NewReader(body)))
			return w
		}
	}
	status := func(t *testing.T, do func(method, target, body string) *httptest.ResponseRecorder) apiEngines {
		var got apiEngines
		require.NoError(t, json.Unmarshal(do(http.MethodGet, "/api/engines", "").Body.Bytes(), &got))
		return got
	}

	s, do := start(t, "models: {}\n")
	got := status(t, do)
	assert.False(t, got.Enabled)
	assert.Contains(t, got.Reason, "-engines-dir")
	for _, target := range []string{"/api/engines/llama.cpp", "/api/engines/llama.cpp/vulkan/b100/use"} {
		assert.Equal(t, http.StatusForbidden, do(http.MethodPost, target, "{}").Code)
	}

	srv := llamaReleases(t)
	m, err := engines.New(dir, &engines.Releases{API: srv.URL, HTTP: srv.Client(), Keep: time.Hour})
	require.NoError(t, err)
	t.Cleanup(m.Close)
	set := engines.SetOf(m)
	s.SetEngines(set)
	got = status(t, do)
	assert.True(t, got.Enabled)
	assert.Equal(t, dir, got.Dir)
	require.Len(t, got.Projects, 1)
	assert.Equal(t, "llama.cpp", got.Projects[0].Project)
	assert.Equal(t, "llama-server", got.Projects[0].Server)
	assert.Empty(t, got.Projects[0].Installed)
	assert.Nil(t, got.Projects[0].Job)
	assert.Equal(t, http.StatusNotFound, do(http.MethodGet, "/api/engines/comfyui/releases", "").Code)

	var releases apiReleases
	w := do(http.MethodGet, "/api/engines/llama.cpp/releases", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &releases))
	assert.Equal(t, "b100", releases.Stable.Build)
	assert.Equal(t, "v1.0.0", releases.Stable.Version)
	require.NotNil(t, releases.Newest)
	assert.Equal(t, "b200", releases.Newest.Build)
	assert.Equal(t, variant, releases.Stable.Variants[0].Variant)
	assert.Equal(t, "best", releases.Stable.Variants[0].Fit)
	assert.NotEmpty(t, releases.Stable.Variants[0].Note)

	for body, want := range map[string]int{
		`not json`: 400, `{"variant":"` + variant + `"}`: 400, `{"variant":"x","build":"latest"}`: 400,
		`{"variant":"` + variant + `","build":"b100","url":"http://evil/x"}`: 400,
		`{"variant":"../..","build":"b100"}`:                                 404,
		`{"variant":"` + variant + `","build":"b999"}`:                       404,
	} {
		assert.Equal(t, want, do(http.MethodPost, "/api/engines/llama.cpp", body).Code, body)
	}
	assert.Equal(t, http.StatusNotFound, do(http.MethodDelete, "/api/engines/llama.cpp/job", "").Code)

	for _, build := range []string{"b100", "b200"} {
		w := do(http.MethodPost, "/api/engines/llama.cpp", `{"variant":"`+variant+`","build":"`+build+`"}`)
		require.Equal(t, http.StatusAccepted, w.Code, w.Body.String())
		require.Eventually(t, func() bool { got = status(t, do); return !got.Projects[0].Job.State.Active() }, 20*time.Second, 2*time.Millisecond)
		require.Equal(t, engines.StateDone, got.Projects[0].Job.State, got.Projects[0].Job.Error)
	}
	installed := got.Projects[0].Installed
	require.Len(t, installed, 1)
	assert.Equal(t, server, installed[0].Server)
	assert.Equal(t, "b200", installed[0].Builds[0].Build)
	assert.True(t, installed[0].Builds[0].Current)
	assert.Equal(t, http.StatusNoContent, do(http.MethodDelete, "/api/engines/llama.cpp/job", "").Code)

	t.Run("a first model runs on it", func(t *testing.T) {
		var draft apiModelDraft
		w := do(http.MethodPost, "/api/config/models/draft", `{"file":"chat.gguf"}`)
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &draft))
		assert.Equal(t, []string{server, "/usr/bin/llama-server"}, draft.Servers)
		assert.Contains(t, draft.Block, server+" --host 127.0.0.1")
	})

	t.Run("going back, and removing what nothing uses", func(t *testing.T) {
		s, do := start(t, "models:\n  chat:\n    cmd: "+server+" --port ${PORT} -m /m.gguf\n  pinned:\n    cmd: "+filepath.Join(filepath.Dir(filepath.Dir(server)), "b200", "llama-server")+" --port ${PORT} -m /m.gguf\n  other:\n    cmd: /usr/bin/llama-server --port ${PORT} -m /m.gguf\n")
		s.SetEngines(set)
		assert.Equal(t, []string{"chat", "pinned"}, status(t, do).Projects[0].Installed[0].UsedBy)
		base := "/api/engines/llama.cpp/" + variant
		assert.Equal(t, http.StatusNotFound, do(http.MethodPost, base+"/b999/use", "").Code)
		require.Equal(t, http.StatusNoContent, do(http.MethodPost, base+"/b100/use", "").Code)
		assert.True(t, status(t, do).Projects[0].Installed[0].Builds[1].Current)
		w := do(http.MethodDelete, base+"/b200", "")
		assert.Equal(t, http.StatusConflict, w.Code)
		assert.Contains(t, w.Body.String(), "pinned")
		assert.Equal(t, http.StatusConflict, do(http.MethodDelete, base+"/b100", "").Code, "the current one")

		s, do = start(t, "models:\n  chat:\n    cmd: "+server+" --port ${PORT} -m /m.gguf\n")
		s.SetEngines(set)
		require.Equal(t, http.StatusNoContent, do(http.MethodDelete, base+"/b200", "").Code)
		w = do(http.MethodDelete, base+"/b100", "")
		assert.Equal(t, http.StatusConflict, w.Code, "the last one, and a model runs on it")
		assert.Contains(t, w.Body.String(), "chat")

		s, do = start(t, "models: {}\n")
		s.SetEngines(set)
		require.Equal(t, http.StatusNoContent, do(http.MethodDelete, base+"/b100", "").Code)
		assert.Empty(t, status(t, do).Projects[0].Installed)
		findLlamaServers = func() []string { return nil }
		assert.Contains(t, do(http.MethodPost, "/api/config/models/draft", `{"file":"chat.gguf"}`).Body.String(), "on the Engines page")
	})
}
