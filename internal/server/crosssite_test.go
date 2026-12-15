package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mostlygeek/llama-swap/internal/auth/grant"
	"github.com/mostlygeek/llama-swap/internal/config"
	"github.com/mostlygeek/llama-swap/internal/configedit"
	"github.com/mostlygeek/llama-swap/internal/modeldl"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServer_CrossSiteOrigin(t *testing.T) {
	const host = "ai.example:8080"
	const browser = "Mozilla/5.0 (X11; Linux x86_64)"
	for name, tc := range map[string]struct {
		site, origin, referer string
		get, agent            string
		cross                 bool
	}{
		"curl sends none of the headers":        {},
		"the web UI":                            {site: "same-origin", origin: "http://ai.example:8080"},
		"the web UI over plain http":            {origin: "http://ai.example:8080"},
		"the host in another case":              {origin: "http://AI.example:8080"},
		"a typed address":                       {site: "none"},
		"another site":                          {site: "cross-site", origin: "https://evil.example", cross: true},
		"another site over plain http":          {origin: "https://evil.example", cross: true},
		"another port of the same host":         {site: "same-site", origin: "http://ai.example:3000", cross: true},
		"another port over plain http":          {origin: "http://ai.example:3000", cross: true},
		"a sandboxed frame":                     {origin: "null", cross: true},
		"an image on another site":              {site: "cross-site", cross: true},
		"an image, seen only by its referer":    {referer: "https://evil.example/page", cross: true},
		"a link from the web UI":                {referer: "http://ai.example:8080/ui/"},
		"an image that hides its referer":       {get: "/unload", agent: browser, cross: true},
		"an address typed on localhost":         {get: "/unload", agent: browser, site: "none"},
		"a script that reads /unload":           {get: "/unload", agent: "curl/8.5.0"},
		"a post without an origin":              {agent: browser},
		"fetch metadata wins over a fake match": {site: "cross-site", origin: "http://ai.example:8080", cross: true},
	} {
		t.Run(name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPost, "/api/models/unload", nil)
			if tc.get != "" {
				r = httptest.NewRequest(http.MethodGet, tc.get, nil)
			}
			r.Host = host
			for header, value := range map[string]string{"User-Agent": tc.agent, "Sec-Fetch-Site": tc.site, "Origin": tc.origin, "Referer": tc.referer} {
				if value != "" {
					r.Header.Set(header, value)
				}
			}
			_, cross := crossSiteOrigin(r)
			assert.Equal(t, tc.cross, cross)
		})
	}
}

// Every operator route that is not a plain GET has to refuse another site,
// so an endpoint added later is covered or fails here.
func TestServer_CrossSiteRefusedOnEveryRouteThatChangesSomething(t *testing.T) {
	s := newTestServer(newStubRouter(nil, ""), newStubRouter(nil, ""))
	t.Cleanup(func() { s.store.Close() })

	checked := 0
	for pattern, access := range s.routeAccess {
		method, path, hasMethod := strings.Cut(pattern, " ")
		if access != grant.Operator.Name() || !hasMethod || (method == http.MethodGet && path != "/unload") {
			continue
		}
		for _, part := range []string{"{model...}", "{path...}", "{id}", "{peer}", "{project}", "{variant}", "{build}"} {
			path = strings.ReplaceAll(path, part, "x")
		}
		require.NotContains(t, path, "{", "give this test a value for the wildcard in %s", pattern)

		r := httptest.NewRequest(method, path, strings.NewReader(`{}`))
		r.Header.Set("Origin", "https://evil.example")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		assert.Equal(t, http.StatusForbidden, w.Code, pattern)
		assert.Contains(t, w.Body.String(), "a page on another address", pattern)
		checked++
	}
	assert.Greater(t, checked, 15)
}

