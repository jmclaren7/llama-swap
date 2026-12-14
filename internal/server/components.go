package server

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/mostlygeek/llama-swap/internal/config"
	"github.com/mostlygeek/llama-swap/internal/modeldl"
	"github.com/mostlygeek/llama-swap/internal/modelinfo"
)

const componentsDisabled = "choosing a model's files needs the models directory; start llama-swap with -models-dir <directory>"

// apiComponentSlot is one kind of file an image model loads beside its
// diffusion model, and the file its cmd names for it.
type apiComponentSlot struct {
	Role  string `json:"role"`
	Label string `json:"label"`
	// Path is the file the cmd names, macros expanded, or "" for none.
	Path string `json:"path"`
	// Current is Path relative to the models directory. It is "" when the
	// cmd names no file, and when it names one from somewhere else.
	Current string `json:"current"`
}

// apiComponentFile is a file in the models directory a slot can be set to.
type apiComponentFile struct {
	File string `json:"file"`
	Size int64  `json:"size"`
}

// componentFiles lists the finished files in the models directory that can
// be a component: GGUF and safetensors files that are neither projectors nor
// audio.cpp models. What a file is for cannot be read from it, so every such
// file is listed.
func (s *Server) componentFiles(m *modeldl.Manager) ([]apiComponentFile, error) {
	files, err := m.Files()
	if err != nil {
		return nil, err
	}
	out := []apiComponentFile{}
	for _, f := range files {
		name := strings.ToLower(f.Path)
		if f.Partial || f.Busy || modeldl.FirstPart(f.Path) != f.Path {
			continue
		}
		if !strings.HasSuffix(name, ".gguf") && !strings.HasSuffix(name, ".safetensors") {
			continue
		}
		if info, ok := s.modelFiles.Read(m.Abs(f.Path)); ok && (info.Kind == modelinfo.KindProjector || info.Kind == modelinfo.KindAudio) {
			continue
		}
		out = append(out, apiComponentFile{File: f.Path, Size: f.Size})
	}
	return out, nil
}

// componentSlots returns the slots to show for an image model's cmd: the
// VAE and the text encoder always, the others when the cmd fills them.
// overrides replaces what the cmd names, by role, with a full path or "".
func componentSlots(m *modeldl.Manager, cmd string, overrides map[string]string) []apiComponentSlot {
	named := map[string]string{}
	for _, c := range modelinfo.ParseCmd(cmd).Components() {
		named[c.Role] = c.Path
	}
	for role, path := range overrides {
		named[role] = path
	}
	out := []apiComponentSlot{}
	for _, r := range modelinfo.ComponentRoles() {
		path, set := named[r.Role]
		if !set && r.Role != "vae" && r.Role != "llm" {
			continue
		}
		slot := apiComponentSlot{Role: r.Role, Label: r.Label, Path: path}
		if m != nil {
			slot.Current = inModelsDir(m, path)
		}
		out = append(out, slot)
	}
	return out
}

// componentArgs turns the component files a request names, by role and as
// paths relative to the models directory, into what goes into the cmd of a
// model whose own file is written as modelArg and loads as modelFile. loads
// holds the full path of each file that was set, to check the result with.
func (s *Server) componentArgs(m *modeldl.Manager, wanted map[string]string, modelArg, modelFile string) (written, loads map[string]string, err error) {
	written, loads = map[string]string{}, map[string]string{}
	var files []apiComponentFile
	for role, rel := range wanted {
		if rel == "" {
			written[role] = ""
			continue
		}
		if m == nil {
			return nil, nil, errComponentsDisabled
		}
		if files == nil {
			if files, err = s.componentFiles(m); err != nil {
				return nil, nil, err
			}
		}
		found := false
		for _, f := range files {
			found = found || f.File == rel
		}
		if !found {
			return nil, nil, fmt.Errorf("%w: %q is not a finished GGUF or safetensors file in the models directory", modeldl.ErrNotFound, rel)
		}
		abs := m.Abs(rel)
		arg := abs
		if i := strings.LastIndex(modelArg, "/"); i >= 0 && filepath.Clean(filepath.Dir(modelFile)) == m.Dir() {
			arg = modelArg[:i+1] + rel
		}
		written[role], loads[role] = arg, abs
	}
	return written, loads, nil
}

var errComponentsDisabled = fmt.Errorf("%w: %s", modeldl.ErrAccess, componentsDisabled)

// componentsCheck confirms that a model as the loader produced it loads the
// component files that were set.
func componentsCheck(loads map[string]string) func(config.ModelConfig) error {
	return func(model config.ModelConfig) error {
		named := map[string]string{}
		for _, c := range modelinfo.ParseCmd(model.Cmd).Components() {
			named[c.Role] = c.Path
		}
		for role, abs := range loads {
			if filepath.Clean(named[role]) != abs {
				return fmt.Errorf("the cmd would load %q as its %s, not %s", named[role], role, abs)
			}
		}
		return nil
	}
}
