package server

import (
	"encoding/json"
	"net/http"

	"github.com/mostlygeek/llama-swap/internal/netinfo"
	"github.com/mostlygeek/llama-swap/internal/swaputil"
)

// SetNetInfo gives the server the reporter for its listener. The listener
// outlives config reloads, so the caller passes the same reporter to each
// server it builds.
func (s *Server) SetNetInfo(r *netinfo.Reporter) {
	s.netInfo.Store(r)
}

func (s *Server) handleAPINetwork(w http.ResponseWriter, r *http.Request) {
	reporter := s.netInfo.Load()
	if reporter == nil {
		swaputil.SendResponse(w, r, http.StatusServiceUnavailable, "network information unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(reporter.Info(r.Context())); err != nil {
		s.logs.ProxyLogs.Warnf("failed to encode network information: %v", err)
	}
}
