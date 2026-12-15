package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/mostlygeek/llama-swap/internal/config"
	"github.com/mostlygeek/llama-swap/internal/configedit"
	"github.com/mostlygeek/llama-swap/internal/modelinfo"
	"github.com/mostlygeek/llama-swap/internal/swaputil"
)

// apiUpdateModel is the body of PUT /api/config/models/{model}. A field
// that is absent is left as it is in the config.
type apiUpdateModel struct {
	Name        *string        `json:"name"`
	Description *string        `json:"description"`
	TTL         *int           `json:"ttl"`
	Capacities  map[string]int `json:"capacities"`
	// Options sets options of the model's server from the catalog, by option
	// key. An empty value takes the argument out of the cmd.
	Options map[string]string `json:"options"`
	// Projector names a vision projector file in the models directory, by
	// its path relative to it, to load beside the model. "" takes the
	// projector out of the cmd.
	Projector *string `json:"projector"`
	// Components sets the files an image model loads beside its diffusion
	// model, by role (vae, llm, ...), to a file in the models directory, by
	// its path relative to it. "" takes one out of the cmd.
	Components map[string]string `json:"components"`
}

// apiModelSettings is the answer to GET /api/config/models/{model}.
type apiModelSettings struct {
	configedit.Settings
	// Projectors is absent when llama-swap runs without -models-dir, which
	// is where a projector is picked from.
	Projectors *apiProjectors `json:"projectors,omitempty"`
	// ComponentSlots are the files an image model loads beside its diffusion
	// model. ComponentFiles are the ones a slot can be set to; they are
	// absent without -models-dir.
	ComponentSlots []apiComponentSlot `json:"component_slots,omitempty"`
	ComponentFiles []apiComponentFile `json:"component_files,omitempty"`
	// Voices are the voices the config lists for an audio model, which are
	// the ones its default voice can be picked from.
	Voices []string `json:"voices,omitempty"`
}

type apiModelOptions struct {
	Options []modelinfo.Option `json:"options"`
}

// handleAPIModelOptions lists the options the config editor can set, for
// every server it knows. The list does not depend on the config, so it is
// served whether or not editing is on.
func (s *Server) handleAPIModelOptions(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, apiModelOptions{Options: modelinfo.Options()})
}

// editedModel resolves the model a /api/config/models/{model...} request
// names. It answers the request itself when there is nothing to edit.
func (s *Server) editedModel(w http.ResponseWriter, r *http.Request) (*configedit.Editor, string, bool) {
	editor := s.configEditor.Load()
	if editor == nil {
		swaputil.SendResponse(w, r, http.StatusForbidden, configEditDisabled)
		return nil, "", false
	}
	requested := strings.TrimPrefix(r.PathValue("model"), "/")
	id, found := s.cfg.RealModelName(requested)
	if !found {
		swaputil.SendResponse(w, r, http.StatusNotFound, "model not found")
		return nil, "", false
	}
	return editor, id, true
}

func dryRun(r *http.Request) bool {
	v := r.URL.Query().Get("dry_run")
	return v == "1" || v == "true"
}

func (s *Server) handleAPIGetModelConfig(w http.ResponseWriter, r *http.Request) {
	editor, id, ok := s.editedModel(w, r)
	if !ok {
		return
	}
	settings, err := editor.ModelSettings(id)
	if err != nil {
		s.modelEditError(w, r, "read a model", err)
		return
	}
	out := apiModelSettings{Settings: settings}
	m := s.downloads.Load()
	switch {
	case settings.Engine == modelinfo.EngineSD:
		overrides := map[string]string{}
		for _, c := range settings.Components {
			overrides[c.Role] = c.Path
		}
		out.ComponentSlots = componentSlots(m, "", overrides)
		if m != nil {
			out.ComponentFiles, _ = s.componentFiles(m)
		}
	case settings.Engine == modelinfo.EngineAudio:
		out.Voices = s.cfg.Models[id].Capabilities.Voices
	case m != nil:
		file, _ := configedit.ModelArg(s.cfg.Models[id].Cmd)
		if choices, err := s.projectorChoices(m, file); err == nil {
			out.Projectors = &apiProjectors{Current: inModelsDir(m, settings.Projector), Choices: choices}
		}
	}
	writeJSON(w, out)
}

func (s *Server) handleAPIUpdateModelConfig(w http.ResponseWriter, r *http.Request) {
	editor, id, ok := s.editedModel(w, r)
	if !ok {
		return
	}
	var req apiUpdateModel
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		swaputil.SendResponse(w, r, http.StatusBadRequest, `expected a JSON body like {"ttl": 600, "options": {"ctx-size": "65536"}}`)
		return
	}
	update := configedit.Update{
		ID:           id,
		Name:         req.Name,
		Description:  req.Description,
		TTL:          req.TTL,
		Capacities:   req.Capacities,
		CapacityNote: "set in the web UI on " + time.Now().Format("2006-01-02") + ", not measured",
		Options:      req.Options,
		Projector:    req.Projector,
	}
	if req.Projector != nil && *req.Projector != "" {
		m := s.downloads.Load()
		if m == nil {
			swaputil.SendResponse(w, r, http.StatusForbidden, projectorsDisabled)
			return
		}
		written, file := s.modelArgs(editor, id)
		arg, abs, err := s.projectorArg(m, *req.Projector, written, file)
		if err != nil {
			s.modelEditError(w, r, "change a model", err)
			return
		}
		update.Projector, update.Check = &arg, projectorCheck(abs)
	}
	if len(req.Components) > 0 {
		written, file := s.modelArgs(editor, id)
		components, loads, err := s.componentArgs(s.downloads.Load(), req.Components, written, file)
		if err != nil {
			s.modelEditError(w, r, "change a model", err)
			return
		}
		update.Components = components
		if len(loads) > 0 {
			projector := update.Check
			update.Check = func(model config.ModelConfig) error {
				if projector != nil {
					if err := projector(model); err != nil {
						return err
					}
				}
				return componentsCheck(loads)(model)
			}
		}
	}
	write := !dryRun(r)
	changed, err := editor.UpdateModel(update, write)
	if err != nil {
		s.modelEditError(w, r, "change a model", err)
		return
	}
	if write && changed.Changed {
		s.logs.ProxyLogs.Infof("config: changed model %s in %s", id, changed.Source)
	}
	s.writeModelChange(w, editor, changed, write)
}

func (s *Server) handleAPIRemoveModelConfig(w http.ResponseWriter, r *http.Request) {
	editor, id, ok := s.editedModel(w, r)
	if !ok {
		return
	}
	write := !dryRun(r)
	changed, err := editor.RemoveModel(id, write)
	if err != nil {
		s.modelEditError(w, r, "remove a model", err)
		return
	}
	if write {
		s.logs.ProxyLogs.Infof("config: removed model %s from %s", id, changed.Source)
	}
	s.writeModelChange(w, editor, changed, write)
}