func TestServer_CrossSiteConfigAndFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(t.TempDir(), "config.yaml")
	file := filepath.Join(dir, "model.gguf")
	text := "models:\n  chat:\n    cmd: |\n      /bin/llama-server --port ${PORT}\n      -m " + file + "\n"

	key := ""
	start := func(t *testing.T, security string) func(method, target, origin, contentType, body string) int {
		require.NoError(t, os.WriteFile(path, []byte(text+security), 0o644))
		require.NoError(t, os.WriteFile(file, []byte("weights"), 0o644))
		cfg, err := config.LoadConfigSources(path, "")
		require.NoError(t, err)
		s := newTestServerWithConfig(cfg, newStubRouter([]string{"chat"}, "ok"), newStubRouter(nil, ""))
		t.Cleanup(func() { s.store.Close() })
		m, err := modeldl.New(dir, &modeldl.Hub{})
		require.NoError(t, err)
		t.Cleanup(m.Close)
		s.SetDownloads(m)
		s.SetConfigEditor(&configedit.Editor{ConfigPath: path, Watching: true})
		return func(method, target, origin, contentType, body string) int {
			r := httptest.NewRequest(method, target, strings.NewReader(body))
			r.Host = "ai.example:8080"
			if key != "" {
				r.Header.Set("Authorization", "Bearer "+key)
			}
			if origin != "" {
				r.Header.Set("Origin", origin)
			}
			r.Header.Set("Content-Type", contentType)
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			return w.Code
		}
	}
	const rename = `{"name":"renamed"}`

	t.Run("another site changes nothing", func(t *testing.T) {
		do := start(t, "")
		// text/plain needs no preflight, so only this check stops it.
		assert.Equal(t, http.StatusForbidden, do(http.MethodPost, "/api/config/models", "https://evil.example", "text/plain", `{"file":"model.gguf","from":"chat","id":"two"}`))
		assert.Equal(t, http.StatusForbidden, do(http.MethodPut, "/api/config/models/chat", "https://evil.example", "application/json", rename))
		assert.Equal(t, http.StatusForbidden, do(http.MethodDelete, "/api/downloads/files/model.gguf", "https://evil.example", "", ""))
		now, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, text, string(now))
		assert.FileExists(t, file)
	})

	t.Run("the web UI and scripts do", func(t *testing.T) {
		do := start(t, "")
		assert.Equal(t, http.StatusOK, do(http.MethodPut, "/api/config/models/chat?dry_run=true", "http://ai.example:8080", "application/json", rename))
		assert.Equal(t, http.StatusOK, do(http.MethodPut, "/api/config/models/chat?dry_run=true", "", "application/json", rename))
	})

	t.Run("a listed origin does, any origin does not", func(t *testing.T) {
		do := start(t, "security:\n  cors:\n    allowedOrigins: [\"https://Dash.example\"]\n")
		assert.Equal(t, http.StatusOK, do(http.MethodPut, "/api/config/models/chat?dry_run=true", "https://dash.example", "application/json", rename))
		assert.Equal(t, http.StatusForbidden, do(http.MethodPut, "/api/config/models/chat?dry_run=true", "https://evil.example", "application/json", rename))

		do = start(t, "security:\n  cors:\n    allowedOrigins: [\"*\"]\n")
		assert.Equal(t, http.StatusForbidden, do(http.MethodPut, "/api/config/models/chat?dry_run=true", "https://evil.example", "application/json", rename))
	})

	t.Run("inference and reading stay open to other origins", func(t *testing.T) {
		do := start(t, "")
		assert.Equal(t, http.StatusOK, do(http.MethodPost, "/v1/chat/completions", "https://app.example", "application/json", `{"model":"chat"}`))
		assert.Equal(t, http.StatusOK, do(http.MethodGet, "/running", "https://app.example", "", ""))
	})

	t.Run("a page that sends an accepted key does, a made-up key counts for nothing", func(t *testing.T) {
		do := start(t, "apiKeys: [\"secret\"]\n")
		assert.Equal(t, http.StatusUnauthorized, do(http.MethodPut, "/api/config/models/chat", "https://evil.example", "application/json", rename))
		key = "secret"
		assert.Equal(t, http.StatusOK, do(http.MethodPut, "/api/config/models/chat?dry_run=true", "https://dash.example", "application/json", rename))

		do = start(t, "")
		key = "made-up"
		assert.Equal(t, http.StatusForbidden, do(http.MethodPut, "/api/config/models/chat", "https://evil.example", "application/json", rename))
	})
}
