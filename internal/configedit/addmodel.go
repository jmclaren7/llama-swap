package configedit

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/mostlygeek/llama-swap/internal/config"
	"github.com/mostlygeek/llama-swap/internal/modelinfo"
	"gopkg.in/yaml.v3"
)

var (
	ErrInvalidModel = errors.New("invalid model")
	ErrModelExists  = errors.New("model ID in use")
)

var (
	// modelArgPattern finds the model file in a cmd. It is used on the text
	// as written and on the cmd the loader produced, so both name the same
	// argument.
	modelArgPattern = regexp.MustCompile(`(?:^|\s)(?:-m|--model|--diffusion-model)(?:\s+|=)(\S+)`)
	// A value outside this set could end the argument early or start a
	// comment once it is part of a cmd.
	modelArgValue = regexp.MustCompile(`^[A-Za-z0-9._/+@=:\\${}-]+$`)
	capacityLine  = regexp.MustCompile(`^(\s*[^\s#][^#]*?:\s*)(\d+)\s*(?:#.*)?$`)
	plainKey      = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._/@+-]*$`)
)

// ModelArg returns the model file a cmd names: the value of -m or --model,
// or of --diffusion-model for an image model.
func ModelArg(cmd string) (string, bool) {
	m := modelArgPattern.FindStringSubmatch(cmd)
	if m == nil || strings.ContainsAny(m[1], `"'`) {
		return "", false
	}
	return m[1], true
}

// Capacity is one line of a model's capacities.
type Capacity struct {
	Pool  string `json:"pool"`
	Value int    `json:"value"`
}

// Template is what AddModel can copy from a model.
type Template struct {
	ID     string
	Source string
	// ModelArg is the cmd's model file as written, macros not expanded.
	ModelArg   string
	Capacities []Capacity
}

// Addition is a model to add as a copy of another model's block. Only the
// fields here differ from the copied block, so an addition cannot introduce
// a command the config does not already run.
type Addition struct {
	ID string
	// From is the model to copy. Server is used instead when it is set.
	From        string
	Server      *NewServer
	Name        string
	Description string
	// ModelArg replaces the copied cmd's model file.
	ModelArg string
	// Capacities replaces copied values pool by pool. The comments on the
	// copied lines describe another model, so they are dropped either way
	// and CapacityNote, if set, takes their place.
	Capacities   map[string]int
	CapacityNote string
	// TTL replaces the copied ttl when set.
	TTL *int
	// Options sets options from the modelinfo catalog of the copied model's
	// server in the copied cmd. An empty value takes the argument out.
	Options map[string]string
	// Projector is the vision projector's path as it goes into the cmd. Nil
	// leaves the copied cmd's projector, "" takes it out.
	Projector *string
	// Components sets the files an image model loads beside its diffusion
	// model, by modelinfo component role, to a path as it goes into the cmd.
	// "" takes one out.
	Components map[string]string
	// Check sees the new model as the loader produced it, before anything
	// is written.
	Check func(config.ModelConfig) error
}

type Added struct {
	ID     string `json:"id"`
	Source string `json:"source"`
	// Block is the text added to Source.
	Block string `json:"block"`
}

// block is a model's lines in a source file.
type block struct {
	f *sourceFile
	// keyLine is the index of the line holding the model's ID.
	keyLine   int
	keyIndent string
	indent    string
	quoted    bool
	// end is the index of the first line after the block.
	end int
	// body is the lines under the model's ID, without their indentation.
	body []string
}

type segment struct {
	key string
	// The segment is body[start:end]; start includes the comment lines
	// directly above the key.
	start, end int
	keyLine    int
	value      *yaml.Node
}

func hasAnchor(n *yaml.Node) bool {
	if n.Anchor != "" || n.Kind == yaml.AliasNode {
		return true
	}
	return slices.ContainsFunc(n.Content, hasAnchor)
}

func leadingSpaces(s string) int {
	return len(s) - len(strings.TrimLeft(s, " "))
}

