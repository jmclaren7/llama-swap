package engines

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mostlygeek/llama-swap/internal/hw"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type entry struct {
	name, body, link string
	mode             int64
	kind             byte
}

func targz(t *testing.T, entries ...entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		if e.kind == 0 {
			e.kind = tar.TypeReg
		}
		require.NoError(t, tw.WriteHeader(&tar.Header{Name: e.name, Mode: e.mode, Size: int64(len(e.body)), Typeflag: e.kind, Linkname: e.link}))
		_, err := tw.Write([]byte(e.body))
		require.NoError(t, err)
	}
	require.NoError(t, tw.Close())
	require.NoError(t, gz.Close())
	return buf.Bytes()
}

// github stands in for GitHub with a set of files per release tag.
type github struct {
	*httptest.Server
	files map[string]map[string][]byte
	// order lists the tags, newest first. latest is the version release.
	order  []string
	latest string
	// corrupt serves a file that is not the one listed.
	corrupt string
	// breakAfter ends the first connection to each file early.
	breakAfter int
	requests   atomic.Int64
	served     map[string]int
}

func newGitHub(t *testing.T) *github {
	g := &github{files: map[string]map[string][]byte{}, served: map[string]int{}}
	g.Server = httptest.NewServer(http.HandlerFunc(g.serve))
	t.Cleanup(g.Close)
	old := retryWait
	retryWait = time.Millisecond
	t.Cleanup(func() { retryWait = old })
	return g
}

func (g *github) release(tag string) map[string]any {
	assets := []map[string]any{}
	for name, data := range g.files[tag] {
		sum := sha256.Sum256(data)
		assets = append(assets, map[string]any{
			"name": name, "size": len(data), "digest": "sha256:" + hex.EncodeToString(sum[:]),
			"browser_download_url": g.URL + "/dl/" + tag + "/" + name,
		})
	}
	return map[string]any{"tag_name": tag, "published_at": "2026-12-04T07:46:23Z", "assets": assets}
}

func (g *github) serve(w http.ResponseWriter, r *http.Request) {
	g.requests.Add(1)
	reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	switch path := r.URL.Path; {
	case path == "/api/releases/latest":
		reply(g.release(g.latest))
	case path == "/api/releases":
		list := []any{}
		for _, tag := range g.order {
			list = append(list, g.release(tag))
		}
		reply(list)
	case strings.HasPrefix(path, "/api/releases/tags/"):
		tag := strings.TrimPrefix(path, "/api/releases/tags/")
		if _, ok := g.files[tag]; !ok {
			http.NotFound(w, r)
			return
		}
		reply(g.release(tag))
	case strings.HasPrefix(path, "/dl/"):
		tag, name, _ := strings.Cut(strings.TrimPrefix(path, "/dl/"), "/")
		data := g.files[tag][name]
		if name == g.corrupt {
			data = bytes.Repeat([]byte("x"), len(data))
		}
		g.served[name]++
		if g.breakAfter > 0 && g.served[name] == 1 {
			w.Header().Set("Content-Length", fmt.Sprint(len(data)))
			_, _ = w.Write(data[:g.breakAfter])
			panic(http.ErrAbortHandler)
		}
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
	default:
		http.NotFound(w, r)
	}
}

const goodServer = `#!/bin/sh
echo 'load_backend: loaded CPU backend' >&2
echo 'Available devices:'
echo '  Vulkan0: Test GPU (RADV) (1024 MiB, 512 MiB free)'
`

