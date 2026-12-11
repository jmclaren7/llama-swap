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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const aliasTestConfig = `models:
  org/big:
    cmd: /bin/true --port ${PORT}
    aliases:
      - large
  small:
    cmd: /bin/true --port ${PORT}
`

func aliasTestServer(t *testing.T, edit bool) (*Server, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(aliasTestConfig), 0o644))
	cfg, err := config.LoadConfigSources(path, "")
	require.NoError(t, err)

	s := newTestServerWithConfig(cfg, newStubRouter([]string{"org/big", "small"}, "ok"), newStubRouter(nil, ""))
	t.Cleanup(func() { s.store.Close() })
	if edit {
		s.SetConfigEditor(&configedit.Editor{ConfigPath: path, Watching: true})
	}
	return s, path
}

func aliasRequest(s *Server, method, path, body string) (*httptest.ResponseRecorder, apiModelAliases) {
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
	var got apiModelAliases
	json.Unmarshal(w.Body.Bytes(), &got)
	return w, got
}

func TestServer_AliasAPI(t *testing.T) {
	s, path := aliasTestServer(t, true)

	w, got := aliasRequest(s, http.MethodGet, "/api/aliases/org/big", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, apiModelAliases{Model: "org/big", Aliases: []string{"large"}, Source: path, Editable: true}, got)

	w, got = aliasRequest(s, http.MethodPut, "/api/aliases/small", `{"aliases":["tiny"]}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, []string{"tiny"}, got.Aliases)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Contains(t, string(data), "  small:\n    aliases:\n      - \"tiny\"\n")

	tests := []struct {
		name   string
		path   string
		body   string
		status int
	}{
		{"alias of another model", "/api/aliases/small", `{"aliases":["tiny","large"]}`, http.StatusConflict},
		{"unknown model", "/api/aliases/missing", `{"aliases":["x"]}`, http.StatusNotFound},
		{"bad alias", "/api/aliases/small", `{"aliases":["two words"]}`, http.StatusBadRequest},
		{"no aliases field", "/api/aliases/small", `{}`, http.StatusBadRequest},
		{"unknown field", "/api/aliases/small", `{"aliases":[],"cmd":"rm"}`, http.StatusBadRequest},
		{"not JSON", "/api/aliases/small", `aliases`, http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before, err := os.ReadFile(path)
			require.NoError(t, err)
			w, _ := aliasRequest(s, http.MethodPut, tt.path, tt.body)
			assert.Equal(t, tt.status, w.Code, w.Body.String())
			after, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.Equal(t, string(before), string(after))
		})
	}

	w, got = aliasRequest(s, http.MethodPut, "/api/aliases/small", `{"aliases":["tiny","large"],"move":true}`)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.ElementsMatch(t, []string{"tiny", "large"}, got.Aliases)
	_, got = aliasRequest(s, http.MethodGet, "/api/aliases/org/big", "")
	assert.Empty(t, got.Aliases)
}

func TestServer_AliasAPI_ReadOnlyWithoutEditConfig(t *testing.T) {
	s, path := aliasTestServer(t, false)

	w, got := aliasRequest(s, http.MethodGet, "/api/aliases/org/big", "")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	assert.Equal(t, []string{"large"}, got.Aliases)
	assert.False(t, got.Editable)
	assert.Empty(t, got.Source)
	assert.Contains(t, got.Reason, "-edit-config")

	w, _ = aliasRequest(s, http.MethodPut, "/api/aliases/small", `{"aliases":["tiny"]}`)
	assert.Equal(t, http.StatusForbidden, w.Code)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, aliasTestConfig, string(data))

	w, _ = aliasRequest(s, http.MethodGet, "/api/aliases/missing", "")
	assert.Equal(t, http.StatusNotFound, w.Code)
}