func findBlock(files []*sourceFile, id string) (*block, error) {
	f, key, model, err := findModel(files, id)
	if err != nil {
		return nil, err
	}
	if model.Kind != yaml.MappingNode || model.Style&yaml.FlowStyle != 0 || len(model.Content) == 0 {
		return nil, fmt.Errorf("%w: model %q is not written as a block of keys", ErrUnsupported, id)
	}
	first := model.Content[0]
	if first.Line <= key.Line {
		return nil, fmt.Errorf("%w: the keys of model %q start on the same line as its ID", ErrUnsupported, id)
	}
	if hasAnchor(model) {
		return nil, fmt.Errorf("%w: model %q uses YAML anchors", ErrUnsupported, id)
	}

	// The block runs to the next model, or to whatever follows the models
	// mapping. Blank lines and comments no deeper than the ID in front of
	// that point belong to what comes next.
	next := len(f.lines)
	siblings := f.models.Content
	for i := 0; i+1 < len(siblings); i += 2 {
		if siblings[i] != key {
			continue
		}
		if i+2 < len(siblings) {
			next = siblings[i+2].Line - 1
		} else if f.root != nil {
			for j := 0; j+3 < len(f.root.Content); j += 2 {
				if f.root.Content[j+1] == f.models {
					next = f.root.Content[j+2].Line - 1
				}
			}
		}
	}
	end := next
	for end > key.Line {
		line := strings.TrimRight(f.lines[end-1], "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || (strings.HasPrefix(trimmed, "#") && leadingSpaces(line) <= key.Column-1) {
			end--
			continue
		}
		break
	}

	b := &block{
		f:         f,
		keyLine:   key.Line - 1,
		keyIndent: strings.Repeat(" ", key.Column-1),
		indent:    strings.Repeat(" ", first.Column-1),
		quoted:    key.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle) != 0,
		end:       end,
	}
	for _, line := range f.lines[key.Line:end] {
		line = strings.TrimRight(line, "\r")
		b.body = append(b.body, line[min(leadingSpaces(line), len(b.indent)):])
	}
	return b, nil
}

func (b *block) segments() ([]segment, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(strings.Join(b.body, "\n")), &doc); err != nil {
		return nil, fmt.Errorf("%w: the model's block does not parse on its own: %v", ErrUnsupported, err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%w: the model's block is not a mapping", ErrUnsupported)
	}
	m := doc.Content[0]
	var segs []segment
	for i := 0; i+1 < len(m.Content); i += 2 {
		k := m.Content[i]
		start, floor := k.Line-1, 0
		if len(segs) > 0 {
			floor = segs[len(segs)-1].keyLine + 1
		}
		for start > floor && strings.HasPrefix(b.body[start-1], "#") {
			start--
		}
		if len(segs) == 0 {
			start = 0
		} else {
			segs[len(segs)-1].end = start
		}
		segs = append(segs, segment{key: k.Value, start: start, end: len(b.body), keyLine: k.Line - 1, value: m.Content[i+1]})
	}
	return segs, nil
}

func (b *block) capacities(s segment) ([]Capacity, error) {
	unsupported := fmt.Errorf("%w: capacities must be one \"pool: number\" per line", ErrUnsupported)
	if s.value.Kind != yaml.MappingNode || s.value.Style&yaml.FlowStyle != 0 {
		return nil, unsupported
	}
	var out []Capacity
	for i := 0; i+1 < len(s.value.Content); i += 2 {
		k, v := s.value.Content[i], s.value.Content[i+1]
		n, err := strconv.Atoi(v.Value)
		if err != nil || v.Kind != yaml.ScalarNode || k.Line != v.Line || !capacityLine.MatchString(b.body[v.Line-1]) {
			return nil, unsupported
		}
		out = append(out, Capacity{Pool: k.Value, Value: n})
	}
	return out, nil
}

func (b *block) template(id string) (Template, error) {
	segs, err := b.segments()
	if err != nil {
		return Template{}, err
	}
	t := Template{ID: id, Source: b.f.path}
	for _, s := range segs {
		switch s.key {
		case "cmd":
			if s.value.Kind != yaml.ScalarNode {
				return Template{}, fmt.Errorf("%w: cmd is not text", ErrUnsupported)
			}
			arg, ok := ModelArg(strings.Join(b.body[s.keyLine:s.end], "\n"))
			if !ok {
				return Template{}, fmt.Errorf("%w: the cmd of model %q has no -m or --model argument to replace", ErrUnsupported, id)
			}
			t.ModelArg = arg
		case "capacities":
			if t.Capacities, err = b.capacities(s); err != nil {
				return Template{}, err
			}
		}
	}
	if t.ModelArg == "" {
		return Template{}, fmt.Errorf("%w: model %q has no cmd", ErrUnsupported, id)
	}
	return t, nil
}

