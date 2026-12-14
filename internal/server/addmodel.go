package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/mostlygeek/llama-swap/internal/config"
	"github.com/mostlygeek/llama-swap/internal/configedit"
	"github.com/mostlygeek/llama-swap/internal/modeldl"
	"github.com/mostlygeek/llama-swap/internal/modelinfo"
	"github.com/mostlygeek/llama-swap/internal/swaputil"
)

// A new model's ID is suggested from its file name; what an ID may not hold
// becomes a dash.
var notInModelID = regexp.MustCompile(`[^a-z0-9._:/@+-]+`)

// apiAddModel asks for a model that loads File with the settings of the
// model From. Empty fields take the values the draft suggests.
type apiAddModel struct {
	File string `json:"file"`
	From string `json:"from"`
	// Server starts the model from scratch instead of copying one. It is one
	// of the draft's Servers.
	Server string `json:"server"`
	ID     string `json:"id"`
	// Name and Description are left out of the block when set to "".
	Name        *string        `json:"name"`
	Description *string        `json:"description"`
	Capacities  map[string]int `json:"capacities"`
	// TTL replaces the copied model's ttl when set.
	TTL *int `json:"ttl"`
	// Options sets options of the copied model's server from the catalog GET
	// /api/config/options returns, by option key. An empty value takes the
	// argument out of the copied cmd.
	Options map[string]string `json:"options"`
	// Projector names a vision projector file in the models directory, by
	// its path relative to it. "" leaves the new model without one. When it
	// is absent the copied model's projector comes along, unless it cannot
	// fit the new file.
	Projector *string `json:"projector"`
	// Components sets the files an image model loads beside its diffusion
	// model, by role, to a file in the models directory. "" leaves the new
	// model without that file. A role that is absent keeps the copied
	// model's file.
	Components map[string]string `json:"components"`
}

type apiDraftCapacity struct {
	Pool  string `json:"pool"`
	Value int    `json:"value"`
	// Copied is what the copied model declares.
	Copied int `json:"copied"`
	// Estimate is Copied moved by the difference in file size. It is
	// absent when the sizes are unknown or the model draws on several
	// pools, since the difference cannot be split between them.
	Estimate int `json:"estimate,omitempty"`
}

type apiTemplate struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

type apiModelDraft struct {
	File        string             `json:"file"`
	Size        int64              `json:"size"`
	From        string             `json:"from"`
	ID          string             `json:"id"`
	Name        string             `json:"name"`
	Description string             `json:"description"`
	Capacities  []apiDraftCapacity `json:"capacities"`
	Templates   []apiTemplate      `json:"templates"`
	// Servers are the llama-server programs on this machine that could run
	// the file without copying a model. Server is the one the draft uses.
	Servers []string `json:"servers"`
	Server  string   `json:"server,omitempty"`
	// Projector is the vision projector the new model loads, relative to
	// the models directory. ProjectorPath is set as well when it lies
	// outside it, and ProjectorNote says when the copied model's projector
	// was left out.
	Projector     string               `json:"projector"`
	ProjectorPath string               `json:"projector_path,omitempty"`
	ProjectorNote string               `json:"projector_note,omitempty"`
	Projectors    []apiProjectorChoice `json:"projectors"`
	// Engine is the server the new model runs, the copied model's.
	// ComponentSlots and ComponentFiles are set for an image model: the
	// files it loads beside its diffusion model, and the choices for them.
	Engine         string             `json:"engine,omitempty"`
	ComponentSlots []apiComponentSlot `json:"component_slots,omitempty"`
	ComponentFiles []apiComponentFile `json:"component_files,omitempty"`
	// Voices are the voices the copied audio model lists in the config.
	Voices []string `json:"voices,omitempty"`
	// Source is the config file the block goes into.
	Source string `json:"source,omitempty"`
	Block  string `json:"block,omitempty"`
	// Problem says why the draft cannot be saved as it is.
	Problem string `json:"problem,omitempty"`
}

