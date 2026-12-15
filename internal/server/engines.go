package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mostlygeek/llama-swap/internal/engines"
	"github.com/mostlygeek/llama-swap/internal/hw"
	"github.com/mostlygeek/llama-swap/internal/modelinfo"
	"github.com/mostlygeek/llama-swap/internal/swaputil"
)

const enginesDisabled = "start llama-swap with -engines-dir <directory> to install inference servers from here"

// SetEngines lets the API install inference servers. Like downloads, an
// install outlives config reloads, so the caller passes the same set to each
// server it builds.
func (s *Server) SetEngines(set *engines.Set) { s.engines.Store(set) }

type apiInstalled struct {
	engines.Installed
	// UsedBy lists the models whose cmd starts this variant's server.
	UsedBy []string `json:"used_by"`
}

// apiProject is one inference server and what of it is installed.
type apiProject struct {
	Project string `json:"project"`
	// For says which models it runs: text, images or speech.
	For string `json:"for"`
	// Server is the program a model's cmd starts.
	Server string `json:"server"`
	Repo   string `json:"repo"`
	// Reason says why it cannot be installed on this machine, if it cannot.
	Reason    string         `json:"reason,omitempty"`
	Installed []apiInstalled `json:"installed"`
	// Job is the install that runs, or the last one until it is dismissed.
	Job *engines.Job `json:"job,omitempty"`
}

type apiEngines struct {
	Enabled bool   `json:"enabled"`
	Reason  string `json:"reason,omitempty"`
	Dir     string `json:"dir,omitempty"`
	// Platform is what builds are chosen for, such as linux/amd64.
	Platform  string       `json:"platform,omitempty"`
	FreeBytes *uint64      `json:"free_bytes,omitempty"`
	Projects  []apiProject `json:"projects"`
}

type apiVariant struct {
	Variant string `json:"variant"`
	Label   string `json:"label"`
	Size    int64  `json:"size"`
	// Fit says how it suits this machine: best, works or no.
	Fit  string `json:"fit"`
	Note string `json:"note"`
}

type apiRelease struct {
	Build     string       `json:"build"`
	Version   string       `json:"version,omitempty"`
	Published time.Time    `json:"published"`
	Variants  []apiVariant `json:"variants"`
}

type apiReleases struct {
	// Stable is the build to take: for llama.cpp, that of its latest version
	// release. Newest is the latest build, left out when it is the same or
	// could not be read.
	Stable apiRelease  `json:"stable"`
	Newest *apiRelease `json:"newest,omitempty"`
}

// enginesManager returns the manager of the project the request names. It
// answers the request itself when there is none.
func (s *Server) enginesManager(w http.ResponseWriter, r *http.Request) *engines.Manager {
	set := s.engines.Load()
	if set == nil {
		swaputil.SendResponse(w, r, http.StatusForbidden, enginesDisabled)
		return nil
	}
	m := set.Get(r.PathValue("project"))
	if m == nil {
		swaputil.SendResponse(w, r, http.StatusNotFound, "llama-swap installs "+projectKeys()+", not "+strconvQuote(r.PathValue("project")))
	}
	return m
}

func projectKeys() string {
	keys := make([]string, 0, len(engines.Projects))
	for _, p := range engines.Projects {
		keys = append(keys, p.Key)
	}
	return strings.Join(keys, ", ")
}

func strconvQuote(s string) string {
	if len(s) > 40 {
		s = s[:40]
	}
	return strconv.Quote(s)
}

func (s *Server) enginesError(w http.ResponseWriter, r *http.Request, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, engines.ErrInvalid):
		status = http.StatusBadRequest
	case errors.Is(err, engines.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, engines.ErrConflict):
		status = http.StatusConflict
	case errors.Is(err, engines.ErrUpstream):
		status = http.StatusBadGateway
	default:
		s.logs.ProxyLogs.Warnf("engines: %v", err)
	}
	swaputil.SendResponse(w, r, status, err.Error())
}

// modelsOnEngine lists the models whose cmd starts a program of the variant
// that server belongs to, or of only one build of it when build is set.
func (s *Server) modelsOnEngine(server, build string) []string {
	variant := filepath.Dir(filepath.Dir(server))
	used := []string{}
	for id, model := range s.cfg.Models {
		args := modelinfo.ParseCmd(model.Cmd)
		if len(args) == 0 {
			continue
		}
		if slices.ContainsFunc(buildsNamed(variant, args[0]), func(named string) bool { return build == "" || named == build }) {
			used = append(used, id)
		}
	}
	slices.Sort(used)
	return used
}

// buildsNamed returns the build directories of a variant that a cmd's
// program is in, "current" included. The program may be named relative to
// where llama-swap was started, as process_command.go runs it, or through
// links, so it is looked at as written and with every link followed.
func buildsNamed(variant, program string) []string {
	program, err := filepath.Abs(program)
	if err != nil {
		return nil
	}
	pairs := [][2]string{{variant, program}}
	if real, err := filepath.EvalSymlinks(program); err == nil {
		if dir, err := filepath.EvalSymlinks(variant); err == nil {
			pairs = append(pairs, [2]string{dir, real})
		}
	}
	var named []string
	for _, p := range pairs {
		if rel, err := filepath.Rel(p[0], p[1]); err == nil && filepath.IsLocal(rel) {
			first, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
			named = append(named, first)
		}
	}
	return named
}

