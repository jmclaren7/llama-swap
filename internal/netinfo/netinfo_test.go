package netinfo

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func ia(name, ip string) ifaceAddr {
	return ifaceAddr{Name: name, IP: netip.MustParseAddr(ip)}
}

var testIfaces = []ifaceAddr{
	ia("lo", "127.0.0.1"),
	ia("lo", "::1"),
	ia("eth0", "192.168.1.20"),
	ia("eth0", "fe80::1"),
	ia("eth0", "2001:db8::20"),
	ia("tailscale0", "100.64.0.5"),
	ia("tailscale0", "fd7a:115c:a1e0::5"),
}

var testTailscale = Tailscale{
	Installed: true,
	State:     "Running",
	DNSName:   "box.example.ts.net",
	IPs:       []string{"100.64.0.5", "fd7a:115c:a1e0::5"},
}

func urls(addrs []Address) []string {
	out := []string{}
	for _, a := range addrs {
		out = append(out, a.Kind+" "+a.URL)
	}
	return out
}

func TestNetInfo_Addresses(t *testing.T) {
	tests := []struct {
		name   string
		listen string
		tls    bool
		ts     Tailscale
		want   []string
	}{
		{
			name:   "ipv4 wildcard lists ipv4 only, tailscale name first",
			listen: "0.0.0.0:8080",
			ts:     testTailscale,
			want: []string{
				"tailscale_name http://box.example.ts.net:8080",
				"tailscale http://100.64.0.5:8080",
				"lan http://192.168.1.20:8080",
				"loopback http://127.0.0.1:8080",
			},
		},
		{
			name:   "empty host is dual stack and skips link-local",
			listen: ":8443",
			tls:    true,
			ts:     testTailscale,
			want: []string{
				"tailscale_name https://box.example.ts.net:8443",
				"tailscale https://100.64.0.5:8443",
				"tailscale https://[fd7a:115c:a1e0::5]:8443",
				"lan https://192.168.1.20:8443",
				"lan https://[2001:db8::20]:8443",
				"loopback https://127.0.0.1:8443",
				"loopback https://[::1]:8443",
			},
		},
		{
			name:   "bound to loopback",
			listen: "127.0.0.1:8080",
			ts:     testTailscale,
			want:   []string{"loopback http://127.0.0.1:8080"},
		},
		{
			name:   "bound to the tailscale address",
			listen: "100.64.0.5:8080",
			ts:     testTailscale,
			want: []string{
				"tailscale_name http://box.example.ts.net:8080",
				"tailscale http://100.64.0.5:8080",
			},
		},
		{
			name:   "tailscale stopped: its address is an ordinary one and there is no name",
			listen: "0.0.0.0:8080",
			ts:     Tailscale{Installed: true, State: "Stopped", DNSName: "box.example.ts.net"},
			want: []string{
				"lan http://192.168.1.20:8080",
				"lan http://100.64.0.5:8080",
				"loopback http://127.0.0.1:8080",
			},
		},
		{
			name:   "address not on any interface",
			listen: "10.9.9.9:8080",
			want:   []string{"configured http://10.9.9.9:8080"},
		},
		{
			name:   "host name",
			listen: "localhost:8080",
			want:   []string{"configured http://localhost:8080"},
		},
		{
			name:   "unix socket has no url",
			listen: "unix:///run/llama-swap.sock",
			want:   []string{},
		},
		{
			name:   "unparseable",
			listen: "8080",
			want:   []string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, urls(addresses(tt.listen, tt.tls, testIfaces, tt.ts)))
		})
	}
}

func TestNetInfo_AddressInterface(t *testing.T) {
	got := addresses("0.0.0.0:8080", false, testIfaces, testTailscale)
	byHost := map[string]string{}
	for _, a := range got {
		byHost[a.Host] = a.Interface
	}
	assert.Equal(t, "tailscale0", byHost["100.64.0.5"])
	assert.Equal(t, "eth0", byHost["192.168.1.20"])
	assert.Equal(t, "", byHost["box.example.ts.net"])
}

