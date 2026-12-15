package router

import (
	"context"
	"reflect"
	"sort"
	"sync/atomic"

	"github.com/mostlygeek/llama-swap/internal/config"
	"github.com/mostlygeek/llama-swap/internal/logmon"
	"github.com/mostlygeek/llama-swap/internal/process"
)

// A config reload builds a new router and shuts the old one down. Without a
// Handover that stops every model, even when the edit was another model's
// description. With one, the new router takes over each process whose own
// settings did not change, running or not, and the old router leaves those
// running when it shuts down.
//
// Every process has a context of its own rather than one per router, so that
// cancelling the old router's processes does not reach the ones it handed on.

// Option configures a local router as it is built.
type Option func(*baseRouter)

// WithHandover lets the router take over the processes h offers. A nil h
// does nothing.
func WithHandover(h *Handover) Option {
	return func(b *baseRouter) { b.carry.from = h }
}

// Handover is what a router being replaced offers the router replacing it.
// It is made by HandoverTo, read by the new router's constructor, and takes
// effect with Commit. One that is not committed changes nothing.
type Handover struct {
	from   *baseRouter
	offers map[string]offer
	stops  []string
	// taken is written by the constructor that adopts, on the goroutine
	// that later calls Commit.
	taken map[string]bool
}

type offer struct {
	p    process.Process
	conf config.ModelConfig
	life context.CancelFunc
}

// carry is a baseRouter's side of handovers.
type carry struct {
	// from is the handover this router may adopt from while it is built.
	from *Handover
	// confs is the model config each process was made or adopted with.
	confs map[string]config.ModelConfig
	// lives cancels the context of each process this router made.
	lives map[string]context.CancelFunc
	// adopted cancels the context of each process it took over. They are
	// apart because a constructor that fails must leave those alone: they
	// still belong to the router being replaced.
	adopted map[string]context.CancelFunc
	// handedOff names the processes the next router took over, once that is
	// committed. They are not stopped when this router shuts down.
	handedOff atomic.Pointer[map[string]bool]
}

func (b *baseRouter) apply(opts []Option) {
	for _, opt := range opts {
		opt(b)
	}
}

// newProcess adopts the process for id from the handover when its settings
// are the same, and otherwise makes a new one.
func (b *baseRouter) newProcess(id string, conf config.ModelConfig, logs *logmon.Group) (process.Process, error) {
	if b.carry.confs == nil {
		b.carry.confs = map[string]config.ModelConfig{}
		b.carry.lives = map[string]context.CancelFunc{}
		b.carry.adopted = map[string]context.CancelFunc{}
	}
	if h := b.carry.from; h != nil {
		if o, ok := h.offers[id]; ok && sameProcess(o.conf, conf) {
			if h.taken == nil {
				h.taken = map[string]bool{}
			}
			h.taken[id] = true
			b.carry.confs[id] = conf
			b.carry.adopted[id] = o.life
			return o.p, nil
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	p, err := process.New(ctx, id, conf, logmon.NewWriter(logs.UpstreamLogs), logs.ProxyLogs)
	if err != nil {
		cancel()
		return nil, err
	}
	b.carry.confs[id] = conf
	b.carry.lives[id] = cancel
	return p, nil
}

// abandon tears down a router whose constructor failed. Processes it took
// over are left to the router that offered them.
func (b *baseRouter) abandon() {
	b.shutdownFn()
	b.procCancel()
	for _, cancel := range b.carry.lives {
		cancel()
	}
}

// handedOff reports whether the next router took over the process for id.
func (b *baseRouter) handedOff(id string) bool {
	m := b.carry.handedOff.Load()
	return m != nil && (*m)[id]
}

// endLives cancels the contexts of the processes this router still owns,
// after they have been stopped.
func (b *baseRouter) endLives() {
	for _, lives := range []map[string]context.CancelFunc{b.carry.lives, b.carry.adopted} {
		for id, cancel := range lives {
			if !b.handedOff(id) {
				cancel()
			}
		}
	}
}

// HandoverTo offers the next router, built from next, every process whose
// settings next leaves as they are. It starts and stops nothing, so it also
// answers what a config change would stop, through Stops.
func (b *baseRouter) HandoverTo(next config.Config) *Handover {
	h := &Handover{from: b, offers: map[string]offer{}}
	for id, p := range b.processes {
		conf, made := b.carry.confs[id]
		nextConf, kept := next.Models[id]
		if made && kept && sameProcess(conf, nextConf) {
			life := b.carry.lives[id]
			if life == nil {
				life = b.carry.adopted[id]
			}
			h.offers[id] = offer{p: p, conf: conf, life: life}
			continue
		}
		switch p.State() {
		case process.StateStopped, process.StateShutdown:
		default:
			h.stops = append(h.stops, id)
		}
	}
	sort.Strings(h.stops)
	return h
}

// Stops lists the models that are loaded, or loading or stopping, and that
// the change would stop, because their settings change or they are gone.
func (h *Handover) Stops() []string {
	if h == nil {
		return nil
	}
	return h.stops
}

// Commit makes the handover final: the router being replaced will leave the
// processes the new router took over running when it shuts down. Call it
// once the new router is built and before the old one is shut down.
//
// A request the old router is still serving keeps going on a process that
// was handed on. The new router does not count it, so it could stop that
// process to make room for another model before the request ends.
func (h *Handover) Commit() {
	if h == nil || h.from == nil {
		return
	}
	if len(h.taken) > 0 {
		taken := h.taken
		h.from.carry.handedOff.Store(&taken)
	}
	// The new router keeps h. Without this it would keep the old router too,
	// which keeps the one before it, and so on for every reload.
	h.from = nil
	h.offers = nil
}

// sameProcess reports whether a process made with a can serve as one made
// with b. It compares everything but the fields llama-swap reads elsewhere,
// from the config of the moment, so that a field added to ModelConfig later
// counts as a change until someone decides otherwise.
//
// useModelName and capabilities.disableAuto count: what is found out about
// the upstream depends on them, and that happens only when it starts.
func sameProcess(a, b config.ModelConfig) bool {
	return reflect.DeepEqual(processPart(a), processPart(b))
}

func processPart(m config.ModelConfig) config.ModelConfig {
	m.Aliases = nil
	m.Unlisted = false
	m.Capacities = nil
	m.EvictCost = 0
	m.Name = ""
	m.Description = ""
	m.ConcurrencyLimit = 0
	m.Filters = config.ModelFilters{}
	m.Macros = nil
	m.Metadata = nil
	m.SendLoadingState = nil
	m.Capabilities = config.ModelCapConfig{DisableAuto: m.Capabilities.DisableAuto}
	m.HealthCheckTimeout = 0
	return m
}