// build fills a release the way llama.cpp does.
func (g *github) build(t *testing.T, tag, server string) {
	t.Helper()
	top := "llama-" + tag + "/"
	programs := targz(t,
		entry{name: top, kind: tar.TypeDir, mode: 0o755},
		entry{name: top + "llama-server", body: server, mode: 0o755},
		entry{name: top + "libllama.so.1", body: tag + strings.Repeat(" ", 5000), mode: 0o755},
		entry{name: top + "libllama.so", kind: tar.TypeSymlink, link: "libllama.so.1"},
		entry{name: top + "LICENSE", body: "MIT", mode: 0o644},
	)
	files := map[string][]byte{}
	for _, middle := range []string{"ubuntu-x64", "ubuntu-vulkan-x64", "ubuntu-rocm-10.0-x64", "ubuntu-cuda-12.8-x64", "ubuntu-cuda-13.5-x64", "ubuntu-sycl-fp16-x64", "ubuntu-arm64", "macos-arm64", "macos-x64"} {
		name := "llama-" + tag + "-bin-" + middle + ".tar.gz"
		files[name] = programs
		if strings.Contains(middle, "cuda") {
			files["cudart-"+name] = targz(t, entry{name: "cudart/libcudart.so.13", body: "cuda", mode: 0o755})
		}
	}
	files["llama-"+tag+"-bin-win-vulkan-x64.zip"] = []byte("zip")
	g.files[tag] = files
	g.order = append([]string{tag}, g.order...)
}

func (g *github) manager(t *testing.T) *Manager {
	t.Helper()
	m, err := New(t.TempDir(), &Releases{API: g.URL + "/api", HTTP: g.Client(), Keep: time.Hour})
	require.NoError(t, err)
	t.Cleanup(m.Close)
	m.goos, m.goarch = "linux", "amd64"
	return m
}

func finish(t *testing.T, m *Manager) Job {
	t.Helper()
	require.Eventually(t, func() bool { return !m.Job().State.Active() }, 20*time.Second, time.Millisecond)
	return *m.Job()
}

func needsShell(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("runs a shell script as llama-server")
	}
}

func TestEngines_Releases(t *testing.T) {
	g := newGitHub(t)
	g.build(t, "b100", goodServer)
	g.build(t, "b200", goodServer)
	g.files["b300"] = map[string][]byte{} // listed before its files are there
	g.order = append([]string{"b300"}, g.order...)
	g.files["v1.1.1"] = map[string][]byte{"nightly-tag.txt": []byte("b100\n")}
	g.latest = "v1.1.1"
	m := g.manager(t)
	ctx := context.Background()

	stable, err := m.Stable(ctx)
	require.NoError(t, err)
	assert.Equal(t, "b100", stable.Build)
	assert.Equal(t, "v1.1.1", stable.Version)
	keys := []string{}
	for _, v := range stable.Variants {
		keys = append(keys, v.Key)
	}
	assert.Equal(t, []string{"cuda13", "cuda12", "vulkan", "rocm", "cpu"}, keys)
	assert.Len(t, stable.Variants[0].Assets, 2, "CUDA comes with its libraries")

	newest, err := m.Newest(ctx)
	require.NoError(t, err)
	assert.Equal(t, "b200", newest.Build)
	assert.Empty(t, newest.Version)

	before := g.requests.Load()
	_, err = m.Stable(ctx)
	require.NoError(t, err)
	assert.Equal(t, before, g.requests.Load(), "answers are kept, GitHub allows few requests")

	for _, bad := range []string{"", "latest", "b1/../..", "v1.1.1", "b100?x=1"} {
		_, err := m.releases.Build(ctx, bad)
		assert.ErrorIs(t, err, ErrInvalid, bad)
	}
	_, err = m.releases.Build(ctx, "b999")
	assert.ErrorIs(t, err, ErrNotFound)

	m.goos, m.goarch = "darwin", "arm64"
	stable, err = m.Stable(ctx)
	require.NoError(t, err)
	require.Len(t, stable.Variants, 1)
	assert.Equal(t, "metal", stable.Variants[0].Key)
}

func TestEngines_AssetWithoutChecksum(t *testing.T) {
	r := Release{Build: "b1", Assets: []Asset{{Name: "llama-b1-bin-ubuntu-x64.tar.gz"}, {Name: "llama-b1-bin-ubuntu-cuda-13.5-x64.tar.gz", SHA256: "aa"}}}
	assert.Empty(t, llamaVariants(r, "linux", "amd64"), "nothing to check it against, or its libraries are missing")
}