type modelTemplate struct {
	configedit.Template
	// file is the model file the template's cmd loads, macros expanded.
	file string
}

// modelFileSize checks that rel can be a model's file and returns its size,
// every part of a split GGUF included.
func modelFileSize(m *modeldl.Manager, rel string) (int64, error) {
	files, err := m.Files()
	if err != nil {
		return 0, err
	}
	byPath := make(map[string]modeldl.LocalFile, len(files))
	for _, f := range files {
		byPath[f.Path] = f
	}
	if _, found := byPath[rel]; !found {
		return 0, fmt.Errorf("%w: %q is not in the models directory", modeldl.ErrNotFound, rel)
	}
	if !strings.HasSuffix(strings.ToLower(rel), ".gguf") {
		return 0, fmt.Errorf("%w: %q is not a GGUF file", modeldl.ErrInvalid, rel)
	}
	parts := modeldl.Parts(rel)
	if parts[0] != rel {
		return 0, fmt.Errorf("%w: a split GGUF is loaded by its first part, %s", modeldl.ErrInvalid, parts[0])
	}
	var size int64
	for _, p := range parts {
		f, found := byPath[p]
		if !found {
			return 0, fmt.Errorf("%w: part %s is missing", modeldl.ErrConflict, p)
		}
		if f.Partial || f.Busy {
			return 0, fmt.Errorf("%w: %s is still downloading", modeldl.ErrConflict, p)
		}
		size += f.Size
	}
	return size, nil
}

func diskSize(file string) (int64, bool) {
	var size int64
	for _, p := range modeldl.Parts(file) {
		info, err := os.Stat(p)
		if err != nil {
			return 0, false
		}
		size += info.Size()
	}
	return size, true
}

func (s *Server) modelTemplates(editor *configedit.Editor) ([]modelTemplate, error) {
	all, err := editor.Templates()
	if err != nil {
		return nil, err
	}
	var out []modelTemplate
	for _, t := range all {
		// A model written to the file since the last reload is not in
		// s.cfg yet; it becomes a template once it is.
		if file, ok := configedit.ModelArg(s.cfg.Models[t.ID].Cmd); ok {
			out = append(out, modelTemplate{t, file})
		}
	}
	return out, nil
}

// serverMismatch says why a model cannot be the template for a file: an
// audio.cpp file loads only in audiocpp_server, under its own family, and no
// other file loads there. It returns "" when nothing rules the pair out.
func serverMismatch(file modelinfo.File, known bool, from string, cmd string) string {
	args := modelinfo.ParseCmd(cmd)
	audioFile := known && file.Kind == modelinfo.KindAudio
	switch audioServer := args.Engine() == modelinfo.EngineAudio; {
	case audioFile && !audioServer:
		return fmt.Sprintf("this file is an audio.cpp model, which only audiocpp_server loads, and %s does not run it: copy a model that does, or write the first one by hand", from)
	case !audioFile && audioServer:
		return fmt.Sprintf("%s runs audiocpp_server, which loads only audio.cpp models, and this file is not one", from)
	case audioFile:
		if family, _ := args.Value("--family"); family != "" && file.Family != "" && family != file.Family {
			return fmt.Sprintf("%s runs the audio.cpp family %s and this file belongs to %s: copy a model of that family, or write the first one by hand", from, family, file.Family)
		}
	}
	return ""
}

func commonPrefix(a, b string) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}

// closestTemplate picks the model whose file or ID starts most like the new
// file, which finds another quant of the same model. Under three shared
// characters nothing is picked: a wrong guess copies the wrong settings.
func closestTemplate(templates []modelTemplate, rel string) string {
	stem := strings.ToLower(modeldl.Stem(rel))
	best, bestScore := "", 2
	for _, t := range templates {
		score := max(commonPrefix(stem, strings.ToLower(modeldl.Stem(t.file))), commonPrefix(stem, strings.ToLower(t.ID)))
		if score > bestScore || (score == bestScore && best != "" && len(t.ID) < len(best)) {
			best, bestScore = t.ID, score
		}
	}
	return best
}

