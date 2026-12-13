package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mostlygeek/llama-swap/internal/config"
	"github.com/mostlygeek/llama-swap/internal/modeldl"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newDownloadsHub serves one repo, acme/models, holding model.gguf.
func newDownloadsHub(t *testing.T, data []byte) *modeldl.Hub {
	t.Helper()
	sum := sha256.Sum256(data)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/models/acme/models", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"id": "acme/models", "sha": "abc123", "gated": "auto",
			"siblings": []map[string]any{{
				"rfilename": "model.gguf", "size": len(data),
				"lfs": map[string]any{"sha256": hex.EncodeToString(sum[:]), "size": len(data)},
			}},
		})
	})
	mux.HandleFunc("GET /acme/models/resolve/abc123/model.gguf", func(w http.ResponseWriter, r *http.Request) {
		w.Write(data)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &modeldl.Hub{BaseURL: srv.URL, Client: srv.Client()}
}

func TestServer_DownloadsAPI(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Config{Models: map[string]config.ModelConfig{
		"in-use": {Cmd: "llama-server -m " + filepath.Join(dir, "split-00001-of-00002.gguf") + " --port 9000"},
	}}
	s := newTestServerWithConfig(cfg, newStubRouter(nil, ""), newStubRouter(nil, ""))
	t.Cleanup(func() { s.store.Close() })

	do := func(method, target, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(method, target, strings.NewReader(body)))
		return w
	}
	status := func() apiDownloads {
		w := do(http.MethodGet, "/api/downloads", "")
		require.Equal(t, http.StatusOK, w.Code)
		var got apiDownloads
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
		return got
	}

	t.Run("off without a models directory", func(t *testing.T) {
		got := status()
		assert.False(t, got.Enabled)
		assert.Contains(t, got.Reason, "-models-dir")
		assert.Empty(t, got.Dir)
		assert.Equal(t, http.StatusForbidden, do(http.MethodGet, "/api/downloads/repo?repo=acme/models", "").Code)
		assert.Equal(t, http.StatusForbidden, do(http.MethodPost, "/api/downloads", `{"repo":"acme/models","files":["model.gguf"]}`).Code)
		assert.Equal(t, http.StatusForbidden, do(http.MethodDelete, "/api/downloads/jobs/1", "").Code)
		assert.Equal(t, http.StatusForbidden, do(http.MethodDelete, "/api/downloads/files/model.gguf", "").Code)
	})

	data := []byte(strings.Repeat("gguf bytes ", 1000))
	m, err := modeldl.New(dir, newDownloadsHub(t, data))
	require.NoError(t, err)
	t.Cleanup(m.Close)
	s.SetDownloads(m)

	t.Run("lists a repo", func(t *testing.T) {
		w := do(http.MethodGet, "/api/downloads/repo?repo=https://huggingface.co/acme/models", "")
		require.Equal(t, http.StatusOK, w.Code)
		var listing modeldl.Listing
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &listing))
		assert.Equal(t, "acme/models", listing.Repo)
		assert.True(t, listing.Gated)
		require.Len(t, listing.Groups, 1)
		assert.Equal(t, []string{"model.gguf"}, listing.Groups[0].Files)

		assert.Equal(t, http.StatusBadRequest, do(http.MethodGet, "/api/downloads/repo?repo=nonsense", "").Code)
		assert.Equal(t, http.StatusNotFound, do(http.MethodGet, "/api/downloads/repo?repo=acme/other", "").Code)
	})

	t.Run("downloads a file and shows it", func(t *testing.T) {
		assert.Equal(t, http.StatusBadRequest, do(http.MethodPost, "/api/downloads", `not json`).Code)
		assert.Equal(t, http.StatusBadRequest, do(http.MethodPost, "/api/downloads", `{"repo":"acme/models","files":["model.gguf"],"path":"/etc"}`).Code)
		assert.Equal(t, http.StatusNotFound, do(http.MethodPost, "/api/downloads", `{"repo":"acme/models","files":["missing.gguf"]}`).Code)

		w := do(http.MethodPost, "/api/downloads", `{"repo":"acme/models","files":["model.gguf"]}`)
		require.Equal(t, http.StatusAccepted, w.Code, w.Body.String())
		var job modeldl.Job
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &job))
		assert.Equal(t, "abc123", job.Commit)

		var got apiDownloads
		require.Eventually(t, func() bool {
			got = status()
			return len(got.Jobs) == 1 && got.Jobs[0].State == modeldl.StateDone
		}, 5*time.Second, 5*time.Millisecond)
		assert.True(t, got.Enabled)
		assert.Equal(t, dir, got.Dir)
		assert.False(t, got.HasToken)
		require.Len(t, got.Files, 1)
		assert.Equal(t, "model.gguf", got.Files[0].Path)
		assert.EqualValues(t, len(data), got.Files[0].Size)
		assert.Empty(t, got.Files[0].UsedBy)

		assert.Equal(t, http.StatusConflict, do(http.MethodPost, "/api/downloads", `{"repo":"acme/models","files":["model.gguf"]}`).Code)
		assert.Equal(t, http.StatusNoContent, do(http.MethodDelete, "/api/downloads/jobs/"+job.ID, "").Code)
		assert.Equal(t, http.StatusNotFound, do(http.MethodDelete, "/api/downloads/jobs/"+job.ID, "").Code)
		assert.Empty(t, status().Jobs)
	})

	t.Run("refuses to delete a file a model uses", func(t *testing.T) {
		for _, name := range []string{"split-00001-of-00002.gguf", "split-00002-of-00002.gguf"} {
			require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644))
		}
		used := map[string][]string{}
		for _, f := range status().Files {
			used[f.Path] = f.UsedBy
		}
		assert.Equal(t, map[string][]string{
			"model.gguf":                {},
			"split-00001-of-00002.gguf": {"in-use"},
			"split-00002-of-00002.gguf": {"in-use"},
		}, used)

		w := do(http.MethodDelete, "/api/downloads/files/split-00002-of-00002.gguf", "")
		assert.Equal(t, http.StatusConflict, w.Code)
		assert.Contains(t, w.Body.String(), "in-use")
		assert.FileExists(t, filepath.Join(dir, "split-00002-of-00002.gguf"))

		assert.Equal(t, http.StatusNoContent, do(http.MethodDelete, "/api/downloads/files/split-00002-of-00002.gguf?force=true", "").Code)
		assert.NoFileExists(t, filepath.Join(dir, "split-00002-of-00002.gguf"))

		assert.Equal(t, http.StatusNoContent, do(http.MethodDelete, "/api/downloads/files/model.gguf", "").Code)
		assert.Equal(t, http.StatusNotFound, do(http.MethodDelete, "/api/downloads/files/model.gguf", "").Code)
		assert.Equal(t, http.StatusBadRequest, do(http.MethodDelete, "/api/downloads/files/.hidden", "").Code)
	})
}