func TestEngines_Install(t *testing.T) {
	needsShell(t)
	g := newGitHub(t)
	g.build(t, "b100", goodServer)
	g.build(t, "b200", goodServer)
	g.files["v1.1.1"] = map[string][]byte{"nightly-tag.txt": []byte("b100\n")}
	g.latest = "v1.1.1"
	g.breakAfter = 50
	m := g.manager(t)
	ctx := context.Background()
	_, err := m.Stable(ctx)
	require.NoError(t, err)
	assert.Empty(t, m.List())
	assert.Empty(t, m.Servers())

	job, err := m.Install(ctx, "cuda13", "b100")
	require.NoError(t, err)
	assert.Equal(t, StateDownloading, job.State)
	job = finish(t, m)
	require.Equal(t, StateDone, job.State, job.Error)
	assert.Equal(t, job.BytesTotal, job.BytesDone, "a connection that broke was continued")
	assert.Equal(t, "v1.1.1", job.Version)

	server := filepath.Join(m.Dir(), "llama.cpp", "cuda13", "current", "llama-server")
	assert.Equal(t, []string{server}, m.Servers())
	info, err := os.Stat(server)
	require.NoError(t, err)
	assert.NotZero(t, info.Mode()&0o111)
	assert.FileExists(t, filepath.Join(filepath.Dir(server), "libcudart.so.13"), "the second archive is unpacked beside the first")
	lib, err := os.ReadFile(filepath.Join(filepath.Dir(server), "libllama.so"))
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(string(lib), "b100"))
	entries, err := os.ReadDir(filepath.Join(m.Dir(), "llama.cpp"))
	require.NoError(t, err)
	assert.Len(t, entries, 1, "nothing temporary is left")

	_, err = m.Install(ctx, "cuda13", "b100")
	assert.ErrorIs(t, err, ErrConflict)

	_, err = m.Install(ctx, "cuda13", "b200")
	require.NoError(t, err)
	require.Equal(t, StateDone, finish(t, m).State)
	list := m.List()
	require.Len(t, list, 1)
	require.Len(t, list[0].Builds, 2, "the old build is kept")
	assert.Equal(t, "b200", list[0].Builds[0].Build)
	assert.True(t, list[0].Builds[0].Current)
	assert.Equal(t, "v1.1.1", list[0].Builds[1].Version)
	assert.False(t, list[0].Builds[1].Installed.IsZero())
	assert.Equal(t, []string{"Test GPU (RADV)"}, list[0].Builds[1].Devices)
	assert.Equal(t, server, list[0].Server, "a model's cmd stays valid")

	require.NoError(t, m.Use("cuda13", "b100"))
	lib, err = os.ReadFile(filepath.Join(filepath.Dir(server), "libllama.so"))
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(string(lib), "b100"), "back to the old build")
	assert.ErrorIs(t, m.Use("cuda13", "b999"), ErrNotFound)
	assert.ErrorIs(t, m.Use("../..", "b100"), ErrNotFound)

	assert.ErrorIs(t, m.Remove("cuda13", "b100"), ErrConflict, "the current one stays while there is another")
	require.NoError(t, m.Remove("cuda13", "b200"))
	require.NoError(t, m.Remove("cuda13", "b100"))
	assert.Empty(t, m.List())
	assert.NoDirExists(t, filepath.Join(m.Dir(), "llama.cpp", "cuda13"))
	assert.ErrorIs(t, m.Remove("cuda13", "b100"), ErrNotFound)
}

