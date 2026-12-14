package server

import (
	"maps"

	"github.com/mostlygeek/llama-swap/internal/config"
	"github.com/mostlygeek/llama-swap/internal/modelinfo"
)

// withAudioModelNames returns cfg with useModelName filled in for audio.cpp
// models that leave it out. audiocpp_server answers only to the ID its cmd
// gives the model, so a request through an alias has to carry that ID.
//
// A server started from a --config file can hold several models, and then the
// name in the request chooses between them.
func withAudioModelNames(cfg config.Config) config.Config {
	models := maps.Clone(cfg.Models)
	for id, mc := range models {
		args := modelinfo.ParseCmd(mc.Cmd)
		if mc.UseModelName != "" || args.Engine() != modelinfo.EngineAudio || args.Has("--config") {
			continue
		}
		if name, ok := args.Value(modelinfo.AudioModelIDFlag); ok {
			mc.UseModelName = name
			models[id] = mc
		}
	}
	cfg.Models = models
	return cfg
}
