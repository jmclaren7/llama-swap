// Package netinfo reports how this llama-swap can be reached: the addresses
// behind its listener and the state of Tailscale on the host.
package netinfo

import (
	"context"
	"net"
	"net/netip"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	KindTailscaleName = "tailscale_name"
	KindTailscale     = "tailscale"
	KindLAN           = "lan"
	KindConfigured    = "configured"
	KindLoopback      = "loopback"
)

// Address is one way to reach the listener. Listing an address says the
// process accepts connections on it, not that a firewall lets them through.
type Address struct {
	Kind      string `json:"kind"`
	Host      string `json:"host"`
	Interface string `json:"interface,omitempty"`
	URL       string `json:"url"`
}

type Info struct {
	Hostname  string    `json:"hostname"`
	Listen    string    `json:"listen"`
	TLS       bool      `json:"tls"`
	Addresses []Address `json:"addresses"`
	Tailscale Tailscale `json:"tailscale"`
}

type ifaceAddr struct {
	Name string
	IP   netip.Addr
}

// Reporter answers for one listener. The zero value is not usable; call New.
type Reporter struct {
	listen string
	tls    bool

	interfaces func() ([]ifaceAddr, error)
	tailscale  func(ctx context.Context) Tailscale
	now        func() time.Time

	mu       sync.Mutex
	cached   Tailscale
	cachedAt time.Time
}

// tailscaleTTL bounds how often the tailscale CLI runs when a page polls.
const tailscaleTTL = 5 * time.Second

// New reports on the listener at listenAddr, in the form the -listen flag
// takes: host:port, :port or unix:///path.
func New(listenAddr string, tls bool) *Reporter {
	return &Reporter{
		listen:     listenAddr,
		tls:        tls,
		interfaces: systemInterfaces,
		tailscale:  queryTailscale,
		now:        time.Now,
	}
}

func (r *Reporter) Info(ctx context.Context) Info {
	ts := r.tailscaleStatus(ctx)
	ifaces, _ := r.interfaces()
	hostname, _ := os.Hostname()
	return Info{
		Hostname:  hostname,
		Listen:    r.listen,
		TLS:       r.tls,
		Addresses: addresses(r.listen, r.tls, ifaces, ts),
		Tailscale: ts,
	}
}

func (r *Reporter) tailscaleStatus(ctx context.Context) Tailscale {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.cachedAt.IsZero() && r.now().Sub(r.cachedAt) < tailscaleTTL {
		return r.cached
	}
	r.cached = r.tailscale(ctx)
	r.cachedAt = r.now()
	return r.cached
}

func systemInterfaces() ([]ifaceAddr, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []ifaceAddr
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipnet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(ipnet.IP)
			if !ok {
				continue
			}
			out = append(out, ifaceAddr{Name: iface.Name, IP: ip.Unmap()})
		}
	}
	return out, nil
}

// addresses lists the URLs the listener answers on. A wildcard listener
// answers on every interface address; a listener bound to one address
// answers only there. A Unix socket has no URL.
func addresses(listen string, tls bool, ifaces []ifaceAddr, ts Tailscale) []Address {
	out := []Address{}
	if strings.HasPrefix(listen, "unix://") {
		return out
	}
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return out
	}
	scheme := "http"
	if tls {
		scheme = "https"
	}
	url := func(h string) string { return scheme + "://" + net.JoinHostPort(h, port) }

	tsIPs := make(map[netip.Addr]bool, len(ts.IPs))
	for _, s := range ts.IPs {
		if ip, err := netip.ParseAddr(s); err == nil {
			tsIPs[ip] = true
		}
	}
	kindOf := func(a ifaceAddr) string {
		switch {
		case a.IP.IsLoopback():
			return KindLoopback
		case tsIPs[a.IP]:
			return KindTailscale
		default:
			return KindLAN
		}
	}

	bound, err := netip.ParseAddr(host)
	wildcard := host == "" || (err == nil && bound.IsUnspecified())
	if err != nil && !wildcard {
		return append(out, Address{Kind: KindConfigured, Host: host, URL: url(host)})
	}
	bound = bound.Unmap()

	onTailscale := false
	for _, a := range ifaces {
		if a.IP.IsLinkLocalUnicast() || a.IP.IsMulticast() || a.IP.IsUnspecified() {
			continue
		}
		if wildcard {
			// 0.0.0.0 is IPv4 only; an empty host or :: is dual stack.
			if host == "0.0.0.0" && !a.IP.Is4() {
				continue
			}
		} else if a.IP != bound {
			continue
		}
		kind := kindOf(a)
		onTailscale = onTailscale || kind == KindTailscale
		out = append(out, Address{Kind: kind, Host: a.IP.String(), Interface: a.Name, URL: url(a.IP.String())})
	}
	if !wildcard && len(out) == 0 {
		out = append(out, Address{Kind: KindConfigured, Host: host, URL: url(host)})
	}
	if onTailscale && ts.State == "Running" && ts.DNSName != "" {
		out = append(out, Address{Kind: KindTailscaleName, Host: ts.DNSName, URL: url(ts.DNSName)})
	}

	rank := map[string]int{KindTailscaleName: 0, KindTailscale: 1, KindLAN: 2, KindConfigured: 3, KindLoopback: 4}
	sort.SliceStable(out, func(i, j int) bool {
		if rank[out[i].Kind] != rank[out[j].Kind] {
			return rank[out[i].Kind] < rank[out[j].Kind]
		}
		iv4, jv4 := !strings.Contains(out[i].Host, ":"), !strings.Contains(out[j].Host, ":")
		return iv4 && !jv4
	})
	return out
}

// StubTailscale replaces the tailscale CLI query with a fixed answer, so
// tests in other packages do not depend on what the host has installed.
func (r *Reporter) StubTailscale(ts Tailscale) {
	r.tailscale = func(context.Context) Tailscale { return ts }
}
