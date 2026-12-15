package engines

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func assetsNamed(names ...string) Release {
	r := Release{}
	for _, n := range names {
		r.Assets = append(r.Assets, Asset{Name: n, SHA256: "ab", Size: 1})
	}
	return r
}

func keys(vs []Variant) []string {
	out := []string{}
	for _, v := range vs {
		out = append(out, v.Key)
	}
	return out
}

func TestEngines_ProjectVariants(t *testing.T) {
	// Asset names as stable-diffusion.cpp and audio.cpp publish them.
	sd := assetsNamed(
		"cudart-sd-bin-win-cu12-x64.zip",
		"sd-master-bb5af6a-bin-Darwin-macOS-26.7.3-arm64.zip",
		"sd-master-bb5af6a-bin-Linux-Ubuntu-24.04-x86_64-rocm-10.1.0.zip",
		"sd-master-bb5af6a-bin-Linux-Ubuntu-24.04-x86_64-vulkan.zip",
		"sd-master-bb5af6a-bin-Linux-Ubuntu-24.04-x86_64.zip",
		"sd-master-bb5af6a-bin-win-cuda12-x64.zip",
		"sd-master-bb5af6a-bin-win-vulkan-x64.zip",
	)
	assert.Equal(t, []string{"metal"}, keys(sdVariants(sd, "darwin", "arm64")))
	assert.Equal(t, []string{"vulkan", "rocm", "cpu"}, keys(sdVariants(sd, "linux", "amd64")))
	assert.Empty(t, sdVariants(sd, "linux", "arm64"))

	audio := assetsNamed(
		"audio-v0.9.8-bin-macos-arm64-metal.tar.gz",
		"audio-v0.9.8-bin-macos-x64-cpu.tar.gz",
		"audio-v0.9.8-bin-ubuntu-x64-cpu-portable.tar.gz",
		"audio-v0.9.8-bin-ubuntu-x64-cpu.tar.gz",
		"audio-v0.9.8-bin-ubuntu-x64-cuda12.8-colab.tar.gz",
		"audio-v0.9.8-bin-ubuntu-x64-rocm10.0.0-test.tar.gz",
		"audio-v0.9.8-bin-ubuntu-x64-vulkan-portable.tar.gz",
		"audio-v0.9.8-bin-ubuntu-x64-vulkan.tar.gz",
		"audio-v0.9.8-lib-ubuntu-x64-vulkan.tar.gz",
		"audio-v0.9.8-cudart-ubuntu-x64-cuda12.8.tar.gz",
		"audio-v0.9.8-bin-windows-x64-vulkan.zip",
		"audio-v0.9.8-mr3-acemusic-bin-ubuntu-x64-vulkan.tar.gz",
	)
	audio.Build = "v0.9.8"
	linux := audioVariants(audio, "linux", "amd64")
	assert.Equal(t, []string{"vulkan", "cpu"}, keys(linux), "one offer for each, of this release's tag")
	assert.Equal(t, "audio-v0.9.8-bin-ubuntu-x64-vulkan.tar.gz", linux[0].Assets[0].Name)
	family := audio
	family.Build = "v0.9.8-mr3-acemusic"
	assert.Equal(t, "audio-v0.9.8-mr3-acemusic-bin-ubuntu-x64-vulkan.tar.gz", audioVariants(family, "linux", "amd64")[0].Assets[0].Name)
	// Whatever a release holds, a key is offered once.
	assert.Equal(t, []string{"vulkan"}, keys(sortVariants([]Variant{{Key: "vulkan", Assets: []Asset{{Name: "a"}}}, {Key: "vulkan", Assets: []Asset{{Name: "b"}}}})))
	assert.Equal(t, []string{"metal"}, keys(audioVariants(audio, "darwin", "arm64")))
	assert.Equal(t, []string{"cpu"}, keys(audioVariants(audio, "darwin", "amd64")))
}