func (s *Server) accelerators() []hw.Accelerator {
	if s.hardware == nil {
		return nil
	}
	return s.hardware.Accelerators
}

func (s *Server) handleAPIEngines(w http.ResponseWriter, r *http.Request) {
	set := s.engines.Load()
	if set == nil || len(set.Managers()) == 0 {
		writeJSON(w, apiEngines{Reason: enginesDisabled, Projects: []apiProject{}})
		return
	}
	first := set.Managers()[0]
	out := apiEngines{Enabled: true, Dir: set.Dir(), Platform: first.Platform(), Projects: []apiProject{}}
	if free, ok := first.FreeBytes(); ok {
		out.FreeBytes = &free
	}
	for _, m := range set.Managers() {
		p := m.Project()
		project := apiProject{Project: p.Key, For: p.For, Server: p.Server, Repo: p.Repo, Reason: m.Supported(), Installed: []apiInstalled{}}
		// Before the list, so that a job reported as done has its build in it.
		project.Job = m.Job()
		for _, v := range m.List() {
			project.Installed = append(project.Installed, apiInstalled{v, s.modelsOnEngine(v.Server, "")})
		}
		out.Projects = append(out.Projects, project)
	}
	writeJSON(w, out)
}

func (s *Server) apiRelease(offer engines.Offer) apiRelease {
	out := apiRelease{Build: offer.Build, Version: offer.Version, Published: offer.Published, Variants: []apiVariant{}}
	for _, v := range offer.Variants {
		fit, note := engines.Fit(v.Key, s.accelerators())
		out.Variants = append(out.Variants, apiVariant{Variant: v.Key, Label: engines.Label(v.Key), Size: v.Size(), Fit: fit, Note: note})
	}
	return out
}

func (s *Server) handleAPIEngineReleases(w http.ResponseWriter, r *http.Request) {
	m := s.enginesManager(w, r)
	if m == nil {
		return
	}
	stable, err := m.Stable(r.Context())
	if err != nil {
		s.enginesError(w, r, err)
		return
	}
	out := apiReleases{Stable: s.apiRelease(stable)}
	if newest, err := m.Newest(r.Context()); err != nil {
		s.logs.ProxyLogs.Warnf("engines: %v", err)
	} else if newest.Build != stable.Build {
		release := s.apiRelease(newest)
		out.Newest = &release
	}
	writeJSON(w, out)
}

// handleAPIInstallEngine installs a build. The request names a project, a
// variant and a build; where they come from is not for it to say.
func (s *Server) handleAPIInstallEngine(w http.ResponseWriter, r *http.Request) {
	m := s.enginesManager(w, r)
	if m == nil {
		return
	}
	var req struct {
		Variant string `json:"variant"`
		Build   string `json:"build"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || req.Variant == "" || req.Build == "" {
		swaputil.SendResponse(w, r, http.StatusBadRequest, `expected a JSON body like {"variant": "vulkan", "build": "b12977"}`)
		return
	}
	job, err := m.Install(r.Context(), req.Variant, req.Build)
	if err != nil {
		s.enginesError(w, r, err)
		return
	}
	s.logs.ProxyLogs.Infof("engines: installing %s %s (%s)", m.Project().Key, job.Build, job.Variant)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(job)
}

func (s *Server) handleAPIUseEngine(w http.ResponseWriter, r *http.Request) {
	m := s.enginesManager(w, r)
	if m == nil {
		return
	}
	if err := m.Use(r.PathValue("variant"), r.PathValue("build")); err != nil {
		s.enginesError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAPIRemoveEngine(w http.ResponseWriter, r *http.Request) {
	m := s.enginesManager(w, r)
	if m == nil {
		return
	}
	variant, build := r.PathValue("variant"), r.PathValue("build")
	for _, v := range m.List() {
		if v.Variant != variant {
			continue
		}
		used := s.modelsOnEngine(v.Server, build)
		if len(v.Builds) == 1 {
			used = s.modelsOnEngine(v.Server, "")
		}
		if len(used) > 0 {
			swaputil.SendResponse(w, r, http.StatusConflict, "these models run on it: "+strings.Join(used, ", ")+". Change or remove them first")
			return
		}
	}
	if err := m.Remove(variant, build); err != nil {
		s.enginesError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleAPICancelEngine stops the running install, or dismisses the last one.
func (s *Server) handleAPICancelEngine(w http.ResponseWriter, r *http.Request) {
	m := s.enginesManager(w, r)
	if m == nil {
		return
	}
	if !m.Cancel() {
		swaputil.SendResponse(w, r, http.StatusNotFound, "nothing is being installed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// llamaManager is the manager of llama.cpp builds, or nil.
func (s *Server) llamaManager() *engines.Manager {
	if set := s.engines.Load(); set != nil {
		return set.Get(engines.LlamaCpp.Key)
	}
	return nil
}

// llamaServers are the llama-server programs a new model can run: the
// installed ones first, then those found on the machine.
func (s *Server) llamaServers() []string {
	found := findLlamaServers()
	m := s.llamaManager()
	if m == nil {
		return found
	}
	out := m.Servers()
	for _, path := range found {
		if !slices.Contains(out, path) {
			out = append(out, path)
		}
	}
	return out
}
