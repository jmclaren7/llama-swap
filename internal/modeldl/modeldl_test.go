package modeldl

import (
	"bytes"
	"context"
	"crypto/sha1"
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
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testCommit = "0123456789abcdef0123456789abcdef01234567"

// fakeHub serves one repo the way huggingface.co does: a JSON file list, and
// file bytes with range support.
type fakeHub struct {
	t     *testing.T
	repo  string
	files map[string][]byte
	// lfs lists the files published with a sha256; the rest only have a
	// git blob id.
	lfs map[string]bool
	// wrongSum publishes a checksum that does not match the bytes.
	wrongSum map[string]bool
	token    string

	mu sync.Mutex
	// ranges records the Range header of every file request.
	ranges []string
	// dropAfter cuts the connection after this many bytes, once per entry.
	dropAfter []int
	// ignoreRange answers a range request with the whole file.
	ignoreRange bool
	// unavailable answers every file request with a 503.
	unavailable bool
	// hold blocks file bodies after the first chunk until it is closed.
	hold chan struct{}
	// started is closed when the first file body has begun.
	started chan struct{}
	once    sync.Once
}

func newFakeHub(t *testing.T, files map[string][]byte) (*fakeHub, *Hub) {
	t.Helper()
	fh := &fakeHub{t: t, repo: "acme/models", files: files, lfs: map[string]bool{}, wrongSum: map[string]bool{}, started: make(chan struct{})}
	for name := range files {
		fh.lfs[name] = true
	}
	srv := httptest.NewServer(fh)
	t.Cleanup(srv.Close)
	hub := &Hub{BaseURL: srv.URL, Client: srv.Client(), Token: func() string { return fh.token }}
	return fh, hub
}

func (fh *fakeHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if fh.token != "" && r.Header.Get("Authorization") != "Bearer "+fh.token {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	api := "/api/models/" + fh.repo
	resolve := "/" + fh.repo + "/resolve/" + testCommit + "/"
	switch {
	case r.URL.Path == api || strings.HasPrefix(r.URL.Path, api+"/revision/"):
		fh.serveListing(w)
	case strings.HasPrefix(r.URL.Path, resolve):
		fh.serveFile(w, r, strings.TrimPrefix(r.URL.Path, resolve))
	default:
		http.NotFound(w, r)
	}
}

func (fh *fakeHub) serveListing(w http.ResponseWriter) {
	type lfs struct {
		SHA256 string `json:"sha256"`
		Size   int    `json:"size"`
	}
	type sibling struct {
		Name   string `json:"rfilename"`
		Size   int    `json:"size"`
		BlobID string `json:"blobId"`
		LFS    *lfs   `json:"lfs,omitempty"`
	}
	body := struct {
		ID       string    `json:"id"`
		SHA      string    `json:"sha"`
		Gated    any       `json:"gated"`
		Siblings []sibling `json:"siblings"`
	}{ID: fh.repo, SHA: testCommit, Gated: false}
	for name, data := range fh.files {
		s := sibling{Name: name, Size: len(data), BlobID: gitBlobID(data)}
		if fh.lfs[name] {
			sum := sha256.Sum256(data)
			if fh.wrongSum[name] {
				sum = sha256.Sum256([]byte("something else"))
			}
			s.LFS = &lfs{SHA256: hex.EncodeToString(sum[:]), Size: len(data)}
		} else if fh.wrongSum[name] {
			s.BlobID = gitBlobID([]byte("something else"))
		}
		body.Siblings = append(body.Siblings, s)
	}
	json.NewEncoder(w).Encode(body)
}

func gitBlobID(data []byte) string {
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", len(data))
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}

func (fh *fakeHub) serveFile(w http.ResponseWriter, r *http.Request, name string) {
	data, ok := fh.files[name]
	if !ok {
		http.NotFound(w, r)
		return
	}
	fh.mu.Lock()
	fh.ranges = append(fh.ranges, r.Header.Get("Range"))
	drop := -1
	if len(fh.dropAfter) > 0 {
		drop, fh.dropAfter = fh.dropAfter[0], fh.dropAfter[1:]
	}
	ignoreRange, hold, unavailable := fh.ignoreRange, fh.hold, fh.unavailable
	fh.mu.Unlock()
	if unavailable {
		http.Error(w, "try later", http.StatusServiceUnavailable)
		return
	}

	start := 0
	if rng := r.Header.Get("Range"); rng != "" && !ignoreRange {
		fmt.Sscanf(rng, "bytes=%d-", &start)
		if start >= len(data) {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(data)-1, len(data)))
		w.Header().Set("Content-Length", fmt.Sprint(len(data)-start))
		w.WriteHeader(http.StatusPartialContent)
	} else {
		w.Header().Set("Content-Length", fmt.Sprint(len(data)))
	}
	body := data[start:]

	if drop >= 0 && drop < len(body) {
		w.Write(body[:drop])
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}
	if hold != nil {
		half := len(body) / 2
		w.Write(body[:half])
		w.(http.Flusher).Flush()
		fh.once.Do(func() { close(fh.started) })
		select {
		case <-hold:
		case <-r.Context().Done():
			return
		}
		w.Write(body[half:])
		return
	}
	w.Write(body)
}

func (fh *fakeHub) seenRanges() []string {
	fh.mu.Lock()
	defer fh.mu.Unlock()
	return append([]string(nil), fh.ranges...)
}

func testData(n int, seed byte) []byte {
	data := make([]byte, n)
	for i := range data {
		data[i] = byte(i*7) ^ seed
	}
	return data
}

func newTestManager(t *testing.T, hub *Hub) *Manager {
	t.Helper()
	m, err := New(t.TempDir(), hub)
	require.NoError(t, err)
	m.retryWait = time.Millisecond
	m.freeBytes = func(string) (uint64, bool) { return 1 << 40, true }
	t.Cleanup(m.Close)
	return m
}

func waitFor(t *testing.T, m *Manager, id string, want State) Job {
	t.Helper()
	var got Job
	require.Eventually(t, func() bool {
		for _, j := range m.Jobs() {
			if j.ID == id {
				got = j
				return j.State == want
			}
		}
		return false
	}, 5*time.Second, 5*time.Millisecond, "job %s never reached %s (last: %+v)", id, want, got)
	return got
}

func TestModelDL_ParseSpec(t *testing.T) {
	tests := []struct {
		in   string
		want Spec
	}{
		{"unsloth/Qwen3-0.6B-GGUF", Spec{Repo: "unsloth/Qwen3-0.6B-GGUF"}},
		{"  unsloth/Qwen3-0.6B-GGUF:Q4_K_M ", Spec{Repo: "unsloth/Qwen3-0.6B-GGUF", Quant: "Q4_K_M"}},
		{"https://huggingface.co/unsloth/Qwen3-0.6B-GGUF", Spec{Repo: "unsloth/Qwen3-0.6B-GGUF"}},
		{"https://huggingface.co/unsloth/Qwen3-0.6B-GGUF/tree/main", Spec{Repo: "unsloth/Qwen3-0.6B-GGUF"}},
		{"hf.co/unsloth/Qwen3-0.6B-GGUF/", Spec{Repo: "unsloth/Qwen3-0.6B-GGUF"}},
		{
			"https://huggingface.co/acme/models/blob/main/sub/model-Q8_0.gguf?download=true",
			Spec{Repo: "acme/models", File: "sub/model-Q8_0.gguf"},
		},
		{"https://huggingface.co/acme/models/resolve/abc123/model.gguf", Spec{Repo: "acme/models", File: "model.gguf"}},
	}
	for _, tt := range tests {
		got, err := ParseSpec(tt.in)
		require.NoError(t, err, tt.in)
		assert.Equal(t, tt.want, got, tt.in)
	}

	for _, bad := range []string{"", "justaname", "a/b/c", "https://example.com/a/b/../../etc", "owner/re po"} {
		_, err := ParseSpec(bad)
		assert.ErrorIs(t, err, ErrInvalid, bad)
	}
}

func TestModelDL_GroupFiles(t *testing.T) {
	files := []RepoFile{
		{Path: ".gitattributes", Size: 1},
		{Path: "README.md", Size: 10},
		{Path: "model-Q8_0.gguf", Size: 800},
		{Path: "model-UD-Q4_K_XL.gguf", Size: 400},
		{Path: "big/model-BF16-00001-of-00002.gguf", Size: 1000},
		{Path: "big/model-BF16-00002-of-00002.gguf", Size: 600},
		{Path: "broken-Q2_K-00001-of-00003.gguf", Size: 5},
		{Path: "broken-Q2_K-00003-of-00003.gguf", Size: 5},
		{Path: "mmproj-F16.gguf", Size: 90},
		{Path: "model.imatrix.gguf", Size: 3},
		{Path: "MTP/mtp-model-Q8_0.gguf", Size: 20},
	}
	got := groupFiles(files)

	want := []Group{
		{Name: "model-UD-Q4_K_XL.gguf", Kind: KindModel, Quant: "UD-Q4_K_XL", Size: 400, Files: []string{"model-UD-Q4_K_XL.gguf"}},
		{Name: "model-Q8_0.gguf", Kind: KindModel, Quant: "Q8_0", Size: 800, Files: []string{"model-Q8_0.gguf"}},
		{
			Name: "big/model-BF16.gguf", Kind: KindModel, Quant: "BF16", Size: 1600,
			Files: []string{"big/model-BF16-00001-of-00002.gguf", "big/model-BF16-00002-of-00002.gguf"},
		},
		{Name: "mmproj-F16.gguf", Kind: KindProjector, Quant: "F16", Size: 90, Files: []string{"mmproj-F16.gguf"}},
		{Name: "MTP/mtp-model-Q8_0.gguf", Kind: KindOther, Size: 20, Files: []string{"MTP/mtp-model-Q8_0.gguf"}},
		{Name: "README.md", Kind: KindOther, Size: 10, Files: []string{"README.md"}},
		{Name: "model.imatrix.gguf", Kind: KindOther, Size: 3, Files: []string{"model.imatrix.gguf"}},
	}
	assert.Equal(t, want, got)

	assert.Equal(t, "big/model-BF16-00001-of-00002.gguf", FirstPart("big/model-BF16-00002-of-00002.gguf"))
	assert.Equal(t, "model-Q8_0.gguf", FirstPart("model-Q8_0.gguf"))
}

func TestModelDL_HubRepo(t *testing.T) {
	fh, hub := newFakeHub(t, map[string][]byte{"a.gguf": testData(10, 1), "notes.txt": testData(4, 2)})
	fh.lfs["notes.txt"] = false

	repo, err := hub.Repo(context.Background(), "acme/models", "")
	require.NoError(t, err)
	assert.Equal(t, testCommit, repo.Commit)
	assert.False(t, repo.Gated)
	model, ok := repo.file("a.gguf")
	require.True(t, ok)
	assert.EqualValues(t, 10, model.Size)
	assert.Len(t, model.SHA256, 64)
	notes, ok := repo.file("notes.txt")
	require.True(t, ok)
	assert.Empty(t, notes.SHA256)
	assert.Equal(t, gitBlobID(testData(4, 2)), notes.BlobID)

	_, err = hub.Repo(context.Background(), "acme/missing", "")
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = hub.Repo(context.Background(), "not a repo", "")
	assert.ErrorIs(t, err, ErrInvalid)

	t.Run("a token is sent, and its absence is an access error", func(t *testing.T) {
		fh.token = "hf_secret"
		_, err := hub.Repo(context.Background(), "acme/models", "main")
		require.NoError(t, err)

		hub.Token = nil
		_, err = hub.Repo(context.Background(), "acme/models", "")
		require.ErrorIs(t, err, ErrAccess)
		assert.Contains(t, err.Error(), "HF_TOKEN")
		assert.NotContains(t, err.Error(), "hf_secret")
	})

	t.Run("a hub that is down is unreachable", func(t *testing.T) {
		down := &Hub{BaseURL: "http://127.0.0.1:1", Client: http.DefaultClient}
		_, err := down.Repo(context.Background(), "acme/models", "")
		assert.ErrorIs(t, err, ErrUnreachable)
	})
}

func TestModelDL_DefaultToken(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HF_HOME", home)
	t.Setenv("HF_TOKEN", "")
	assert.Empty(t, DefaultToken())

	require.NoError(t, os.WriteFile(filepath.Join(home, "token"), []byte("hf_fromfile\n"), 0o600))
	assert.Equal(t, "hf_fromfile", DefaultToken())

	t.Setenv("HF_TOKEN", " hf_fromenv ")
	assert.Equal(t, "hf_fromenv", DefaultToken())
}

func TestModelDL_Download(t *testing.T) {
	part1, part2 := testData(3<<20, 1), testData(1<<20, 2)
	_, hub := newFakeHub(t, map[string][]byte{
		"q8/model-Q8_0-00001-of-00002.gguf": part1,
		"q8/model-Q8_0-00002-of-00002.gguf": part2,
	})
	m := newTestManager(t, hub)

	listing, err := m.Lookup(context.Background(), "acme/models:q8_0")
	require.NoError(t, err)
	require.Len(t, listing.Groups, 1)
	assert.Equal(t, "Q8_0", listing.Groups[0].Quant, "the quant in a spec matches without regard to case")

	job, err := m.Start(context.Background(), StartRequest{Repo: "acme/models", Files: listing.Groups[0].Files, Subdir: "vision/qwen"})
	require.NoError(t, err)
	assert.Equal(t, "model-Q8_0", job.Name)
	assert.Equal(t, StateQueued, job.State)

	done := waitFor(t, m, job.ID, StateDone)
	assert.EqualValues(t, 4<<20, done.BytesTotal)
	assert.EqualValues(t, 4<<20, done.BytesDone)
	assert.Equal(t, "vision/qwen/model-Q8_0-00001-of-00002.gguf", done.Files[0].Dest)
	assert.NotNil(t, done.Finished)

	got, err := os.ReadFile(filepath.Join(m.Dir(), "vision", "qwen", "model-Q8_0-00002-of-00002.gguf"))
	require.NoError(t, err)
	assert.True(t, bytes.Equal(part2, got))

	files, err := m.Files()
	require.NoError(t, err)
	require.Len(t, files, 2)
	assert.Equal(t, "vision/qwen/model-Q8_0-00001-of-00002.gguf", files[0].Path)
	assert.False(t, files[0].Partial)

	_, err = m.Start(context.Background(), StartRequest{Repo: "acme/models", Files: listing.Groups[0].Files, Subdir: "vision/qwen"})
	require.ErrorIs(t, err, ErrConflict)
	assert.Contains(t, err.Error(), "already downloaded")
}

func TestModelDL_ResumesPartialFile(t *testing.T) {
	data := testData(2<<20, 3)
	fh, hub := newFakeHub(t, map[string][]byte{"model.gguf": data})
	m := newTestManager(t, hub)

	require.NoError(t, os.WriteFile(filepath.Join(m.Dir(), "model.gguf.part"), data[:700_000], 0o644))

	job, err := m.Start(context.Background(), StartRequest{Repo: "acme/models", Files: []string{"model.gguf"}})
	require.NoError(t, err)
	waitFor(t, m, job.ID, StateDone)

	assert.Equal(t, []string{"bytes=700000-"}, fh.seenRanges())
	got, err := os.ReadFile(filepath.Join(m.Dir(), "model.gguf"))
	require.NoError(t, err)
	assert.True(t, bytes.Equal(data, got))
	assert.NoFileExists(t, filepath.Join(m.Dir(), "model.gguf.part"))
}

func TestModelDL_ResumeOfCorruptPartialFileFails(t *testing.T) {
	data := testData(1<<20, 4)
	_, hub := newFakeHub(t, map[string][]byte{"model.gguf": data})
	m := newTestManager(t, hub)

	require.NoError(t, os.WriteFile(filepath.Join(m.Dir(), "model.gguf.part"), testData(300_000, 9), 0o644))

	var logMu sync.Mutex
	var logged []string
	m.Logf = func(format string, args ...any) {
		logMu.Lock()
		defer logMu.Unlock()
		logged = append(logged, fmt.Sprintf(format, args...))
	}

	job, err := m.Start(context.Background(), StartRequest{Repo: "acme/models", Files: []string{"model.gguf"}})
	require.NoError(t, err)
	failed := waitFor(t, m, job.ID, StateFailed)

	assert.Contains(t, failed.Error, "checksum")
	assert.NoFileExists(t, filepath.Join(m.Dir(), "model.gguf"))
	assert.NoFileExists(t, filepath.Join(m.Dir(), "model.gguf.part"), "a bad partial file must not be resumed again")
	require.Eventually(t, func() bool {
		logMu.Lock()
		defer logMu.Unlock()
		return len(logged) == 1 && strings.HasPrefix(logged[0], "downloads: model failed: ")
	}, time.Second, 5*time.Millisecond)
}

func TestModelDL_RetriesDroppedConnection(t *testing.T) {
	data := testData(2<<20, 5)
	fh, hub := newFakeHub(t, map[string][]byte{"model.gguf": data})
	fh.dropAfter = []int{500_000, 0, 100_000}
	m := newTestManager(t, hub)

	job, err := m.Start(context.Background(), StartRequest{Repo: "acme/models", Files: []string{"model.gguf"}})
	require.NoError(t, err)
	waitFor(t, m, job.ID, StateDone)

	ranges := fh.seenRanges()
	require.Len(t, ranges, 4)
	assert.Empty(t, ranges[0])
	for _, r := range ranges[1:] {
		assert.True(t, strings.HasPrefix(r, "bytes="), "a retry continues instead of starting over: %q", r)
	}
	got, err := os.ReadFile(filepath.Join(m.Dir(), "model.gguf"))
	require.NoError(t, err)
	assert.True(t, bytes.Equal(data, got))
}

func TestModelDL_GivesUpWithoutProgress(t *testing.T) {
	fh, hub := newFakeHub(t, map[string][]byte{"model.gguf": testData(1000, 6)})
	fh.unavailable = true
	m := newTestManager(t, hub)
	job, err := m.Start(context.Background(), StartRequest{Repo: "acme/models", Files: []string{"model.gguf"}})
	require.NoError(t, err)

	failed := waitFor(t, m, job.ID, StateFailed)
	assert.Contains(t, failed.Error, "gave up after 5 tries")
	assert.Contains(t, failed.Error, "HTTP 503")
	assert.Len(t, fh.seenRanges(), 5)
}

func TestModelDL_RestartsWhenRangeIsIgnored(t *testing.T) {
	data := testData(1<<20, 7)
	fh, hub := newFakeHub(t, map[string][]byte{"model.gguf": data})
	fh.ignoreRange = true
	m := newTestManager(t, hub)
	require.NoError(t, os.WriteFile(filepath.Join(m.Dir(), "model.gguf.part"), data[:1000], 0o644))

	job, err := m.Start(context.Background(), StartRequest{Repo: "acme/models", Files: []string{"model.gguf"}})
	require.NoError(t, err)
	waitFor(t, m, job.ID, StateDone)

	assert.Equal(t, []string{"bytes=1000-", ""}, fh.seenRanges())
	got, err := os.ReadFile(filepath.Join(m.Dir(), "model.gguf"))
	require.NoError(t, err)
	assert.True(t, bytes.Equal(data, got))
}

func TestModelDL_ChecksumMismatch(t *testing.T) {
	for _, lfs := range []bool{true, false} {
		t.Run(fmt.Sprintf("lfs=%t", lfs), func(t *testing.T) {
			fh, hub := newFakeHub(t, map[string][]byte{"model.gguf": testData(5000, 8)})
			fh.lfs["model.gguf"] = lfs
			fh.wrongSum["model.gguf"] = true
			m := newTestManager(t, hub)

			job, err := m.Start(context.Background(), StartRequest{Repo: "acme/models", Files: []string{"model.gguf"}})
			require.NoError(t, err)
			failed := waitFor(t, m, job.ID, StateFailed)

			assert.Contains(t, failed.Error, "checksum")
			assert.NoFileExists(t, filepath.Join(m.Dir(), "model.gguf"))
			assert.NoFileExists(t, filepath.Join(m.Dir(), "model.gguf.part"))
		})
	}
}

func TestModelDL_GitBlobChecksum(t *testing.T) {
	data := []byte("a small file that is not in LFS\n")
	fh, hub := newFakeHub(t, map[string][]byte{"config.json": data})
	fh.lfs["config.json"] = false
	m := newTestManager(t, hub)

	job, err := m.Start(context.Background(), StartRequest{Repo: "acme/models", Files: []string{"config.json"}})
	require.NoError(t, err)
	waitFor(t, m, job.ID, StateDone)
	got, err := os.ReadFile(filepath.Join(m.Dir(), "config.json"))
	require.NoError(t, err)
	assert.Equal(t, data, got)
}

func TestModelDL_StartRefusals(t *testing.T) {
	_, hub := newFakeHub(t, map[string][]byte{
		"model.gguf":      testData(1000, 1),
		"a/mmproj.gguf":   testData(10, 2),
		"b/mmproj.gguf":   testData(10, 3),
		".hidden":         testData(10, 4),
		"other.gguf.part": testData(10, 5),
	})
	m := newTestManager(t, hub)
	ctx := context.Background()
	start := func(req StartRequest) error {
		_, err := m.Start(ctx, req)
		return err
	}

	assert.ErrorIs(t, start(StartRequest{Repo: "acme/models"}), ErrInvalid)
	assert.ErrorIs(t, start(StartRequest{Repo: "acme/models", Files: []string{"nope.gguf"}}), ErrNotFound)
	assert.ErrorIs(t, start(StartRequest{Repo: "acme/missing", Files: []string{"model.gguf"}}), ErrNotFound)
	assert.ErrorIs(t, start(StartRequest{Repo: "acme/models", Files: []string{".hidden"}}), ErrInvalid)
	assert.ErrorIs(t, start(StartRequest{Repo: "acme/models", Files: []string{"other.gguf.part"}}), ErrInvalid)
	assert.ErrorIs(t, start(StartRequest{Repo: "acme/models", Files: []string{"a/mmproj.gguf", "b/mmproj.gguf"}}), ErrInvalid)
	for _, subdir := range []string{"../outside", "/etc", "a/../../b", ".cache", "ok/.hidden"} {
		assert.ErrorIs(t, start(StartRequest{Repo: "acme/models", Files: []string{"model.gguf"}, Subdir: subdir}), ErrInvalid, subdir)
	}

	require.NoError(t, os.WriteFile(filepath.Join(m.Dir(), "model.gguf"), []byte("another file"), 0o644))
	err := start(StartRequest{Repo: "acme/models", Files: []string{"model.gguf"}})
	require.ErrorIs(t, err, ErrConflict)
	assert.Contains(t, err.Error(), "different file")
	require.NoError(t, os.Remove(filepath.Join(m.Dir(), "model.gguf")))

	m.freeBytes = func(string) (uint64, bool) { return 500, true }
	err = start(StartRequest{Repo: "acme/models", Files: []string{"model.gguf"}})
	require.ErrorIs(t, err, ErrNoSpace)

	m.freeBytes = func(string) (uint64, bool) { return 0, false }
	assert.NoError(t, start(StartRequest{Repo: "acme/models", Files: []string{"model.gguf"}}), "an unknown amount of free space does not block a download")

	entries, err := os.ReadDir(filepath.Dir(m.Dir()))
	require.NoError(t, err)
	assert.Len(t, entries, 1, "nothing may be written outside the models directory")
}

func TestModelDL_CancelKeepsPartialFile(t *testing.T) {
	data := testData(1<<20, 9)
	fh, hub := newFakeHub(t, map[string][]byte{"model.gguf": data, "second.gguf": testData(100, 1)})
	fh.hold = make(chan struct{})
	t.Cleanup(func() { close(fh.hold) })
	m := newTestManager(t, hub)
	ctx := context.Background()

	first, err := m.Start(ctx, StartRequest{Repo: "acme/models", Files: []string{"model.gguf"}})
	require.NoError(t, err)
	second, err := m.Start(ctx, StartRequest{Repo: "acme/models", Files: []string{"second.gguf"}})
	require.NoError(t, err)
	<-fh.started

	_, err = m.Start(ctx, StartRequest{Repo: "acme/models", Files: []string{"model.gguf"}})
	require.ErrorIs(t, err, ErrConflict)
	assert.Contains(t, err.Error(), "already being downloaded")
	assert.ErrorIs(t, m.DeleteFile("model.gguf.part"), ErrConflict)

	files, err := m.Files()
	require.NoError(t, err)
	require.Len(t, files, 1)
	assert.Equal(t, LocalFile{Path: "model.gguf.part", Size: files[0].Size, Modified: files[0].Modified, Partial: true, Busy: true}, files[0])

	require.NoError(t, m.Remove(second.ID))
	assert.Equal(t, StateCancelled, waitFor(t, m, second.ID, StateCancelled).State, "a queued job is cancelled without running")

	require.NoError(t, m.Remove(first.ID))
	waitFor(t, m, first.ID, StateCancelled)
	info, err := os.Stat(filepath.Join(m.Dir(), "model.gguf.part"))
	require.NoError(t, err, "a cancelled download keeps what it has")
	assert.Positive(t, info.Size())
	assert.NoFileExists(t, filepath.Join(m.Dir(), "model.gguf"))

	retry, err := m.Start(ctx, StartRequest{Repo: "acme/models", Files: []string{"model.gguf"}})
	require.NoError(t, err)
	var ids []string
	for _, j := range m.Jobs() {
		ids = append(ids, j.ID)
	}
	assert.Equal(t, []string{second.ID, retry.ID}, ids, "a new try replaces the cancelled one in the list")
	assert.ErrorIs(t, m.Remove(first.ID), ErrNotFound)

	require.NoError(t, m.Remove(retry.ID))
	waitFor(t, m, retry.ID, StateCancelled)
	require.NoError(t, m.Remove(retry.ID))
	require.NoError(t, m.Remove(second.ID))
	assert.Empty(t, m.Jobs())
	assert.NoError(t, m.DeleteFile("model.gguf.part"))
}

func TestModelDL_FilesAndDelete(t *testing.T) {
	_, hub := newFakeHub(t, nil)
	m := newTestManager(t, hub)
	dir := m.Dir()

	outside := filepath.Join(t.TempDir(), "blob")
	require.NoError(t, os.WriteFile(outside, testData(50, 1), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "sub"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, ".cache"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "b.gguf"), testData(20, 1), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "sub", "a.gguf.part"), testData(7, 1), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".cache", "x"), testData(7, 1), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".hidden"), testData(7, 1), 0o644))
	linked := runtime.GOOS != "windows"
	if linked {
		require.NoError(t, os.Symlink(outside, filepath.Join(dir, "linked.gguf")))
		require.NoError(t, os.Symlink(filepath.Join(dir, "gone"), filepath.Join(dir, "dangling.gguf")))
	}

	files, err := m.Files()
	require.NoError(t, err)
	var names []string
	byName := map[string]LocalFile{}
	for _, f := range files {
		names = append(names, f.Path)
		byName[f.Path] = f
	}
	want := []string{"b.gguf", "sub/a.gguf.part"}
	if linked {
		want = []string{"b.gguf", "dangling.gguf", "linked.gguf", "sub/a.gguf.part"}
		assert.True(t, byName["linked.gguf"].Link)
		assert.EqualValues(t, 50, byName["linked.gguf"].Size, "a link reports the size of what it points at")
		assert.True(t, byName["dangling.gguf"].Link)
	}
	assert.Equal(t, want, names)
	assert.EqualValues(t, 20, byName["b.gguf"].Size)
	assert.True(t, byName["sub/a.gguf.part"].Partial)

	for _, bad := range []string{"", "../" + filepath.Base(filepath.Dir(outside)) + "/blob", "/etc/passwd", ".hidden", ".cache/x", "sub"} {
		assert.ErrorIs(t, m.DeleteFile(bad), ErrInvalid, bad)
	}
	assert.ErrorIs(t, m.DeleteFile("missing.gguf"), ErrNotFound)

	require.NoError(t, m.DeleteFile("sub/a.gguf.part"))
	assert.NoFileExists(t, filepath.Join(dir, "sub", "a.gguf.part"))
	if linked {
		require.NoError(t, m.DeleteFile("linked.gguf"))
		assert.FileExists(t, outside, "deleting a link leaves its target")
		require.NoError(t, m.DeleteFile("dangling.gguf"))
	}
	assert.FileExists(t, filepath.Join(dir, ".hidden"))
}

func TestModelDL_ParseContentRange(t *testing.T) {
	start, total, ok := parseContentRange("bytes 100-199/1000")
	assert.True(t, ok)
	assert.EqualValues(t, 100, start)
	assert.EqualValues(t, 1000, total)

	_, total, ok = parseContentRange("bytes 0-9/*")
	assert.True(t, ok)
	assert.EqualValues(t, -1, total)

	for _, bad := range []string{"", "items 0-1/2", "bytes 5/10", "bytes a-b/c", "bytes 0-1"} {
		_, _, ok := parseContentRange(bad)
		assert.False(t, ok, bad)
	}
}

func TestModelDL_NewRejectsBadDirectory(t *testing.T) {
	_, err := New(filepath.Join(t.TempDir(), "missing"), NewHub())
	assert.Error(t, err)

	file := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(file, nil, 0o644))
	_, err = New(file, NewHub())
	assert.ErrorContains(t, err, "not a directory")
}
