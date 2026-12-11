package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mostlygeek/llama-swap/internal/netinfo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServer_NetworkAPI(t *testing.T) {
	s := newTestServer(newStubRouter(nil, ""), newStubRouter(nil, ""))
	t.Cleanup(func() { s.store.Close() })

	get := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/network", nil))
		return w
	}

	assert.Equal(t, http.StatusServiceUnavailable, get().Code)

	reporter := netinfo.New("localhost:8443", true)
	reporter.StubTailscale(netinfo.Tailscale{Installed: true, State: "Stopped", IPs: []string{}, Health: []string{}})
	s.SetNetInfo(reporter)

	w := get()
	require.Equal(t, http.StatusOK, w.Code)
	var got netinfo.Info
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	assert.Equal(t, "localhost:8443", got.Listen)
	assert.True(t, got.TLS)
	assert.Equal(t, []netinfo.Address{{Kind: netinfo.KindConfigured, Host: "localhost", URL: "https://localhost:8443"}}, got.Addresses)
	assert.Equal(t, "Stopped", got.Tailscale.State)
}