const runningJSON = `{
  "Version": "1.90.1-t0123",
  "BackendState": "Running",
  "MagicDNSSuffix": "example.ts.net",
  "Health": ["something is off"],
  "CurrentTailnet": {"Name": "person@example.com"},
  "Self": {
    "HostName": "box",
    "DNSName": "box.example.ts.net.",
    "TailscaleIPs": ["100.64.0.5", "fd7a:115c:a1e0::5"],
    "Online": true,
    "KeyExpiry": "2027-03-01T10:00:00Z"
  },
  "Peer": {
    "a": {"HostName": "laptop", "Online": true},
    "b": {"HostName": "gateway", "Online": true, "ExitNode": true},
    "c": {"HostName": "old", "Online": false}
  }
}`

func TestNetInfo_ParseTailscale(t *testing.T) {
	t.Run("running", func(t *testing.T) {
		got := parseTailscale([]byte(runningJSON), "", nil)
		expiry := time.Date(2027, 3, 1, 10, 0, 0, 0, time.UTC)
		assert.Equal(t, Tailscale{
			Installed:   true,
			State:       "Running",
			Version:     "1.90.1-t0123",
			HostName:    "box",
			DNSName:     "box.example.ts.net",
			Suffix:      "example.ts.net",
			IPs:         []string{"100.64.0.5", "fd7a:115c:a1e0::5"},
			Online:      true,
			KeyExpiry:   &expiry,
			ExitNode:    "gateway",
			Peers:       3,
			PeersOnline: 2,
			Health:      []string{"something is off"},
		}, got)
	})

	t.Run("logged out still parses despite a failing exit code", func(t *testing.T) {
		got := parseTailscale([]byte(`{"BackendState":"NeedsLogin","Self":{"HostName":"box"}}`), "", errors.New("exit status 1"))
		assert.Equal(t, "NeedsLogin", got.State)
		assert.Empty(t, got.Error)
		assert.Equal(t, []string{}, got.IPs)
		assert.Equal(t, []string{}, got.Health)
		assert.Nil(t, got.KeyExpiry)
	})

	t.Run("daemon not running reports the first line of stderr", func(t *testing.T) {
		got := parseTailscale(nil, "failed to connect to local tailscaled; it doesn't appear to be running\n(hint)\n", errors.New("exit status 1"))
		assert.True(t, got.Installed)
		assert.Empty(t, got.State)
		assert.Equal(t, "failed to connect to local tailscaled; it doesn't appear to be running", got.Error)
	})

	t.Run("timeout", func(t *testing.T) {
		got := parseTailscale(nil, "", context.DeadlineExceeded)
		assert.Equal(t, "tailscale status timed out", got.Error)
	})

	t.Run("garbage output", func(t *testing.T) {
		got := parseTailscale([]byte("not json"), "", nil)
		assert.Equal(t, "tailscale status returned no state", got.Error)
	})
}

func TestNetInfo_InfoCachesTailscale(t *testing.T) {
	now := time.Unix(1000, 0)
	calls := 0
	r := New("0.0.0.0:8080", false)
	r.now = func() time.Time { return now }
	r.interfaces = func() ([]ifaceAddr, error) { return testIfaces, nil }
	r.tailscale = func(context.Context) Tailscale {
		calls++
		return testTailscale
	}

	first := r.Info(context.Background())
	require.Equal(t, "0.0.0.0:8080", first.Listen)
	require.Len(t, first.Addresses, 4)
	assert.Equal(t, KindTailscaleName, first.Addresses[0].Kind)

	now = now.Add(tailscaleTTL - time.Second)
	r.Info(context.Background())
	assert.Equal(t, 1, calls)

	now = now.Add(2 * time.Second)
	r.Info(context.Background())
	assert.Equal(t, 2, calls)
}