// rewrite is a set of changes to a model's block.
type rewrite struct {
	// fresh makes the result a new model: name, description and aliases
	// are dropped and the name and description here written in their
	// place, and every capacity comment goes, because it describes the
	// model the block was copied from.
	fresh bool
	// name and description are left alone when nil. An empty string takes
	// the key out.
	name, description *string
	// modelArg replaces the cmd's model file when set.
	modelArg     string
	capacities   map[string]int
	capacityNote string
	// scalars are one-line keys to set, such as ttl, as YAML text.
	scalars map[string]string
	options map[string]string
	// projector sets the cmd's vision projector when not nil; "" takes it
	// out.
	projector *string
	// components sets an image model's component files, by role.
	components map[string]string
	// audioModelID sets the ID an audio.cpp cmd gives its model when set.
	audioModelID string
	// id names the model in error messages.
	id string
}

var scalarLine = regexp.MustCompile(`^([A-Za-z_]+:\s*)(\S+)(\s+#.*)?$`)

// lastContent returns the index after the last line of lines that is not
// blank.
func lastContent(lines []string) int {
	n := len(lines)
	for n > 0 && strings.TrimSpace(lines[n-1]) == "" {
		n--
	}
	return n
}

// apply returns the model's body with the changes made.
func (b *block) apply(r rewrite) ([]string, error) {
	segs, err := b.segments()
	if err != nil {
		return nil, err
	}
	var out []string
	pools := map[string]bool{}
	seen := map[string]bool{}
	labels := map[string]*string{"name": r.name, "description": r.description}
	for _, s := range segs {
		lines := slices.Clone(b.body[s.start:s.end])
		own := s.keyLine - s.start
		seen[s.key] = true
		switch s.key {
		case "aliases":
			if r.fresh {
				continue
			}
		case "name", "description":
			if r.fresh {
				seen[s.key] = false
				continue
			}
			if want := labels[s.key]; want != nil {
				rest := lines[own+lastContent(lines[own:]):]
				lines = lines[:own:own]
				if *want != "" {
					lines = append(lines, s.key+": "+quote(*want))
				} else {
					seen[s.key] = false
				}
				lines = append(lines, rest...)
			}
		case "cmd":
			if r.modelArg != "" {
				text := strings.Join(lines[own:], "\n")
				loc := modelArgPattern.FindStringSubmatchIndex(text)
				if loc == nil {
					return nil, fmt.Errorf("%w: the cmd of model %q has no -m or --model argument to replace", ErrUnsupported, r.id)
				}
				text = text[:loc[2]] + r.modelArg + text[loc[3]:]
				lines = append(lines[:own:own], strings.Split(text, "\n")...)
			}
			if (len(r.options) > 0 || r.projector != nil || len(r.components) > 0 || r.audioModelID != "") && s.value.Kind != yaml.ScalarNode {
				return nil, fmt.Errorf("%w: cmd is not text", ErrUnsupported)
			}
			if r.audioModelID != "" {
				tail, err := setCmdArgument(lines[own:], s.value.Style, []string{modelinfo.AudioModelIDFlag}, r.audioModelID)
				if err != nil {
					return nil, err
				}
				lines = append(lines[:own:own], tail...)
			}
			if len(r.components) > 0 {
				tail, err := setCmdComponents(lines[own:], s.value.Style, r.components)
				if err != nil {
					return nil, err
				}
				lines = append(lines[:own:own], tail...)
			}
			if r.projector != nil {
				tail, err := setCmdArgument(lines[own:], s.value.Style, modelinfo.ProjectorFlags, *r.projector)
				if err != nil {
					return nil, err
				}
				lines = append(lines[:own:own], tail...)
			}
			if len(r.options) > 0 {
				tail, err := setCmdOptions(lines[own:], s.value.Style, r.options)
				if err != nil {
					return nil, err
				}
				lines = append(lines[:own:own], tail...)
			}
		case "capacities":
			current, err := b.capacities(s)
			if err != nil {
				return nil, err
			}
			for i := 0; i+1 < len(s.value.Content); i += 2 {
				c := current[i/2]
				pools[c.Pool] = true
				v, changed := r.capacities[c.Pool]
				changed = changed && v != c.Value
				if !r.fresh && !changed {
					continue
				}
				if changed {
					c.Value = v
				}
				at := s.value.Content[i+1].Line - 1 - s.start
				line := capacityLine.FindStringSubmatch(lines[at])[1] + strconv.Itoa(c.Value)
				if r.capacityNote != "" {
					line += "   # " + r.capacityNote
				}
				lines[at] = line
			}
		default:
			if v, ok := r.scalars[s.key]; ok {
				m := scalarLine.FindStringSubmatch(lines[own])
				if m == nil || lastContent(lines[own:]) != 1 {
					return nil, fmt.Errorf("%w: %s of model %q is not a plain value on one line", ErrUnsupported, s.key, r.id)
				}
				lines[own] = m[1] + v + m[3]
			}
		}
		out = append(out, lines...)
	}

	var head []string
	for _, key := range []string{"name", "description"} {
		if want := labels[key]; want != nil && *want != "" && !seen[key] {
			head = append(head, key+": "+quote(*want))
		}
	}
	out = append(head, out...)
	out = out[:lastContent(out)]

	var extra []string
	for key := range r.scalars {
		if !seen[key] {
			extra = append(extra, key)
		}
	}
	slices.Sort(extra)
	for _, key := range extra {
		out = append(out, key+": "+r.scalars[key])
	}

	var missing []string
	for pool := range r.capacities {
		if !pools[pool] {
			missing = append(missing, pool)
		}
	}
	slices.Sort(missing)
	switch {
	case len(missing) == 0:
	case seen["capacities"] || r.fresh:
		return nil, fmt.Errorf("%w: model %q declares no capacity in pool %q", ErrInvalidModel, r.id, missing[0])
	default:
		out = append(out, "capacities:")
		for _, pool := range missing {
			line := "  " + quoteKey(pool) + ": " + strconv.Itoa(r.capacities[pool])
			if r.capacityNote != "" {
				line += "   # " + r.capacityNote
			}
			out = append(out, line)
		}
	}
	return out, nil
}

