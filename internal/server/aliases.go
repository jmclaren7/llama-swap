package server

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/mostlygeek/llama-swap/internal/configedit"
	"github.com/mostlygeek/llama-swap/internal/swaputil"
)

const configEditDisabled = "config editing is off; start llama-swap with -edit-config to allow it"

// SetConfigEditor lets the API change the config files. Without one the
// alias endpoints are read-only.
func (s *Server) SetConfigEditor(e *configedit.Editor) {
	s.configEditor.Store(e)
}

type apiModelAliases struct {
	Model   string   `json:"model"`
	Aliases []string `json:"aliases"`
	// Source is the config file that defines the model. Empty when editing
	// is off, so a read-only client learns nothing about the host's paths.
	Source   string `json:"source,omitempty"`
	Editable bool   `json:"editable"`
	Reason   string `json:"reason,omitempty"`
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func (s *Server) handleAPIGetAliases(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("model")
	model, found := s.cfg.Models[id]
	if !found {
		swaputil.SendResponse(w, r, http.StatusNotFound, "model not found")
		return
	}

	editor := s.configEditor.Load()
	if editor == nil {
		aliases := model.Aliases
		if aliases == nil {
			aliases = []string{}
		}
		writeJSON(w, apiModelAliases{Model: id, Aliases: aliases, Reason: configEditDisabled})
		return
	}

	got, err := editor.Aliases(id)
	if err != nil {
		// The model loads but its aliases cannot be edited where they are
		// written. Report what is in effect and why it is read-only.
		if errors.Is(err, configedit.ErrUnsupported) || errors.Is(err, configedit.ErrModelNotFound) {
			aliases := model.Aliases
			if aliases == nil {
				aliases = []string{}
			}
			writeJSON(w, apiModelAliases{Model: id, Aliases: aliases, Reason: err.Error()})
			return
		}
		swaputil.SendResponse(w, r, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, apiModelAliases{Model: id, Aliases: got.Aliases, Source: got.Source, Editable: true})
}

func (s *Server) handleAPISetAliases(w http.ResponseWriter, r *http.Request) {
	editor := s.configEditor.Load()
	if editor == nil {
		swaputil.SendResponse(w, r, http.StatusForbidden, configEditDisabled)
		return
	}

	var req struct {
		Aliases []string `json:"aliases"`
		// Move takes an alias from the model that holds it instead of
		// failing with a conflict.
		Move bool `json:"move"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || req.Aliases == nil {
		swaputil.SendResponse(w, r, http.StatusBadRequest, `expected a JSON body like {"aliases": ["name"]}`)
		return
	}

	got, err := editor.SetAliases(r.PathValue("model"), req.Aliases, req.Move)
	switch {
	case err == nil:
		writeJSON(w, apiModelAliases{Model: got.Model, Aliases: got.Aliases, Source: got.Source, Editable: true})
	case errors.Is(err, configedit.ErrModelNotFound):
		swaputil.SendResponse(w, r, http.StatusNotFound, err.Error())
	case errors.Is(err, configedit.ErrInvalid):
		swaputil.SendResponse(w, r, http.StatusBadRequest, err.Error())
	case errors.Is(err, configedit.ErrConflict):
		swaputil.SendResponse(w, r, http.StatusConflict, err.Error())
	case errors.Is(err, configedit.ErrUnsupported):
		swaputil.SendResponse(w, r, http.StatusUnprocessableEntity, err.Error())
	default:
		s.logs.ProxyLogs.Warnf("failed to edit aliases: %v", err)
		swaputil.SendResponse(w, r, http.StatusInternalServerError, err.Error())
	}
}
