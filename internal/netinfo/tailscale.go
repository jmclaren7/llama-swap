package netinfo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// Tailscale is the state of the Tailscale client on this host, read from
// `tailscale status --json`. The tailnet's account name is left out on
// purpose: for a personal tailnet it is an email address.
type Tailscale struct {
	Installed   bool       `json:"installed"`
	Error       string     `json:"error,omitempty"`
	State       string     `json:"state,omitempty"`
	Version     string     `json:"version,omitempty"`
	HostName    string     `json:"hostname,omitempty"`
	DNSName     string     `json:"dns_name,omitempty"`
	Suffix      string     `json:"magic_dns_suffix,omitempty"`
	IPs         []string   `json:"ips"`
	Online      bool       `json:"online"`
	KeyExpiry   *time.Time `json:"key_expiry,omitempty"`
	ExitNode    string     `json:"exit_node,omitempty"`
	Peers       int        `json:"peers"`
	PeersOnline int        `json:"peers_online"`
	Health      []string   `json:"health"`
}

type tsPeer struct {
	HostName     string
	DNSName      string
	TailscaleIPs []string
	Online       bool
	KeyExpiry    *time.Time
	ExitNode     bool
}

type tsStatus struct {
	Version        string
	BackendState   string
	Self           *tsPeer
	Health         []string
	MagicDNSSuffix string
	Peer           map[string]*tsPeer
}

const tailscaleTimeout = 3 * time.Second

// macOS installs from the App Store and the standalone package keep the CLI
// inside the app bundle, off PATH.
const macAppCLI = "/Applications/Tailscale.app/Contents/MacOS/Tailscale"

func tailscaleBinary() (string, bool) {
	if bin, err := exec.LookPath("tailscale"); err == nil {
		return bin, true
	}
	if runtime.GOOS == "darwin" {
		if _, err := os.Stat(macAppCLI); err == nil {
			return macAppCLI, true
		}
	}
	return "", false
}

func queryTailscale(ctx context.Context) Tailscale {
	bin, ok := tailscaleBinary()
	if !ok {
		return Tailscale{IPs: []string{}, Health: []string{}}
	}
	ctx, cancel := context.WithTimeout(ctx, tailscaleTimeout)
	defer cancel()

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, "status", "--json")
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	runErr := cmd.Run()
	return parseTailscale(stdout.Bytes(), stderr.String(), runErr)
}

// parseTailscale trusts the JSON over the exit code: a logged-out client
// still prints a complete status.
func parseTailscale(stdout []byte, stderr string, runErr error) Tailscale {
	out := Tailscale{Installed: true, IPs: []string{}, Health: []string{}}

	var st tsStatus
	if err := json.Unmarshal(stdout, &st); err != nil || st.BackendState == "" {
		switch {
		case errors.Is(runErr, context.DeadlineExceeded):
			out.Error = "tailscale status timed out"
		case strings.TrimSpace(stderr) != "":
			out.Error = firstLine(stderr)
		case runErr != nil:
			out.Error = runErr.Error()
		default:
			out.Error = "tailscale status returned no state"
		}
		return out
	}

	out.State = st.BackendState
	out.Version = st.Version
	out.Suffix = st.MagicDNSSuffix
	if st.Health != nil {
		out.Health = st.Health
	}
	if st.Self != nil {
		out.HostName = st.Self.HostName
		out.DNSName = strings.TrimSuffix(st.Self.DNSName, ".")
		out.Online = st.Self.Online
		out.KeyExpiry = st.Self.KeyExpiry
		if st.Self.TailscaleIPs != nil {
			out.IPs = st.Self.TailscaleIPs
		}
	}
	for _, p := range st.Peer {
		if p == nil {
			continue
		}
		out.Peers++
		if p.Online {
			out.PeersOnline++
		}
		if p.ExitNode {
			out.ExitNode = p.HostName
		}
	}
	return out
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}