func (s *Server) suggestModelID(rel string) string {
	id := strings.Trim(notInModelID.ReplaceAllString(strings.ToLower(modeldl.Stem(rel)), "-"), "-._:/@+")
	if id == "" {
		id = "model"
	}
	candidate := id
	for n := 2; ; n++ {
		if _, taken := s.cfg.RealModelName(candidate); !taken {
			return candidate
		}
		candidate = fmt.Sprintf("%s-%d", id, n)
	}
}

// estimateCapacity moves a declared capacity (in the config's unit, MiB by
// convention) by the difference in file size, rounded up to the next 100.
func estimateCapacity(copied int, size, copiedSize int64) int {
	estimate := copied + int((size-copiedSize)/(1<<20))
	if estimate <= 0 {
		return 0
	}
	return (estimate + 99) / 100 * 100
}

// draftModel works out the model req asks for and runs it through every
// check. With write set it is added to the config. An error is a request
// that cannot be drafted at all; a draft that cannot be saved as it is
// comes back with Problem set.
func (s *Server) draftModel(m *modeldl.Manager, editor *configedit.Editor, req apiAddModel, write bool) (apiModelDraft, error) {
	draft := apiModelDraft{
		File: req.File, From: req.From, ID: req.ID,
		Capacities: []apiDraftCapacity{}, Templates: []apiTemplate{}, Projectors: []apiProjectorChoice{},
		Servers: []string{},
	}
	if req.From != "" && req.Server != "" {
		return draft, fmt.Errorf("%w: a model is either copied (from) or new (server), not both", configedit.ErrInvalidModel)
	}
	size, err := modelFileSize(m, req.File)
	if err != nil {
		return draft, err
	}
	draft.Size = size

	all, err := s.modelTemplates(editor)
	if err != nil {
		return draft, err
	}
	abs := m.Abs(req.File)
	file, known := s.modelFiles.Read(abs)
	// Only a model whose server loads this kind of file is offered.
	var templates []modelTemplate
	for _, t := range all {
		if serverMismatch(file, known, t.ID, s.cfg.Models[t.ID].Cmd) == "" {
			templates = append(templates, t)
			draft.Templates = append(draft.Templates, apiTemplate{ID: t.ID, Name: s.cfg.Models[t.ID].Name})
		}
	}
	if draft.ID == "" {
		draft.ID = s.suggestModelID(req.File)
	}
	draft.Name = modeldl.Stem(req.File)
	if req.Name != nil {
		draft.Name = *req.Name
	}
	if runsOnLlamaServer(file, known) {
		draft.Servers = s.llamaServers()
	}
	if req.Server == "" && draft.From == "" && len(templates) == 0 && len(draft.Servers) > 0 {
		req.Server = draft.Servers[0]
	}
	if req.Server != "" {
		return s.draftNewModel(m, editor, req, draft, file, write)
	}
	if draft.From == "" {
		draft.From = closestTemplate(templates, req.File)
	}
	if draft.From == "" {
		draft.Problem = "choose the model whose settings the new one should copy"
		switch {
		case len(templates) > 0:
		case known && file.Kind == modelinfo.KindAudio:
			draft.Problem = "no model in the configuration can be copied: this file is an audio.cpp model"
			if file.Family != "" {
				draft.Problem += " of the family " + file.Family
			}
			draft.Problem += ", and a new model takes its cmd from one that runs audiocpp_server with the same family, so write the first one by hand"
		case runsOnLlamaServer(file, known):
			draft.Problem = s.noLlamaServer()
		default:
			draft.Problem = "no model in the configuration can be copied: a new model takes its cmd from one that has a -m or --model argument, so write the first model by hand"
		}
		if write {
			return draft, fmt.Errorf("%w: %s", configedit.ErrInvalidModel, draft.Problem)
		}
		return draft, nil
	}
	var from *modelTemplate
	for i := range all {
		if all[i].ID == draft.From {
			from = &all[i]
		}
	}
	if from == nil {
		return draft, fmt.Errorf("%w: %q cannot be copied", configedit.ErrModelNotFound, draft.From)
	}
	if why := serverMismatch(file, known, from.ID, s.cfg.Models[from.ID].Cmd); why != "" {
		draft.Problem = why
		if write {
			return draft, fmt.Errorf("%w: %s", configedit.ErrInvalidModel, why)
		}
		return draft, nil
	}
	draft.Description = fmt.Sprintf("Added from the web UI on %s with the settings of %s.", time.Now().Format("2006-01-02"), from.ID)
	if req.Description != nil {
		draft.Description = *req.Description
	}

	// Where the copied model's file is in the models directory too, the
	// new path keeps its spelling, so a macro for the directory stays one.
	arg := abs
	if i := strings.LastIndex(from.ModelArg, "/"); i >= 0 && filepath.Clean(filepath.Dir(from.file)) == m.Dir() {
		arg = from.ModelArg[:i+1] + req.File
	}

	fromCmd := s.cfg.Models[from.ID].Cmd
	draft.Engine = modelinfo.ParseCmd(fromCmd).Engine()
	components, componentLoads := req.Components, map[string]string{}
	if draft.Engine == modelinfo.EngineSD {
		if components, componentLoads, err = s.componentArgs(m, req.Components, arg, abs); err != nil {
			return draft, err
		}
		overrides := map[string]string{}
		for role, written := range components {
			overrides[role] = componentLoads[role]
			if written == "" {
				overrides[role] = ""
			}
		}
		draft.ComponentSlots = componentSlots(m, fromCmd, overrides)
		draft.ComponentFiles, _ = s.componentFiles(m)
	} else if draft.Engine == modelinfo.EngineAudio {
		draft.Voices = s.cfg.Models[from.ID].Capabilities.Voices
	} else if choices, err := s.projectorChoices(m, abs); err == nil {
		draft.Projectors = choices
	}
	var projector *string
	wantProjector := ""
	inherited, _ := configedit.ProjectorArg(s.cfg.Models[from.ID].Cmd)
	switch {
	case req.Projector != nil && *req.Projector == "":
		projector = req.Projector
	case req.Projector != nil:
		written, loads, err := s.projectorArg(m, *req.Projector, arg, abs)
		if err != nil {
			return draft, err
		}
		projector, wantProjector = &written, loads
		draft.Projector = *req.Projector
	case inherited != "":
		draft.Projector, draft.ProjectorPath = inModelsDir(m, inherited), inherited
		info, isProjector := s.modelFiles.Read(inherited)
		if !known || !isProjector {
			break
		}
		if fit, why := modelinfo.ProjectorFit(file, info); fit == modelinfo.FitNo {
			none := ""
			projector = &none
			draft.Projector, draft.ProjectorPath = "", ""
			draft.ProjectorNote = fmt.Sprintf("%s loads the projector %s, which does not fit this file (%s), so the new model is written without it.", from.ID, filepath.Base(inherited), why)
		}
	}
	if draft.Projector != "" {
		draft.ProjectorPath = ""
	}

	copiedSize, sized := diskSize(from.file)
	capacities := map[string]int{}
	estimated, copied := true, true
	for _, c := range from.Capacities {
		d := apiDraftCapacity{Pool: c.Pool, Value: c.Value, Copied: c.Value}
		if sized && len(from.Capacities) == 1 {
			d.Estimate = estimateCapacity(c.Value, size, copiedSize)
		}
		if d.Estimate > 0 {
			d.Value = d.Estimate
		}
		if v, set := req.Capacities[c.Pool]; set {
			d.Value = v
		}
		estimated = estimated && d.Estimate > 0 && d.Value == d.Estimate
		copied = copied && d.Value == d.Copied
		capacities[c.Pool] = d.Value
		draft.Capacities = append(draft.Capacities, d)
	}
	for pool, v := range req.Capacities {
		if _, declared := capacities[pool]; !declared {
			capacities[pool] = v // refused below, with the reason
		}
	}
	note := "set when the model was added, not measured"
	switch {
	case estimated:
		note = "estimated from " + from.ID + " by file size, not measured"
	case copied:
		note = "copied from " + from.ID + ", not measured"
	}

	added, err := editor.AddModel(configedit.Addition{
		ID:           draft.ID,
		From:         from.ID,
		Name:         draft.Name,
		Description:  draft.Description,
		ModelArg:     arg,
		Capacities:   capacities,
		CapacityNote: note,
		TTL:          req.TTL,
		Options:      req.Options,
		Projector:    projector,
		Components:   components,
		Check: func(model config.ModelConfig) error {
			got, _ := configedit.ModelArg(model.Cmd)
			if filepath.Clean(got) != abs {
				return fmt.Errorf("the copied cmd would load %q, not %s", got, abs)
			}
			if wantProjector != "" {
				if err := projectorCheck(wantProjector)(model); err != nil {
					return err
				}
			}
			return componentsCheck(componentLoads)(model)
		},
	}, write)
	if err != nil {
		refused := errors.Is(err, configedit.ErrInvalidModel) || errors.Is(err, configedit.ErrModelExists) || errors.Is(err, configedit.ErrUnsupported)
		if write || !refused {
			return draft, err
		}
		draft.Problem = err.Error()
		return draft, nil
	}
	draft.Source, draft.Block = added.Source, added.Block
	return draft, nil
}