// quoteKey writes a mapping key, quoted unless it is plainly safe bare.
func quoteKey(s string) string {
	if plainKey.MatchString(s) && !slices.Contains([]string{"true", "false", "null", "yes", "no", "on", "off", "y", "n"}, strings.ToLower(s)) {
		return s
	}
	return quote(s)
}

func checkLabel(what, s string, limit int) error {
	if len(s) > limit {
		return fmt.Errorf("%w: the %s is longer than %d bytes", ErrInvalidModel, what, limit)
	}
	if strings.ContainsFunc(s, unicode.IsControl) {
		return fmt.Errorf("%w: the %s must be one line of text", ErrInvalidModel, what)
	}
	return nil
}

func (a Addition) validate() error {
	if !aliasPattern.MatchString(a.ID) {
		return fmt.Errorf("%w: ID %q (use letters, digits and . _ : / @ + -, starting with a letter or digit)", ErrInvalidModel, a.ID)
	}
	if !modelArgValue.MatchString(a.ModelArg) {
		return fmt.Errorf("%w: the file path %q has characters that are not safe in a cmd; rename the file", ErrInvalidModel, a.ModelArg)
	}
	if err := checkLabel("name", a.Name, 200); err != nil {
		return err
	}
	if err := checkLabel("description", a.Description, 1000); err != nil {
		return err
	}
	if err := checkLabel("capacity note", a.CapacityNote, 200); err != nil {
		return err
	}
	return checkSettings(a.Capacities, a.TTL)
}

func checkSettings(capacities map[string]int, ttl *int) error {
	for pool, v := range capacities {
		if v < 0 {
			return fmt.Errorf("%w: the capacity in pool %q is negative", ErrInvalidModel, pool)
		}
	}
	if ttl != nil && *ttl < 0 {
		return fmt.Errorf("%w: ttl is negative", ErrInvalidModel)
	}
	return nil
}

func ttlScalar(ttl *int) map[string]string {
	if ttl == nil {
		return nil
	}
	return map[string]string{"ttl": strconv.Itoa(*ttl)}
}

// Templates lists the models AddModel can copy, in the order they are
// written. Models written in a way this package does not copy are left out.
func (e *Editor) Templates() ([]Template, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	files, err := e.load()
	if err != nil {
		return nil, err
	}
	var out []Template
	for _, f := range files {
		if f.models == nil {
			continue
		}
		for i := 0; i+1 < len(f.models.Content); i += 2 {
			id := f.models.Content[i].Value
			b, err := findBlock(files, id)
			if err != nil {
				continue
			}
			if t, err := b.template(id); err == nil {
				out = append(out, t)
			}
		}
	}
	return out, nil
}

