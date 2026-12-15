package server

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"time"

	"github.com/mostlygeek/llama-swap/internal/config"
	"github.com/mostlygeek/llama-swap/internal/configedit"
	"github.com/mostlygeek/llama-swap/internal/engines"
	"github.com/mostlygeek/llama-swap/internal/modeldl"
	"github.com/mostlygeek/llama-swap/internal/modelinfo"
)

// findLlamaServers is a variable so that tests do not depend on the machine.
var findLlamaServers = engines.LlamaServers

// noLlamaServer says what to do when there is neither a model to copy nor a
// server to start a new one with.
func (s *Server) noLlamaServer() string {
	const missing = "there is no model to copy yet, and llama-server was not found on this machine. "
	if m := s.llamaManager(); m != nil && m.Supported() == "" {
		return missing + "Install llama.cpp on the Engines page, or write the first model by hand"
	}
	return missing + "Install llama.cpp (https://github.com/ggml-org/llama.cpp/releases) so that llama-server is on the PATH of the account llama-swap runs as, or write the first model by hand"
}

// runsOnLlamaServer reports whether a file can be a new model's without
// another model saying how to run it. The other kinds need more than a file.
func runsOnLlamaServer(file modelinfo.File, known bool) bool {
	return known && (file.Kind == modelinfo.KindModel || file.Kind == modelinfo.KindEmbedding)
}

// draftNewModel is draftModel for a model that is not a copy: it runs a
// llama-server found on this machine with that server's defaults and the
// options asked for.
func (s *Server) draftNewModel(m *modeldl.Manager, editor *configedit.Editor, req apiAddModel, draft apiModelDraft, file modelinfo.File, write bool) (apiModelDraft, error) {
	if !slices.Contains(draft.Servers, req.Server) {
		return draft, fmt.Errorf("%w: %q is not a llama-server found on this machine", configedit.ErrInvalidModel, req.Server)
	}
	draft.From, draft.Server, draft.Engine = "", req.Server, modelinfo.EngineLlama
	draft.Description = fmt.Sprintf("Added from the web UI on %s.", time.Now().Format("2006-01-02"))
	if req.Description != nil {
		draft.Description = *req.Description
	}

	abs := m.Abs(req.File)
	if choices, err := s.projectorChoices(m, abs); err == nil {
		draft.Projectors = choices
	}
	var projector *string
	wantProjector := ""
	if req.Projector != nil && *req.Projector != "" {
		written, loads, err := s.projectorArg(m, *req.Projector, abs, abs)
		if err != nil {
			return draft, err
		}
		projector, wantProjector = &written, loads
		draft.Projector = *req.Projector
	}

	var pools []string
	if router := s.cfg.Routing.Router; router.Use == "capacity" && router.Settings.Capacity != nil {
		pools = slices.Sorted(maps.Keys(router.Settings.Capacity.Pools))
	}
	capacities := maps.Clone(req.Capacities)
	if capacities == nil {
		capacities = map[string]int{}
	}
	note, declared := "set when the model was added, not measured", false
	for _, pool := range pools {
		d := apiDraftCapacity{Pool: pool}
		// The file's size is the least a model takes. With several pools
		// there is no telling which one it draws on.
		if len(pools) == 1 {
			d.Estimate = estimateCapacity(0, draft.Size+draft.Size/10, 0)
			d.Value = d.Estimate
		}
		if v, set := req.Capacities[pool]; set {
			d.Value = v
		}
		if d.Estimate > 0 && d.Value == d.Estimate {
			note = "estimated from the file size, not measured"
		}
		declared = declared || d.Value > 0
		capacities[pool] = d.Value
		draft.Capacities = append(draft.Capacities, d)
	}
	if len(pools) > 0 && !declared {
		draft.Problem = "say how much the model takes from the pool it runs in"
		if write {
			return draft, fmt.Errorf("%w: %s", configedit.ErrInvalidModel, draft.Problem)
		}
		return draft, nil
	}

	added, err := editor.AddModel(configedit.Addition{
		ID:           draft.ID,
		Server:       &configedit.NewServer{Path: req.Server, Embedding: file.Kind == modelinfo.KindEmbedding, Pools: pools},
		Name:         draft.Name,
		Description:  draft.Description,
		ModelArg:     abs,
		Capacities:   capacities,
		CapacityNote: note,
		TTL:          req.TTL,
		Options:      req.Options,
		Projector:    projector,
		Components:   req.Components,
		Check: func(model config.ModelConfig) error {
			got, _ := configedit.ModelArg(model.Cmd)
			if filepath.Clean(got) != abs {
				return fmt.Errorf("the cmd would load %q, not %s", got, abs)
			}
			if wantProjector != "" {
				return projectorCheck(wantProjector)(model)
			}
			return nil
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
