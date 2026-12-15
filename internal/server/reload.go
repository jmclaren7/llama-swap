package server

import (
	"net/http"

	"github.com/mostlygeek/llama-swap/internal/config"
	"github.com/mostlygeek/llama-swap/internal/configedit"
	"github.com/mostlygeek/llama-swap/internal/router"
)

// Config is the config the server was built from. A reload loads the next
// one with config.LoadConfigSourcesKeepingPorts against it.
func (s *Server) Config() config.Config {
	return s.cfg
}

// HandoverTo offers a server built from next the processes whose settings
// next leaves as they are; pass the result to New with router.WithHandover,
// and Commit it before shutting this server down. It is nil when the local
// router cannot hand processes over, and then the reload stops them all.
func (s *Server) HandoverTo(next config.Config) *router.Handover {
	if r, ok := s.local.(interface {
		HandoverTo(config.Config) *router.Handover
	}); ok {
		return r.HandoverTo(next)
	}
	return nil
}

// apiModelChange is the answer to a change of a model's config. Stops is
// set for a dry run: the loaded models that saving would stop. It is null
// when that is not known.
type apiModelChange struct {
	configedit.Changed
	Stops []string `json:"stops"`
}

// stopsFor works out, for a dry run, what saving changed would stop. It loads
// the changed config the way the reload after the save will.
func (s *Server) stopsFor(editor *configedit.Editor, changed configedit.Changed) []string {
	replace := changed.Replacing()
	if replace == nil {
		return []string{}
	}
	next, err := config.LoadConfigSourcesKeepingPorts(editor.ConfigPath, editor.ConfigDir, replace, s.cfg)
	if err != nil {
		return nil
	}
	h := s.HandoverTo(next)
	if h == nil {
		return nil
	}
	return append([]string{}, h.Stops()...)
}

func (s *Server) writeModelChange(w http.ResponseWriter, editor *configedit.Editor, changed configedit.Changed, written bool) {
	out := apiModelChange{Changed: changed}
	if !written {
		out.Stops = s.stopsFor(editor, changed)
	}
	writeJSON(w, out)
}