func TestEngines_InstallRefusesAndCleansUp(t *testing.T) {
	needsShell(t)
	ctx := context.Background()
	start := func(t *testing.T, server string) (*github, *Manager) {
		g := newGitHub(t)
		g.build(t, "b100", server)
		return g, g.manager(t)
	}
	nothingLeft := func(t *testing.T, m *Manager) {
		assert.Empty(t, m.List())
		left, _ := filepath.Glob(filepath.Join(m.Dir(), "llama.cpp", "*"))
		hidden, _ := filepath.Glob(filepath.Join(m.Dir(), "llama.cpp", ".*"))
		assert.Empty(t, append(left, hidden...))
	}

	t.Run("a file that is not the one listed", func(t *testing.T) {
		g, m := start(t, goodServer)
		g.corrupt = "llama-b100-bin-ubuntu-vulkan-x64.tar.gz"
		_, err := m.Install(ctx, "vulkan", "b100")
		require.NoError(t, err)
		job := finish(t, m)
		assert.Equal(t, StateFailed, job.State)
		assert.Contains(t, job.Error, "checksum")
		nothingLeft(t, m)
	})
	t.Run("a build that does not run here", func(t *testing.T) {
		_, m := start(t, "#!/bin/sh\necho 'libamdhip64.so: cannot open shared object file' >&2\nexit 127\n")
		_, err := m.Install(ctx, "rocm", "b100")
		require.NoError(t, err)
		job := finish(t, m)
		assert.Equal(t, StateFailed, job.State)
		assert.Contains(t, job.Error, "libamdhip64.so")
		nothingLeft(t, m)
	})
	t.Run("a GPU build that finds no GPU", func(t *testing.T) {
		_, m := start(t, "#!/bin/sh\necho 'Available devices:'\necho '  (none)'\n")
		_, err := m.Install(ctx, "rocm", "b100")
		require.NoError(t, err)
		job := finish(t, m)
		assert.Equal(t, StateFailed, job.State, "it would run models on the CPU")
		assert.Contains(t, job.Error, "ROCm runtime")
		nothingLeft(t, m)

		_, err = m.Install(ctx, "cpu", "b100")
		require.NoError(t, err)
		assert.Equal(t, StateDone, finish(t, m).State, "the CPU build needs none")
	})
	t.Run("cancelled", func(t *testing.T) {
		_, m := start(t, goodServer)
		reached := make(chan struct{})
		m.try = func(ctx context.Context, _ string, _ func(string) []string) ([]string, error) {
			close(reached)
			<-ctx.Done()
			return nil, ctx.Err()
		}
		_, err := m.Install(ctx, "cpu", "b100")
		require.NoError(t, err)
		<-reached
		_, err = m.Install(ctx, "vulkan", "b100")
		assert.ErrorIs(t, err, ErrConflict, "one at a time")
		assert.True(t, m.Cancel())
		assert.Equal(t, StateCancelled, finish(t, m).State)
		nothingLeft(t, m)
		assert.True(t, m.Cancel())
		assert.Nil(t, m.Job(), "a finished job is forgotten")
		assert.False(t, m.Cancel())
	})
	t.Run("requests it does not start", func(t *testing.T) {
		_, m := start(t, goodServer)
		for variant, want := range map[string]error{"sycl-fp16": ErrNotFound, "../x": ErrNotFound, "": ErrNotFound} {
			_, err := m.Install(ctx, variant, "b100")
			assert.ErrorIs(t, err, want, variant)
		}
		m.free = func(string) (uint64, bool) { return 100 << 20, true }
		_, err := m.Install(ctx, "cpu", "b100")
		assert.ErrorIs(t, err, ErrConflict)
		assert.ErrorContains(t, err, "space")
		m.goos = "windows"
		_, err = m.Install(ctx, "cpu", "b100")
		assert.ErrorIs(t, err, ErrConflict)
		assert.Nil(t, m.Job())
	})
	t.Run("what a stopped llama-swap left", func(t *testing.T) {
		dir := t.TempDir()
		old := filepath.Join(dir, "llama.cpp", ".tmp-123", "out")
		require.NoError(t, os.MkdirAll(old, 0o755))
		_, err := New(dir, nil)
		require.NoError(t, err)
		assert.NoDirExists(t, filepath.Dir(old))
		_, err = New(filepath.Join(dir, "missing"), nil)
		assert.Error(t, err)
	})
}

