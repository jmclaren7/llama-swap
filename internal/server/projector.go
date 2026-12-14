package server

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mostlygeek/llama-swap/internal/config"
	"github.com/mostlygeek/llama-swap/internal/configedit"
	"github.com/mostlygeek/llama-swap/internal/modeldl"
	"github.com/mostlygeek/llama-swap/internal/modelinfo"
)

const projectorsDisabled = "choosing a vision projector needs the models directory; start llama-swap with -models-dir <directory>"

// apiProjectorChoice is a projector file in the models directory and how it
// fits one model.
type apiProjectorChoice struct {
	// File is relative to the models directory.
	File string `json:"file"`
	// Name is the model the projector says it was made for.
	Name string `json:"name,omitempty"`
	Size int64  `json:"size"`
	// Fit is yes, maybe or no. Note says why when it is not yes.
	Fit  string `json:"fit"`
	Note string `json:"note,omitempty"`
}

// apiProjectors is what a model can be given for image input.
type apiProjectors struct {
	// Current is the projector the cmd loads, relative to the models
	// directory. It is "" when the cmd loads none, and when it loads one
	// from somewhere else.
	Current string               `json:"current"`
	Choices []apiProjectorChoice `json:"choices"`
}

// inModelsDir returns path relative to the models directory, or "" when it
// is not inside it.
func inModelsDir(m *modeldl.Manager, path string) string {
	if path == "" {
		return ""
	}
	rel, err := filepath.Rel(m.Dir(), filepath.Clean(path))
	if err != nil || !filepath.IsLocal(rel) {
		return ""
	}
	return filepath.ToSlash(rel)
}

// projectorChoices lists the finished projector files in the models
// directory, the ones that fit the model file first.
func (s *Server) projectorChoices(m *modeldl.Manager, modelFile string) ([]apiProjectorChoice, error) {
	files, err := m.Files()
	if err != nil {
		return nil, err
	}
	model, known := s.modelFiles.Read(modelFile)
	out := []apiProjectorChoice{}
	for _, f := range files {
		if f.Partial || f.Busy || modeldl.FirstPart(f.Path) != f.Path {
			continue
		}
		info, ok := s.modelFiles.Read(m.Abs(f.Path))
		if !ok || info.Kind != modelinfo.KindProjector {
			continue
		}
		c := apiProjectorChoice{File: f.Path, Name: info.Name, Size: f.Size, Fit: modelinfo.FitMaybe}
		if known {
			c.Fit, c.Note = modelinfo.ProjectorFit(model, info)
		} else if info.Name != "" {
			c.Note = "made for " + info.Name
		}
		out = append(out, c)
	}
	rank := map[string]int{modelinfo.FitYes: 0, modelinfo.FitMaybe: 1, modelinfo.FitNo: 2}
	sort.SliceStable(out, func(i, j int) bool {
		if rank[out[i].Fit] != rank[out[j].Fit] {
			return rank[out[i].Fit] < rank[out[j].Fit]
		}
		return out[i].File < out[j].File
	})
	return out, nil
}

// projectorArg turns the projector a request names, a file in the models
// directory, into the path to write into a model's cmd. modelArg is the
// model's own file as its cmd writes it and modelFile the path that loads.
// Where the model's file is in the models directory too, the projector's
// path keeps its spelling, so a macro for the directory stays one.
func (s *Server) projectorArg(m *modeldl.Manager, rel, modelArg, modelFile string) (arg, abs string, err error) {
	choices, err := s.projectorChoices(m, modelFile)
	if err != nil {
		return "", "", err
	}
	for _, c := range choices {
		if c.File != rel {
			continue
		}
		if c.Fit == modelinfo.FitNo {
			return "", "", fmt.Errorf("%w: the projector %s does not fit this model: %s", modeldl.ErrInvalid, rel, c.Note)
		}
		abs = m.Abs(rel)
		arg = abs
		if i := strings.LastIndex(modelArg, "/"); i >= 0 && filepath.Clean(filepath.Dir(modelFile)) == m.Dir() {
			arg = modelArg[:i+1] + rel
		}
		return arg, abs, nil
	}
	return "", "", fmt.Errorf("%w: %q is not a finished vision projector file in the models directory", modeldl.ErrNotFound, rel)
}

// projectorCheck confirms that a model as the loader produced it loads the
// projector at abs.
func projectorCheck(abs string) func(config.ModelConfig) error {
	return func(model config.ModelConfig) error {
		got, _ := configedit.ProjectorArg(model.Cmd)
		if filepath.Clean(got) != abs {
			return fmt.Errorf("the cmd would load the projector %q, not %s", got, abs)
		}
		return nil
	}
}

// modelArgs returns a model's file as its cmd writes it and as it loads. The
// first is "" for a model whose block the editor does not read.
func (s *Server) modelArgs(editor *configedit.Editor, id string) (written, file string) {
	file, _ = configedit.ModelArg(s.cfg.Models[id].Cmd)
	templates, err := editor.Templates()
	if err != nil {
		return "", file
	}
	for _, t := range templates {
		if t.ID == id {
			return t.ModelArg, file
		}
	}
	return "", file
}
