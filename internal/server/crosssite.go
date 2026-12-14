package server

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/mostlygeek/llama-swap/internal/auth"
	"github.com/mostlygeek/llama-swap/internal/auth/grant"
	"github.com/mostlygeek/llama-swap/internal/chain"
	"github.com/mostlygeek/llama-swap/internal/config"
	"github.com/mostlygeek/llama-swap/internal/logmon"
	"github.com/mostlygeek/llama-swap/internal/swaputil"
)

// crossSiteReadOnly are the operator routes registered without a method that
// need no guard: the first checks the request's origin itself, the second
// only answers questions.
var crossSiteReadOnly = map[string]bool{
	uiSessionPath: true,
	"/api/mcp":    true,
}

// changesState reports whether an operator route can change something.
// GET /unload is the one that does so on a GET.
func changesState(pattern string, need grant.Grant) bool {
	if need.Name() != grant.Operator.Name() || crossSiteReadOnly[pattern] {
		return false
	}
	return !strings.HasPrefix(pattern, "GET ") || pattern == "GET /unload"
}

// createCrossSiteGuard returns middleware that refuses a request another web
// site started in somebody's browser.
//
// Without an API key every request is allowed, and CORS answers any origin by
// default. That suits inference, where browser apps on other origins are
// wanted. On a route that edits the config or deletes a model file it would
// let any open web page do the same. CORS would not be enough on its own
// either: it stops a page from reading a response, not from sending a request
// that needs no preflight.
//
// Origins named in security.cors.allowedOrigins are let through. "*" is not a
// name, so it opens inference only. So is a page that sent a key an auth hook
// accepted: somebody gave it that key. This runs after auth for that reason,
// and a made-up key on a server that checks none counts for nothing.
func createCrossSiteGuard(cfg config.CORSConfig, logger *logmon.Monitor) chain.Middleware {
	policy := newCORSPolicy(cfg)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if from, cross := crossSiteOrigin(r); cross && !sentOwnKey(r) {
				if _, listed := policy.allowedOrigins[strings.ToLower(r.Header.Get("Origin"))]; !listed {
					logger.Warnf("forbidden: %s %s: started by another site (%s), this server is %s", r.Method, r.URL.Path, from, r.Host)
					swaputil.SendResponse(w, r, http.StatusForbidden,
						"forbidden: this request came from a page on another address. If that page is yours, add its address to security.cors.allowedOrigins; behind a reverse proxy, pass the original Host header on")
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// sentOwnKey reports whether an auth hook accepted a key that a page has to
// put on the request itself. Basic credentials are added by the browser.
func sentOwnKey(r *http.Request) bool {
	id := auth.FromRequest(r)
	if id == nil {
		return false
	}
	return id.Credential() == auth.CredentialBearer || id.Credential() == auth.CredentialHeader
}

// crossSiteOrigin reports whether a browser sent the request for a page that
// this server did not serve, and where that page is. A client that is not a
// browser sends none of these headers and is never cross-site.
//
// Sec-Fetch-Site is the exact answer, but browsers leave it out when the
// server is reached over plain http on a LAN address. They still send Origin
// on everything but a plain GET, and usually a Referer on that. A page can
// hold the Referer back, so a GET from a browser that says nothing about where
// it came from counts as cross-site. That also refuses an address typed over
// plain http, which looks the same.
func crossSiteOrigin(r *http.Request) (from string, cross bool) {
	source := r.Header.Get("Origin")
	if source == "" {
		source = r.Referer()
	}
	u, err := url.Parse(source)
	if err == nil && u.Host != "" {
		from = u.Scheme + "://" + u.Host
	} else {
		from = "unknown"
	}

	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin", "none":
		return "", false
	case "":
		if source == "" {
			// Every browser's User-Agent starts this way, and a page cannot
			// change it on an image or a link.
			return from, r.Method == http.MethodGet && strings.HasPrefix(r.UserAgent(), "Mozilla/")
		}
		return from, err != nil || !strings.EqualFold(u.Host, r.Host)
	default:
		return from, true
	}
}
