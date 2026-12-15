package config

import "maps"

// portRecord is the port each model got for ${PORT}, and the startPort they
// were counted from. A Config carries one only when it was loaded by
// LoadConfigSourcesKeepingPorts; the other loaders leave it nil, so a Config
// built in a test compares equal to a loaded one.
type portRecord struct {
	start   int
	byModel map[string]int
}

// portAllocator hands out ${PORT} values in the order resolveConfigMacros
// asks, which is sorted model ID order. Without a plan that is upstream's
// rule: startPort, startPort+1, and so on. With one, a model the previous
// config had keeps its port, and other models get the lowest ports the
// previous config did not give out.
type portAllocator struct {
	next int
	keep map[string]int
	used map[int]bool
	got  map[string]int
	// record is unset for the loaders that keep upstream's behaviour.
	record bool
	start  int
}

func newPortAllocator(startPort int, plan *portRecord) *portAllocator {
	a := &portAllocator{next: startPort, start: startPort}
	if plan == nil {
		return a
	}
	a.record = true
	a.got = map[string]int{}
	// A different startPort means the ports were meant to move.
	if plan.start != startPort {
		return a
	}
	a.keep = plan.byModel
	a.used = map[int]bool{}
	for _, port := range plan.byModel {
		a.used[port] = true
	}
	return a
}

func (a *portAllocator) take(modelID string) int {
	port, kept := a.keep[modelID]
	if !kept {
		for a.used[a.next] {
			a.next++
		}
		port = a.next
		a.next++
	}
	if a.record {
		a.got[modelID] = port
	}
	return port
}

func (a *portAllocator) result() *portRecord {
	if !a.record {
		return nil
	}
	return &portRecord{start: a.start, byModel: a.got}
}

// Ports reports the port each model got for ${PORT}, when the config was
// loaded by LoadConfigSourcesKeepingPorts, and nil otherwise.
func (c Config) Ports() map[string]int {
	if c.ports == nil {
		return nil
	}
	return maps.Clone(c.ports.byModel)
}

// LoadConfigSourcesKeepingPorts is LoadConfigSourcesWith for a config that
// replaces prev in a running llama-swap. A model prev also had keeps the port
// ${PORT} gave it there, unless startPort changed, and other models get ports
// prev did not use. Otherwise adding or removing one model would move every
// model sorted after it to another port, and the ones running could not be
// kept. Pass an empty Config at startup: the ports are then upstream's, and
// are remembered for the next reload.
func LoadConfigSourcesKeepingPorts(configPath, configDir string, replace map[string][]byte, prev Config) (Config, error) {
	plan := prev.ports
	if plan == nil {
		plan = &portRecord{}
	}
	return loadConfigSources(configPath, configDir, replace, plan)
}