func TestEngines_ProjectDevices(t *testing.T) {
	// What each server prints, from a machine with an AMD APU.
	llama := "load_backend: loaded Vulkan backend\nAvailable devices:\n  Vulkan0: AMD Radeon 8060S Graphics (RADV STRIX_HALO) (104448 MiB, 61446 MiB free)\n"
	assert.Equal(t, []string{"AMD Radeon 8060S Graphics (RADV STRIX_HALO)"}, llamaDevices(llama))

	sd := "ggml_vulkan: Found 1 Vulkan devices:\nggml_vulkan: 0 = AMD Radeon 8060S Graphics (RADV STRIX_HALO) (radv) | uma: 1\n" +
		"load_backend: loaded Vulkan backend from /x/libggml-vulkan.so\nVulkan0\tAMD Radeon 8060S Graphics (RADV STRIX_HALO)\nCPU\tAMD RYZEN AI MAX+ 395 w/ Radeon 8060S\n"
	assert.Equal(t, []string{"AMD Radeon 8060S Graphics (RADV STRIX_HALO)"}, sdDevices(sd))
	assert.Empty(t, sdDevices("CPU\tAMD RYZEN AI MAX+ 395\n"))

	audio := "ggml_vulkan: Found 1 Vulkan devices:\navailable_devices=2\nVulkan:0 \"AMD Radeon 8060S Graphics (RADV STRIX_HALO)\" [IGPU]\n" +
		"CPU:0 \"AMD RYZEN AI MAX+ 395 w/ Radeon 8060S\" [CPU]\nselect with: --backend <cuda|hip|vulkan|metal|webgpu|sycl|cpu> --device <index>\n"
	assert.Equal(t, []string{"AMD Radeon 8060S Graphics (RADV STRIX_HALO)"}, audioDevices(audio))
	assert.Empty(t, audioDevices("available_devices=1\nCPU:0 \"AMD RYZEN\" [CPU]\n"))
}

func TestEngines_CompareBuilds(t *testing.T) {
	builds := []string{"b9999", "b12977", "b100", "v0.9.10", "v0.9.8", "v0.9.8-mr3-acemusic", "master-1247-bb5af6a", "master-999-999f489"}
	slices.SortFunc(builds, compareBuilds)
	assert.Equal(t, []string{"b100", "b9999", "b12977", "master-999-999f489", "master-1247-bb5af6a", "v0.9.8", "v0.9.8-mr3-acemusic", "v0.9.10"}, builds)
}

type zipEntry struct {
	name, body string
	mode       fs.FileMode
}

func zipOf(t *testing.T, entries ...zipEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		h.SetMode(e.mode)
		w, err := zw.CreateHeader(h)
		require.NoError(t, err)
		_, err = w.Write([]byte(e.body))
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func TestEngines_UnpackFlatArchives(t *testing.T) {
	t.Run("a zip keeps its programs runnable", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "a.zip")
		require.NoError(t, os.WriteFile(file, zipOf(t,
			zipEntry{name: "sd-server", body: "#!/bin/sh\n", mode: 0o755},
			zipEntry{name: "libggml.so", body: "lib", mode: 0o755},
			zipEntry{name: "ggml.txt", body: "MIT", mode: 0o644},
			zipEntry{name: "libggml.so.1", body: "libggml.so", mode: fs.ModeSymlink | 0o777},
			zipEntry{name: "docs/", mode: fs.ModeDir | 0o755},
			zipEntry{name: "docs/README.md", body: "read", mode: 0o644},
		), 0o644))
		out := t.TempDir()
		require.NoError(t, unpackFile(file, out, false))
		info, err := os.Stat(filepath.Join(out, "sd-server"))
		require.NoError(t, err)
		assert.NotZero(t, info.Mode()&0o100, "runnable")
		info, err = os.Stat(filepath.Join(out, "ggml.txt"))
		require.NoError(t, err)
		assert.Zero(t, info.Mode()&0o111)
		target, err := os.Readlink(filepath.Join(out, "libggml.so.1"))
		require.NoError(t, err)
		assert.Equal(t, "libggml.so", target)
		_, err = os.Stat(filepath.Join(out, "docs", "README.md"))
		assert.NoError(t, err, "a directory in a flat archive is kept as it is")
	})

	t.Run("a flat tarball keeps its directories", func(t *testing.T) {
		out := t.TempDir()
		require.NoError(t, unpack(bytes.NewReader(targz(t,
			entry{name: "./", kind: tar.TypeDir, mode: 0o755},
			entry{name: "./audiocpp_server", body: "x", mode: 0o755},
			entry{name: "./model_specs/", kind: tar.TypeDir, mode: 0o755},
			entry{name: "./model_specs/kokoro.json", body: "{}", mode: 0o644},
		)), out, false))
		_, err := os.Stat(filepath.Join(out, "model_specs", "kokoro.json"))
		assert.NoError(t, err)
		_, err = os.Stat(filepath.Join(out, "audiocpp_server"))
		assert.NoError(t, err)
	})

	for name, entries := range map[string][]zipEntry{
		"a name that leads out": {{name: "../evil", body: "x", mode: 0o644}},
		"an absolute name":      {{name: "/etc/evil", body: "x", mode: 0o644}},
		"a link that leads out": {{name: "lib", body: "../../evil", mode: fs.ModeSymlink | 0o777}},
		"an absolute link":      {{name: "lib", body: "/etc/passwd", mode: fs.ModeSymlink | 0o777}},
		"a device":              {{name: "dev", mode: fs.ModeDevice | 0o644}},
	} {
		t.Run("a zip with "+name, func(t *testing.T) {
			parent := t.TempDir()
			file := filepath.Join(parent, "a.zip")
			require.NoError(t, os.WriteFile(file, zipOf(t, entries...), 0o644))
			dir := filepath.Join(parent, "out")
			require.NoError(t, os.Mkdir(dir, 0o755))
			assert.Error(t, unpackFile(file, dir, false))
			around, _ := os.ReadDir(parent)
			assert.Len(t, around, 2)
		})
	}
}