// AddModel writes a new model directly below the one it copies, so it lands
// in the same file and the same section of it. With write unset it stops
// after every check and returns the text it would have added.
func (e *Editor) AddModel(a Addition, write bool) (Added, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	if err := a.validate(); err != nil {
		return Added{}, err
	}
	current, err := config.LoadConfigSources(e.ConfigPath, e.ConfigDir)
	if err != nil {
		return Added{}, fmt.Errorf("%w: the config on disk does not load, fix it first: %v", ErrUnsupported, err)
	}
	// The new model runs the copied model's server, so that is whose options
	// and file arguments it takes.
	engine := modelinfo.EngineLlama
	if a.Server == nil {
		engine = engineOf(current.Models[a.From].Cmd)
	}
	options, err := normalizeOptions(a.Options, engine)
	if err != nil {
		return Added{}, err
	}
	if err := checkFileArguments(engine, a.Projector, a.Components); err != nil {
		return Added{}, err
	}
	files, err := e.load()
	if err != nil {
		return Added{}, err
	}
	for _, f := range files {
		for id, other := range modelNodes(f) {
			if id == a.ID {
				return Added{}, fmt.Errorf("%w: %q is already a model", ErrModelExists, a.ID)
			}
			if items, err := aliasItems(other.value); err == nil && slices.Contains(values(items), a.ID) {
				return Added{}, fmt.Errorf("%w: %q is an alias of model %q", ErrModelExists, a.ID, id)
			}
		}
	}

	var tpl *block
	var at placement
	from, modelID := a.From, ""
	if a.Server != nil {
		from = newModelID
		if tpl, err = a.Server.template(); err != nil {
			return Added{}, err
		}
		if at, err = placeNew(files); err != nil {
			return Added{}, err
		}
	} else {
		if tpl, err = findBlock(files, a.From); err != nil {
			return Added{}, err
		}
		modelID = audioModelID(current.Models[a.From], a.ID)
		at = placement{f: tpl.f, line: tpl.end, gap: true, keyIndent: tpl.keyIndent, indent: tpl.indent, quoted: tpl.quoted}
	}
	if _, err := tpl.template(from); err != nil {
		return Added{}, err
	}
	body, err := tpl.apply(rewrite{
		fresh: true, id: from, name: &a.Name, description: &a.Description, modelArg: a.ModelArg,
		capacities: a.Capacities, capacityNote: a.CapacityNote, scalars: ttlScalar(a.TTL), options: options,
		projector: a.Projector, components: a.Components, audioModelID: modelID,
	})
	if err != nil {
		return Added{}, err
	}

	key := quote(a.ID)
	if !at.quoted {
		key = quoteKey(a.ID)
	}
	text := []string{at.keyIndent + key + ":"}
	for _, line := range body {
		if line != "" {
			line = at.indent + line
		}
		text = append(text, line)
	}
	f := at.f
	var insert []string
	if at.gap {
		insert = append(insert, f.eol(""))
	}
	for _, line := range text {
		insert = append(insert, f.eol(line))
	}
	f.apply(at.edits)
	f.apply([]edit{{line: at.line, insert: insert}})
	data := f.text()

	cfg, err := config.LoadConfigSourcesWith(e.ConfigPath, e.ConfigDir, map[string][]byte{f.path: data})
	if err != nil {
		return Added{}, fmt.Errorf("%w: the config would not load with the new model: %v", ErrInvalidModel, err)
	}
	model, found := cfg.Models[a.ID]
	if !found {
		return Added{}, fmt.Errorf("internal error: the new model %q does not read back", a.ID)
	}
	// A splice that landed inside another model would still be valid YAML,
	// so the others are read back too.
	if err := othersUnchanged(current, cfg, a.ID); err != nil {
		return Added{}, err
	}
	if a.Server == nil {
		edited, err := parseFile(f.path, data)
		if err != nil {
			return Added{}, fmt.Errorf("internal error: edited %s does not parse: %w", f.path, err)
		}
		after, err := findBlock([]*sourceFile{edited}, a.From)
		if err != nil || !slices.Equal(after.body, tpl.body) {
			return Added{}, fmt.Errorf("internal error: adding %q would have changed model %q", a.ID, a.From)
		}
	}
	if err := checkOptions(model.Cmd, options); err != nil {
		return Added{}, fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	if err := checkProjector(model.Cmd, a.Projector); err != nil {
		return Added{}, fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	if err := checkComponents(model.Cmd, a.Components); err != nil {
		return Added{}, fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	if err := checkModelID(model.Cmd, modelID); err != nil {
		return Added{}, fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	if a.Check != nil {
		if err := a.Check(model); err != nil {
			return Added{}, fmt.Errorf("%w: %v", ErrUnsupported, err)
		}
	}

	added := Added{ID: a.ID, Source: f.path, Block: strings.Join(text, "\n")}
	if !write {
		return added, nil
	}
	if err := writeFile(f.path, data); err != nil {
		return Added{}, err
	}
	if !e.Watching && e.Reload != nil {
		go e.Reload()
	}
	return added, nil
}