// modelEditError answers a request to change the models in the config that
// failed.
func (s *Server) modelEditError(w http.ResponseWriter, r *http.Request, what string, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, modeldl.ErrInvalid), errors.Is(err, configedit.ErrInvalidModel):
		status = http.StatusBadRequest
	case errors.Is(err, modeldl.ErrNotFound), errors.Is(err, configedit.ErrModelNotFound):
		status = http.StatusNotFound
	case errors.Is(err, modeldl.ErrConflict), errors.Is(err, configedit.ErrModelExists):
		status = http.StatusConflict
	case errors.Is(err, modeldl.ErrAccess):
		status = http.StatusForbidden
	case errors.Is(err, configedit.ErrUnsupported):
		status = http.StatusUnprocessableEntity
	default:
		s.logs.ProxyLogs.Warnf("failed to %s: %v", what, err)
	}
	swaputil.SendResponse(w, r, status, err.Error())
}

func (s *Server) addModel(w http.ResponseWriter, r *http.Request, write bool) {
	m, editor := s.downloads.Load(), s.configEditor.Load()
	if m == nil {
		swaputil.SendResponse(w, r, http.StatusForbidden, downloadsDisabled)
		return
	}
	if editor == nil {
		swaputil.SendResponse(w, r, http.StatusForbidden, configEditDisabled)
		return
	}
	var req apiAddModel
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || req.File == "" {
		swaputil.SendResponse(w, r, http.StatusBadRequest, `expected a JSON body like {"file": "model.gguf", "from": "a-model-id"}`)
		return
	}

	draft, err := s.draftModel(m, editor, req, write)
	if err != nil {
		s.modelEditError(w, r, "add a model", err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if write {
		s.logs.ProxyLogs.Infof("config: added model %s for %s to %s, copied from %s", draft.ID, draft.File, draft.Source, draft.From)
		w.WriteHeader(http.StatusCreated)
	}
	json.NewEncoder(w).Encode(draft)
}

func (s *Server) handleAPIDraftModel(w http.ResponseWriter, r *http.Request) {
	s.addModel(w, r, false)
}

func (s *Server) handleAPIAddModel(w http.ResponseWriter, r *http.Request) {
	s.addModel(w, r, true)
}
