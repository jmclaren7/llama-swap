package configedit

import (
	"fmt"
	"net/url"
	"reflect"
	"regexp"
	"strings"

	"github.com/mostlygeek/llama-swap/internal/config"
	"github.com/mostlygeek/llama-swap/internal/modelinfo"
)

// Settings is how a model is written in the config, for an editor to start
// from.
type Settings struct {
	ID     string `json:"id"`
	Source string `json:"source"`
	// Block is the model's text in Source.
	Block string `json:"block"`
	// Editable is false for a model written in a way this package does not
	// change; Reason then says why.
	Editable    bool       `json:"editable"`
	Reason      string     `json:"reason,omitempty"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	TTL         int        `json:"ttl"`
	Capacities  []Capacity `json:"capacities"`
	// Options are the options of the model's server that the cmd sets, by
	// catalog key.
	Options map[string]string `json:"options"`
	// Projector is the vision projector the cmd loads, macros expanded, or
	// "" when it loads none.
	Projector string `json:"projector"`
	// Engine is the server the cmd runs, which decides the options it takes.
	Engine string `json:"engine"`
	// Components are the files an image model's cmd loads beside its
	// diffusion model, macros expanded.
	Components []modelinfo.Component `json:"components"`
}

// Update changes a model in place. A nil field is left as it is.
type Update struct {
	ID          string
	Name        *string
	Description *string
	TTL         *int
	// Capacities sets values pool by pool. CapacityNote becomes the comment
	// on each line whose value changes.
	Capacities   map[string]int
	CapacityNote string
	// Options sets options from the modelinfo catalog of the model's server
	// in the cmd. An empty value takes the argument out.
	Options map[string]string
	// Projector is the vision projector's path as it goes into the cmd. Nil
	// leaves the cmd's projector, "" takes it out.
	Projector *string
	// Components sets the files an image model loads beside its diffusion
	// model, by modelinfo component role, to a path as it goes into the cmd.
	// "" takes one out.
	Components map[string]string
	// Check sees the model as the loader produced it, before anything is
	// written.
	Check func(config.ModelConfig) error
}

// Changed is the outcome of an update or a removal.
type Changed struct {
	ID     string `json:"id"`
	Source string `json:"source"`
	// Before and After are the model's text in Source. After is empty for a
	// removal.
	Before string `json:"before"`
	After  string `json:"after"`
	// Changed is false when the request asked for what is already there.
	Changed bool `json:"changed"`

	// data is the whole of Source as the change writes it.
	data []byte
}

// Replacing is the source files with the change in them, for
// config.LoadConfigSourcesWith. It is empty when nothing changes.
func (c Changed) Replacing() map[string][]byte {
	if c.data == nil {
		return nil
	}
	return map[string][]byte{c.Source: c.data}
}

func (b *block) text() string {
	lines := make([]string, 0, b.end-b.keyLine)
	for _, line := range b.f.lines[b.keyLine:b.end] {
		lines = append(lines, strings.TrimRight(line, "\r\n"))
	}
	return strings.Join(lines, "\n")
}

// ModelSettings reads a model's block.
func (e *Editor) ModelSettings(id string) (Settings, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	cfg, err := config.LoadConfigSources(e.ConfigPath, e.ConfigDir)
	if err != nil {
		return Settings{}, fmt.Errorf("%w: the config on disk does not load: %v", ErrUnsupported, err)
	}
	files, err := e.load()
	if err != nil {
		return Settings{}, err
	}
	f, _, _, err := findModel(files, id)
	if err != nil {
		return Settings{}, err
	}
	model := cfg.Models[id]
	s := Settings{
		ID: id, Source: f.path, Name: model.Name, Description: model.Description,
		TTL: model.UnloadAfter, Capacities: []Capacity{}, Options: map[string]string{},
		Engine: engineOf(model.Cmd), Components: []modelinfo.Component{},
	}
	args := modelinfo.ParseCmd(model.Cmd)
	if options := args.Options(); options != nil {
		s.Options = options
	}
	if components := args.Components(); components != nil {
		s.Components = components
	}
	s.Projector, _ = ProjectorArg(model.Cmd)
	b, err := findBlock(files, id)
	if err != nil {
		s.Reason = err.Error()
		return s, nil
	}
	s.Block = b.text()
	segs, err := b.segments()
	if err != nil {
		s.Reason = err.Error()
		return s, nil
	}
	for _, seg := range segs {
		if seg.key != "capacities" {
			continue
		}
		if s.Capacities, err = b.capacities(seg); err != nil {
			s.Capacities = []Capacity{}
			s.Reason = err.Error()
			return s, nil
		}
	}
	s.Editable = true
	return s, nil
}

// portless returns a model with the port a ${PORT} macro was filled with
// taken out. Ports are handed out in model-ID order, so an edit that adds or
// removes a model renumbers models it did not touch.
func portless(mc config.ModelConfig) config.ModelConfig {
	u, err := url.Parse(mc.Proxy)
	if err != nil || u.Port() == "" {
		return mc
	}
	port := regexp.MustCompile(`\b` + regexp.QuoteMeta(u.Port()) + `\b`)
	mc.Cmd = port.ReplaceAllString(mc.Cmd, "${PORT}")
	mc.CmdStop = port.ReplaceAllString(mc.CmdStop, "${PORT}")
	mc.Proxy = port.ReplaceAllString(mc.Proxy, "${PORT}")
	mc.CheckEndpoint = port.ReplaceAllString(mc.CheckEndpoint, "${PORT}")
	return mc
}

// othersUnchanged confirms that an edit to one model left every other model
// as it was.
func othersUnchanged(before, after config.Config, id string) error {
	for other, was := range before.Models {
		if other == id {
			continue
		}
		now, found := after.Models[other]
		if !found {
			return fmt.Errorf("internal error: the edit would have removed model %q", other)
		}
		if !reflect.DeepEqual(portless(was), portless(now)) {
			return fmt.Errorf("internal error: the edit would have changed model %q", other)
		}
	}
	for other := range after.Models {
		if _, found := before.Models[other]; !found && other != id {
			return fmt.Errorf("internal error: the edit would have added model %q", other)
		}
	}
	return nil
}

// UpdateModel rewrites a model's block where it stands. With write unset it
// stops after every check and returns the text it would have written.
func (e *Editor) UpdateModel(u Update, write bool) (Changed, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	for what, label := range map[string]*string{"name": u.Name, "description": u.Description} {
		limit := 1000
		if what == "name" {
			limit = 200
		}
		if label != nil {
			if err := checkLabel(what, *label, limit); err != nil {
				return Changed{}, err
			}
		}
	}
	if err := checkLabel("capacity note", u.CapacityNote, 200); err != nil {
		return Changed{}, err
	}
	if err := checkSettings(u.Capacities, u.TTL); err != nil {
		return Changed{}, err
	}
	before, err := config.LoadConfigSources(e.ConfigPath, e.ConfigDir)
	if err != nil {
		return Changed{}, fmt.Errorf("%w: the config on disk does not load, fix it first: %v", ErrUnsupported, err)
	}
	engine := engineOf(before.Models[u.ID].Cmd)
	options, err := normalizeOptions(u.Options, engine)
	if err != nil {
		return Changed{}, err
	}
	if err := checkFileArguments(engine, u.Projector, u.Components); err != nil {
		return Changed{}, err
	}
	files, err := e.load()
	if err != nil {
		return Changed{}, err
	}
	b, err := findBlock(files, u.ID)
	if err != nil {
		return Changed{}, err
	}
	body, err := b.apply(rewrite{
		id: u.ID, name: u.Name, description: u.Description, capacities: u.Capacities,
		capacityNote: u.CapacityNote, scalars: ttlScalar(u.TTL), options: options, projector: u.Projector,
		components: u.Components,
	})
	if err != nil {
		return Changed{}, err
	}

	f := b.f
	out := Changed{ID: u.ID, Source: f.path, Before: b.text()}
	text := []string{strings.TrimRight(f.lines[b.keyLine], "\r\n")}
	insert := make([]string, 0, len(body))
	for _, line := range body {
		if line != "" {
			line = b.indent + line
		}
		text = append(text, line)
		insert = append(insert, f.eol(line))
	}
	out.After = strings.Join(text, "\n")
	out.Changed = out.After != out.Before
	if !out.Changed {
		// Nothing to write, but the request may still not be met: a macro
		// can supply what the model's own lines do not.
		cmd := before.Models[u.ID].Cmd
		if err := checkOptions(cmd, options); err != nil {
			return Changed{}, fmt.Errorf("%w: %v", ErrUnsupported, err)
		}
		if err := checkProjector(cmd, u.Projector); err != nil {
			return Changed{}, fmt.Errorf("%w: %v", ErrUnsupported, err)
		}
		if err := checkComponents(cmd, u.Components); err != nil {
			return Changed{}, fmt.Errorf("%w: %v", ErrUnsupported, err)
		}
		return out, nil
	}
	f.apply([]edit{{line: b.keyLine + 1, remove: b.end - b.keyLine - 1, insert: insert}})
	data := f.text()

	after, err := config.LoadConfigSourcesWith(e.ConfigPath, e.ConfigDir, map[string][]byte{f.path: data})
	if err != nil {
		return Changed{}, fmt.Errorf("%w: the config would not load with the change: %v", ErrInvalidModel, err)
	}
	if err := othersUnchanged(before, after, u.ID); err != nil {
		return Changed{}, err
	}
	model, found := after.Models[u.ID]
	if !found {
		return Changed{}, fmt.Errorf("internal error: model %q does not read back", u.ID)
	}
	if err := checkOptions(model.Cmd, options); err != nil {
		return Changed{}, fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	if err := checkProjector(model.Cmd, u.Projector); err != nil {
		return Changed{}, fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	if err := checkComponents(model.Cmd, u.Components); err != nil {
		return Changed{}, fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	if u.Check != nil {
		if err := u.Check(model); err != nil {
			return Changed{}, fmt.Errorf("%w: %v", ErrUnsupported, err)
		}
	}
	switch {
	case u.Name != nil && model.Name != *u.Name:
		err = fmt.Errorf("the name reads back as %q", model.Name)
	case u.Description != nil && model.Description != *u.Description:
		err = fmt.Errorf("the description reads back as %q", model.Description)
	case u.TTL != nil && model.UnloadAfter != *u.TTL:
		err = fmt.Errorf("ttl reads back as %d", model.UnloadAfter)
	}
	for pool, want := range u.Capacities {
		if got := model.Capacities[pool]; err == nil && got != int64(want) {
			err = fmt.Errorf("the capacity in pool %q reads back as %d", pool, got)
		}
	}
	if err != nil {
		return Changed{}, fmt.Errorf("%w: %v", ErrUnsupported, err)
	}

	out.data = data
	if !write {
		return out, nil
	}
	if err := writeFile(f.path, data); err != nil {
		return Changed{}, err
	}
	if !e.Watching && e.Reload != nil {
		go e.Reload()
	}
	return out, nil
}

// RemoveModel takes a model's block out of the config. The model's file is
// left where it is. With write unset it stops after every check.
func (e *Editor) RemoveModel(id string, write bool) (Changed, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	before, err := config.LoadConfigSources(e.ConfigPath, e.ConfigDir)
	if err != nil {
		return Changed{}, fmt.Errorf("%w: the config on disk does not load, fix it first: %v", ErrUnsupported, err)
	}
	files, err := e.load()
	if err != nil {
		return Changed{}, err
	}
	b, err := findBlock(files, id)
	if err != nil {
		return Changed{}, err
	}
	f := b.f
	out := Changed{ID: id, Source: f.path, Before: b.text(), Changed: true}

	// Models are set apart by blank lines. Taking the one in front along
	// keeps the gap between the neighbours at what it was.
	blank := func(i int) bool { return i >= len(f.lines) || strings.TrimSpace(f.lines[i]) == "" }
	start := b.keyLine
	if start > 0 && blank(start-1) && blank(b.end) {
		start--
	}
	f.apply([]edit{{line: start, remove: b.end - start}})
	data := f.text()

	after, err := config.LoadConfigSourcesWith(e.ConfigPath, e.ConfigDir, map[string][]byte{f.path: data})
	if err != nil {
		return Changed{}, fmt.Errorf("%w: the config would not load without model %q, something else in it refers to the model: %v", ErrInvalidModel, id, err)
	}
	if _, found := after.Models[id]; found {
		return Changed{}, fmt.Errorf("internal error: model %q is still there after the edit", id)
	}
	if err := othersUnchanged(before, after, id); err != nil {
		return Changed{}, err
	}

	out.data = data
	if !write {
		return out, nil
	}
	if err := writeFile(f.path, data); err != nil {
		return Changed{}, err
	}
	if !e.Watching && e.Reload != nil {
		go e.Reload()
	}
	return out, nil
}