// sdBuild fills a release the way stable-diffusion.cpp does: a flat zip per
// system, with sd-server at the top.
func (g *github) sdBuild(t *testing.T, tag, server string) {
	t.Helper()
	commit := tag[strings.LastIndex(tag, "-")+1:]
	archive := zipOf(t,
		zipEntry{name: "sd-server", body: server, mode: 0o755},
		zipEntry{name: "libggml-vulkan.so", body: "lib", mode: 0o755},
	)
	files := map[string][]byte{}
	for _, middle := range []string{"Linux-Ubuntu-24.04-x86_64-vulkan", "Linux-Ubuntu-24.04-x86_64", "Darwin-macOS-26.7.3-arm64"} {
		files["sd-master-"+commit+"-bin-"+middle+".zip"] = archive
	}
	g.files[tag] = files
	g.order = append([]string{tag}, g.order...)
}

func (g *github) projectManager(t *testing.T, p *Project) *Manager {
	t.Helper()
	m, err := New(t.TempDir(), &Releases{Project: p, API: g.URL + "/api", HTTP: g.Client(), Keep: time.Hour})
	require.NoError(t, err)
	t.Cleanup(m.Close)
	m.goos, m.goarch = "linux", "amd64"
	return m
}

func TestEngines_InstallImageServer(t *testing.T) {
	needsShell(t)
	ctx := context.Background()
	g := newGitHub(t)
	g.sdBuild(t, "master-1246-aaaaaaa", "#!/bin/sh\nprintf 'Vulkan0\\tTest GPU\\nCPU\\tTest CPU\\n'\n")
	g.sdBuild(t, "master-1247-bb5af6a", "#!/bin/sh\nprintf 'CPU\\tTest CPU\\n'\n")
	m := g.projectManager(t, StableDiffusionCpp)

	stable, err := m.Stable(ctx)
	require.NoError(t, err)
	assert.Equal(t, "master-1247-bb5af6a", stable.Build)
	assert.Equal(t, []string{"vulkan", "cpu"}, keys(stable.Variants))

	_, err = m.Install(ctx, "vulkan", "b100")
	assert.ErrorIs(t, err, ErrInvalid, "a llama.cpp build")

	_, err = m.Install(ctx, "vulkan", "master-1247-bb5af6a")
	require.NoError(t, err)
	job := finish(t, m)
	assert.Equal(t, StateFailed, job.State, "this build finds no GPU")

	_, err = m.Install(ctx, "vulkan", "master-1246-aaaaaaa")
	require.NoError(t, err)
	job = finish(t, m)
	require.Equal(t, StateDone, job.State, job.Error)
	list := m.List()
	require.Len(t, list, 1)
	assert.Equal(t, filepath.Join(m.Dir(), "stable-diffusion.cpp", "vulkan", "current", "sd-server"), list[0].Server)
	assert.Equal(t, []string{"Test GPU"}, list[0].Builds[0].Devices)
	_, err = os.Stat(filepath.Join(m.Dir(), "stable-diffusion.cpp", "vulkan", "master-1246-aaaaaaa", "libggml-vulkan.so"))
	assert.NoError(t, err)
}

func TestEngines_AudioStableIsAVersion(t *testing.T) {
	g := newGitHub(t)
	for _, tag := range []string{"v0.9.7", "v0.9.8", "v0.9.8-mr3-acemusic"} {
		files := map[string][]byte{}
		for _, middle := range []string{"ubuntu-x64-vulkan", "ubuntu-x64-cpu", "macos-arm64-metal", "macos-x64-cpu"} {
			files["audio-"+tag+"-bin-"+middle+".tar.gz"] = []byte("x")
		}
		g.files[tag] = files
		g.order = append([]string{tag}, g.order...)
	}
	m := g.projectManager(t, AudioCpp)
	stable, err := m.Stable(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "v0.9.8", stable.Build)
	assert.Equal(t, "v0.9.8", stable.Version)
	newest, err := m.Newest(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "v0.9.8-mr3-acemusic", newest.Build)
	assert.Equal(t, []string{"vulkan", "cpu"}, keys(newest.Variants))
}
