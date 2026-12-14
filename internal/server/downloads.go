package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"

	"github.com/mostlygeek/llama-swap/internal/modeldl"
	"github.com/mostlygeek/llama-swap/internal/modelinfo"
	"github.com/mostlygeek/llama-swap/internal/swaputil"
)

const downloadsDisabled = "downloads are off; start llama-swap with -models-dir <directory> to allow them"

// SetDownloads lets the API download into, list and delete from the models
// directory. Downloads outlive config reloads, so the caller passes the same
// manager to each server it builds.
func (s *Server) SetDownloads(m *modeldl.Manager) {
	s.downloads.Store(m)
}

type apiLocalFile struct {
	modeldl.LocalFile
	// UsedBy lists the models whose cmd names this file.
	UsedBy []string `json:"used_by"`
	// Info is what a finished GGUF file says about itself. A split GGUF
	// carries it on its first part.
	Info *modelinfo.File `json:"info,omitempty"`
}

type apiDownloads struct {
	Enabled bool   `json:"enabled"`
	Reason  string `json:"reason,omitempty"`
	Dir     string `json:"dir,omitempty"`
	// FreeBytes is absent where the platform does not report it.
	FreeBytes *uint64 `json:"free_bytes,omitempty"`
	// HasToken tells the UI whether a gated repo can work at all.
	HasToken bool `json:"has_token"`
	// CanAdd reports that a listed file can be added to the config as a
	// model, which takes -edit-config as well.
	CanAdd bool           `json:"can_add"`
	Jobs   []modeldl.Job  `json:"jobs"`
	Files  []apiLocalFile `json:"files"`
}

// modelsUsing returns the models whose cmd contains path. A split GGUF is
// loaded by naming its first part, so the other parts count as used with it.
func (s *Server) modelsUsing(m *modeldl.Manager, rel string) []string {
	paths := []string{m.Abs(rel)}
	if first := modeldl.FirstPart(rel); first != rel {
		paths = append(paths, m.Abs(first))
	}
	used := []string{}
	for id, model := range s.cfg.Models {
		for _, p := range paths {
			if strings.Contains(model.Cmd, p) {
				used = append(used, id)
				break
			}
		}
	}
	sort.Strings(used)
	return used
}

func (s *Server) downloadError(w http.ResponseWriter, r *http.Request, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, modeldl.ErrInvalid):
		status = http.StatusBadRequest
	case errors.Is(err, modeldl.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, modeldl.ErrAccess):
		status = http.StatusForbidden
	case errors.Is(err, modeldl.ErrConflict):
		status = http.StatusConflict
	case errors.Is(err, modeldl.ErrNoSpace):
		status = http.StatusInsufficientStorage
	case errors.Is(err, modeldl.ErrUnreachable):
		status = http.StatusBadGateway
	default:
		s.logs.ProxyLogs.Warnf("downloads: %v", err)
	}
	swaputil.SendResponse(w, r, status, err.Error())
}

func (s *Server) handleAPIDownloads(w http.ResponseWriter, r *http.Request) {
	m := s.downloads.Load()
	if m == nil {
		writeJSON(w, apiDownloads{Reason: downloadsDisabled, Jobs: []modeldl.Job{}, Files: []apiLocalFile{}})
		return
	}
	// Before the files, so that a job reported as done has its file listed.
	jobs := m.Jobs()
	files, err := m.Files()
	if err != nil {
		s.downloadError(w, r, err)
		return
	}
	out := apiDownloads{
		Enabled: true, Dir: m.Dir(), HasToken: m.HasToken(), CanAdd: s.configEditor.Load() != nil,
		Jobs: jobs, Files: make([]apiLocalFile, 0, len(files)),
	}
	if free, ok := m.FreeBytes(); ok {
		out.FreeBytes = &free
	}
	for _, f := range files {
		file := apiLocalFile{LocalFile: f, UsedBy: s.modelsUsing(m, f.Path)}
		if !f.Partial && !f.Busy && modeldl.FirstPart(f.Path) == f.Path {
			if info, ok := s.modelFiles.Read(m.Abs(f.Path)); ok {
				file.Info = &info
			}
		}
		out.Files = append(out.Files, file)
	}
	writeJSON(w, out)
}

func (s *Server) handleAPIDownloadsRepo(w http.ResponseWriter, r *http.Request) {
	m := s.downloads.Load()
	if m == nil {
		swaputil.SendResponse(w, r, http.StatusForbidden, downloadsDisabled)
		return
	}
	listing, err := m.Lookup(r.Context(), r.URL.Query().Get("repo"))
	if err != nil {
		s.downloadError(w, r, err)
		return
	}
	writeJSON(w, listing)
}

func (s *Server) handleAPIStartDownload(w http.ResponseWriter, r *http.Request) {
	m := s.downloads.Load()
	if m == nil {
		swaputil.SendResponse(w, r, http.StatusForbidden, downloadsDisabled)
		return
	}
	var req modeldl.StartRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		swaputil.SendResponse(w, r, http.StatusBadRequest, `expected a JSON body like {"repo": "owner/name", "files": ["model.gguf"]}`)
		return
	}
	job, err := m.Start(r.Context(), req)
	if err != nil {
		s.downloadError(w, r, err)
		return
	}
	s.logs.ProxyLogs.Infof("downloads: queued %s from %s@%s", job.Name, job.Repo, job.Commit)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	json.NewEncoder(w).Encode(job)
}

func (s *Server) handleAPIRemoveDownload(w http.ResponseWriter, r *http.Request) {
	m := s.downloads.Load()
	if m == nil {
		swaputil.SendResponse(w, r, http.StatusForbidden, downloadsDisabled)
		return
	}
	if err := m.Remove(r.PathValue("id")); err != nil {
		s.downloadError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAPIDeleteModelFile(w http.ResponseWriter, r *http.Request) {
	m := s.downloads.Load()
	if m == nil {
		swaputil.SendResponse(w, r, http.StatusForbidden, downloadsDisabled)
		return
	}
	rel := r.PathValue("path")
	if used := s.modelsUsing(m, rel); len(used) > 0 && r.URL.Query().Get("force") != "true" {
		swaputil.SendResponse(w, r, http.StatusConflict, rel+" is used by "+strings.Join(used, ", ")+"; remove it from the config first, or delete with force=true")
		return
	}
	if err := m.DeleteFile(rel); err != nil {
		s.downloadError(w, r, err)
		return
	}
	s.logs.ProxyLogs.Infof("downloads: deleted %s", rel)
	w.WriteHeader(http.StatusNoContent)
}