func TestEngines_UnpackStaysInside(t *testing.T) {
	outside := t.TempDir()
	for name, entries := range map[string][]entry{
		"a name that leads out":            {{name: "top/../../evil", body: "x"}},
		"an absolute name":                 {{name: "/etc/evil", body: "x"}},
		"a link that leads out":            {{name: "top/lib", kind: tar.TypeSymlink, link: "../../evil"}},
		"an absolute link":                 {{name: "top/lib", kind: tar.TypeSymlink, link: outside}},
		"a file through a link":            {{name: "top/a", kind: tar.TypeSymlink, link: outside}, {name: "top/a/evil", body: "x"}},
		"a hard link":                      {{name: "top/lib", kind: tar.TypeLink, link: "/etc/passwd"}},
		"a device":                         {{name: "top/dev", kind: tar.TypeChar}},
		"a link that leads out of the top": {{name: "top/lib", kind: tar.TypeSymlink, link: "../lib"}},
	} {
		t.Run(name, func(t *testing.T) {
			parent := t.TempDir()
			dir := filepath.Join(parent, "out")
			require.NoError(t, os.Mkdir(dir, 0o755))
			assert.Error(t, unpack(bytes.NewReader(targz(t, entries...)), dir, true))
			around, _ := os.ReadDir(parent)
			assert.Len(t, around, 1)
			evil, _ := os.ReadDir(outside)
			assert.Empty(t, evil)
		})
	}
	assert.Error(t, unpack(strings.NewReader("not an archive"), t.TempDir(), true))
}

func TestEngines_FetchGivesUp(t *testing.T) {
	old := retryWait
	retryWait = time.Millisecond
	t.Cleanup(func() { retryWait = old })
	tries := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		tries++
		w.WriteHeader(http.StatusBadGateway)
	}))
	t.Cleanup(srv.Close)
	err := fetch(context.Background(), srv.Client(), Asset{URL: srv.URL, Size: 10}, filepath.Join(t.TempDir(), "a"), func(int64) {})
	assert.ErrorContains(t, err, "502")
	assert.Equal(t, maxFailures, tries)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err = fetch(ctx, srv.Client(), Asset{URL: srv.URL, Size: 10}, filepath.Join(t.TempDir(), "a"), func(int64) {})
	assert.True(t, errors.Is(err, context.Canceled))
}

func TestEngines_Fit(t *testing.T) {
	gpu := func(vendor, model string) hw.Accelerator {
		a := hw.Accelerator{Vendor: &vendor}
		if model != "" {
			a.Model = &model
		}
		return a
	}
	for name, tc := range map[string]struct {
		gpus []hw.Accelerator
		best string
		no   []string
	}{
		"no GPU":                               {nil, "cpu", []string{"cuda13", "cuda12", "vulkan", "rocm"}},
		"NVIDIA":                               {[]hw.Accelerator{gpu("NVIDIA", "RTX 4090")}, "cuda13", []string{"rocm"}},
		"AMD":                                  {[]hw.Accelerator{gpu("AMD", "")}, "vulkan", []string{"cuda13", "cuda12"}},
		"Intel":                                {[]hw.Accelerator{gpu("Intel", "Arc")}, "vulkan", []string{"cuda13", "cuda12", "rocm"}},
		"AMD and an NVIDIA card that is stuck": {[]hw.Accelerator{gpu("NVIDIA", ""), gpu("AMD", "")}, "vulkan", []string{"cuda13", "cuda12"}},
	} {
		best, no := []string{}, []string{}
		for _, key := range order {
			fit, note := Fit(key, tc.gpus)
			assert.NotEmpty(t, note)
			switch {
			case key == "metal":
			case fit == FitBest:
				best = append(best, key)
			case fit == FitNo:
				no = append(no, key)
			}
		}
		assert.Equal(t, []string{tc.best}, best, name)
		assert.ElementsMatch(t, tc.no, no, name)
	}
}
