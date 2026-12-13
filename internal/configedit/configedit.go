// Package configedit changes llama-swap's YAML config files in place.
//
// An edit is spliced into the file's text at the positions the YAML parser
// reports, so comments, blank lines and formatting outside the edited lines
// survive. Every edit is loaded through the whole config pipeline before
// anything is written; a config that would not load is never saved.
package configedit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/mostlygeek/llama-swap/internal/config"
	"gopkg.in/yaml.v3"
)

var (
	ErrModelNotFound = errors.New("model not found")
	ErrInvalid       = errors.New("invalid alias")
	ErrConflict      = errors.New("alias in use")
	// ErrUnsupported means the file is valid, but written in a way this
	// package does not edit (a flow mapping, a YAML anchor, a list spread
	// over lines in flow style). The file is left alone.
	ErrUnsupported = errors.New("config formatting not supported for editing")
)

// aliasPattern limits what an edit may add. Aliases already in a file are
// kept as they are, whatever they contain.
var aliasPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@+-]{0,127}$`)

type Editor struct {
	ConfigPath string
	ConfigDir  string

	// Watching reports that -watch-config reloads after a write. When false,
	// Reload is called instead.
	Watching bool
	Reload   func()

	mu sync.Mutex
}

// ModelAliases is the aliases written under one model, as opposed to the
// ones llama-swap derives (filters.setParamsByID keys).
type ModelAliases struct {
	Model   string   `json:"model"`
	Aliases []string `json:"aliases"`
	// Source is the config file that defines the model.
	Source string `json:"source"`
}

type sourceFile struct {
	path   string
	lines  []string
	crlf   bool
	root   *yaml.Node
	models *yaml.Node
}

func (f *sourceFile) text() []byte {
	return []byte(strings.Join(f.lines, "\n"))
}

// edit replaces remove lines starting at line (0-based) with insert.
type edit struct {
	line   int
	remove int
	insert []string
}

func (e *Editor) Aliases(modelID string) (ModelAliases, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	files, err := e.load()
	if err != nil {
		return ModelAliases{}, err
	}
	f, _, model, err := findModel(files, modelID)
	if err != nil {
		return ModelAliases{}, err
	}
	items, err := aliasItems(model)
	if err != nil {
		return ModelAliases{}, err
	}
	return ModelAliases{Model: modelID, Aliases: values(items), Source: f.path}, nil
}

// SetAliases makes aliases the complete alias list of modelID. An alias that
// another model holds is an ErrConflict unless move is set, in which case it
// is taken from that model in the same write.
func (e *Editor) SetAliases(modelID string, aliases []string, move bool) (ModelAliases, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	var want []string
	for _, a := range aliases {
		if !slices.Contains(want, a) {
			want = append(want, a)
		}
	}

	// A config that is already broken on disk would make every edit look
	// like the cause, so that case is reported as what it is.
	if _, err := config.LoadConfigSources(e.ConfigPath, e.ConfigDir); err != nil {
		return ModelAliases{}, fmt.Errorf("%w: the config on disk does not load, fix it first: %v", ErrUnsupported, err)
	}

	files, err := e.load()
	if err != nil {
		return ModelAliases{}, err
	}
	target, _, model, err := findModel(files, modelID)
	if err != nil {
		return ModelAliases{}, err
	}
	current, err := aliasItems(model)
	if err != nil {
		return ModelAliases{}, err
	}
	have := values(current)

	// lists holds the new alias list of every model this write touches.
	lists := map[string][]string{modelID: want}
	for _, a := range want {
		if slices.Contains(have, a) {
			continue
		}
		if !aliasPattern.MatchString(a) {
			return ModelAliases{}, fmt.Errorf("%w: %q (use letters, digits and . _ : / @ + -, starting with a letter or digit)", ErrInvalid, a)
		}
		for _, f := range files {
			for id, other := range modelNodes(f) {
				if id == a {
					return ModelAliases{}, fmt.Errorf("%w: %q is a model ID", ErrConflict, a)
				}
				if id == modelID {
					continue
				}
				// A model whose aliases cannot be read cannot hold a
				// conflict this package could resolve; the final load of the
				// edited config still rejects a real duplicate.
				items, err := aliasItems(other.value)
				if err != nil || !slices.Contains(values(items), a) {
					continue
				}
				if !move {
					return ModelAliases{}, fmt.Errorf("%w: %q belongs to model %q", ErrConflict, a, id)
				}
				if _, seen := lists[id]; !seen {
					lists[id] = values(items)
				}
				lists[id] = slices.DeleteFunc(lists[id], func(s string) bool { return s == a })
			}
		}
	}

	edits := map[*sourceFile][]edit{}
	for id, list := range lists {
		f, key, node, err := findModel(files, id)
		if err != nil {
			return ModelAliases{}, err
		}
		es, err := planAliases(f, key, node, list)
		if err != nil {
			return ModelAliases{}, fmt.Errorf("model %q in %s: %w", id, f.path, err)
		}
		edits[f] = append(edits[f], es...)
	}

	replace := map[string][]byte{}
	for f, es := range edits {
		if len(es) == 0 {
			continue
		}
		f.apply(es)
		replace[f.path] = f.text()
	}
	result := ModelAliases{Model: modelID, Aliases: want, Source: target.path}
	if result.Aliases == nil {
		result.Aliases = []string{}
	}
	if len(replace) == 0 {
		return result, nil
	}

	if err := e.verify(replace, lists); err != nil {
		return ModelAliases{}, err
	}
	for path, data := range replace {
		if err := writeFile(path, data); err != nil {
			return ModelAliases{}, err
		}
	}
	if !e.Watching && e.Reload != nil {
		go e.Reload()
	}
	return result, nil
}

// verify checks the edited text two ways before it is written: the whole
// config still loads, and each touched model reads back with exactly the
// aliases asked for. The second catches a splice that landed in the wrong
// place but still produced valid YAML.
func (e *Editor) verify(replace map[string][]byte, lists map[string][]string) error {
	cfg, err := config.LoadConfigSourcesWith(e.ConfigPath, e.ConfigDir, replace)
	if err != nil {
		return fmt.Errorf("%w: the edited config would not load: %v", ErrConflict, err)
	}

	var files []*sourceFile
	for path, data := range replace {
		f, err := parseFile(path, data)
		if err != nil {
			return fmt.Errorf("internal error: edited %s does not parse: %w", path, err)
		}
		files = append(files, f)
	}
	for id, list := range lists {
		_, _, node, err := findModel(files, id)
		if errors.Is(err, ErrModelNotFound) {
			continue // defined in a file this write did not change
		}
		if err != nil {
			return err
		}
		items, err := aliasItems(node)
		if err != nil {
			return fmt.Errorf("internal error: edited aliases of %q do not read back: %w", id, err)
		}
		got := values(items)
		a, b := slices.Clone(got), slices.Clone(list)
		sort.Strings(a)
		sort.Strings(b)
		if !slices.Equal(a, b) {
			return fmt.Errorf("internal error: edited aliases of %q read back as %v, want %v", id, got, list)
		}
		for _, alias := range list {
			if real, _ := cfg.RealModelName(alias); real != id {
				return fmt.Errorf("%w: %q would resolve to %q, not %q", ErrConflict, alias, real, id)
			}
		}
	}
	return nil
}

func (e *Editor) load() ([]*sourceFile, error) {
	paths, err := config.SourceFiles(e.ConfigPath, e.ConfigDir)
	if err != nil {
		return nil, err
	}
	var files []*sourceFile
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("failed to read config %s: %w", p, err)
		}
		f, err := parseFile(p, data)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	return files, nil
}

// parseFile parses the text as written, without the ${env.VAR} substitution
// the loader does first, because node positions must match the file. A file
// that only parses after substitution cannot be edited.
func parseFile(path string, data []byte) (*sourceFile, error) {
	f := &sourceFile{path: path, crlf: bytes.Contains(data, []byte("\r\n"))}
	f.lines = strings.Split(string(data), "\n")

	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%w: %s: %v", ErrUnsupported, path, err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return f, nil
	}
	f.root = doc.Content[0]
	if _, models := mappingValue(f.root, "models"); models != nil && models.Kind == yaml.MappingNode {
		f.models = models
	}
	return f, nil
}

type modelNode struct {
	key, value *yaml.Node
}

func modelNodes(f *sourceFile) map[string]modelNode {
	out := map[string]modelNode{}
	if f.models == nil {
		return out
	}
	for i := 0; i+1 < len(f.models.Content); i += 2 {
		out[f.models.Content[i].Value] = modelNode{f.models.Content[i], f.models.Content[i+1]}
	}
	return out
}

func findModel(files []*sourceFile, id string) (*sourceFile, *yaml.Node, *yaml.Node, error) {
	for _, f := range files {
		if m, ok := modelNodes(f)[id]; ok {
			return f, m.key, m.value, nil
		}
	}
	return nil, nil, nil, fmt.Errorf("%w: %q", ErrModelNotFound, id)
}

func mappingValue(m *yaml.Node, key string) (*yaml.Node, *yaml.Node) {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i], m.Content[i+1]
		}
	}
	return nil, nil
}

func isNull(n *yaml.Node) bool {
	return n.Kind == yaml.ScalarNode && n.Tag == "!!null"
}

func aliasItems(model *yaml.Node) ([]*yaml.Node, error) {
	if model.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%w: the model is not a mapping", ErrUnsupported)
	}
	_, val := mappingValue(model, "aliases")
	if val == nil || isNull(val) {
		return nil, nil
	}
	if val.Kind != yaml.SequenceNode {
		return nil, fmt.Errorf("%w: aliases is not a list", ErrUnsupported)
	}
	for _, item := range val.Content {
		if item.Kind != yaml.ScalarNode {
			return nil, fmt.Errorf("%w: aliases holds something other than plain names", ErrUnsupported)
		}
	}
	return val.Content, nil
}

func values(items []*yaml.Node) []string {
	out := make([]string, 0, len(items))
	for _, n := range items {
		out = append(out, n.Value)
	}
	return out
}

func quote(s string) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}

func (f *sourceFile) eol(line string) string {
	if f.crlf {
		return line + "\r"
	}
	return line
}

// planAliases returns the line edits that turn the model's alias list into
// want, changing as few lines as possible.
func planAliases(f *sourceFile, modelKey, model *yaml.Node, want []string) ([]edit, error) {
	items, err := aliasItems(model)
	if err != nil {
		return nil, err
	}
	have := values(items)
	var add []string
	for _, a := range want {
		if !slices.Contains(have, a) {
			add = append(add, a)
		}
	}
	keepAll := true
	for _, a := range have {
		if !slices.Contains(want, a) {
			keepAll = false
		}
	}
	if len(add) == 0 && keepAll {
		return nil, nil
	}

	key, val := mappingValue(model, "aliases")
	switch {
	case key == nil:
		return planNewKey(f, modelKey, model, add)
	case isNull(val):
		if key.Line != val.Line && val.Line != 0 {
			return nil, fmt.Errorf("%w: aliases has an empty value on another line", ErrUnsupported)
		}
		prefix := strings.Repeat(" ", key.Column-1) + "  "
		return []edit{{line: key.Line, insert: f.itemLines(prefix, add)}}, nil
	case val.Style&yaml.FlowStyle != 0:
		return planFlow(f, key, val, items, want, add)
	default:
		return planBlock(f, key, items, want, add)
	}
}

func (f *sourceFile) itemLines(prefix string, aliases []string) []string {
	out := make([]string, 0, len(aliases))
	for _, a := range aliases {
		out = append(out, f.eol(prefix+"- "+quote(a)))
	}
	return out
}

// planNewKey adds an aliases key to a model that has none. It goes after
// name and description, where a reader looks for a model's identity, and
// above any comment that belongs to the key that follows.
func planNewKey(f *sourceFile, modelKey, model *yaml.Node, add []string) ([]edit, error) {
	if model.Style&yaml.FlowStyle != 0 || len(model.Content) == 0 {
		return nil, fmt.Errorf("%w: the model is written as a flow mapping", ErrUnsupported)
	}
	anchor := model.Content[0]
	for i := 0; i+1 < len(model.Content); i += 2 {
		k := model.Content[i]
		if k.Value != "name" && k.Value != "description" {
			anchor = k
			break
		}
	}
	if anchor.Line <= modelKey.Line {
		return nil, fmt.Errorf("%w: the model's keys start on the same line as its ID", ErrUnsupported)
	}
	at := anchor.Line - 1
	for at-1 > modelKey.Line-1 && strings.HasPrefix(strings.TrimSpace(f.lines[at-1]), "#") {
		at--
	}
	indent := strings.Repeat(" ", model.Content[0].Column-1)
	lines := append([]string{f.eol(indent + "aliases:")}, f.itemLines(indent+"  ", add)...)
	return []edit{{line: at, insert: lines}}, nil
}

func planBlock(f *sourceFile, key *yaml.Node, items []*yaml.Node, want, add []string) ([]edit, error) {
	seen := map[int]bool{key.Line: true}
	for _, item := range items {
		line := strings.TrimSpace(f.lines[item.Line-1])
		multiline := item.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0
		if seen[item.Line] || multiline || !strings.HasPrefix(line, "-") {
			return nil, fmt.Errorf("%w: each alias must be on a line of its own", ErrUnsupported)
		}
		seen[item.Line] = true
	}
	last := items[len(items)-1]
	if len(want) == 0 {
		return []edit{{line: key.Line - 1, remove: last.Line - key.Line + 1}}, nil
	}

	var edits []edit
	for _, item := range items {
		if !slices.Contains(want, item.Value) {
			edits = append(edits, edit{line: item.Line - 1, remove: 1})
		}
	}
	if len(add) > 0 {
		first := f.lines[items[0].Line-1]
		prefix := first[:strings.Index(first, "-")]
		edits = append(edits, edit{line: last.Line, insert: f.itemLines(prefix, add)})
	}
	return edits, nil
}

func planFlow(f *sourceFile, key, val *yaml.Node, items []*yaml.Node, want, add []string) ([]edit, error) {
	unsupported := fmt.Errorf("%w: write aliases as one name per line, or as a [list] on one line", ErrUnsupported)
	if key.Line != val.Line {
		return nil, unsupported
	}
	for _, item := range items {
		if item.Line != val.Line || strings.ContainsAny(item.Value, "[]") {
			return nil, unsupported
		}
	}
	runes := []rune(f.lines[val.Line-1])
	start := val.Column - 1
	if start >= len(runes) || runes[start] != '[' {
		return nil, unsupported
	}
	end := slices.Index(runes[start:], ']')
	if end < 0 {
		return nil, unsupported
	}
	end += start

	if len(want) == 0 {
		if strings.TrimSpace(string(runes[:key.Column-1])) != "" {
			return nil, unsupported
		}
		return []edit{{line: val.Line - 1, remove: 1}}, nil
	}
	var list []string
	for _, item := range items {
		if slices.Contains(want, item.Value) {
			list = append(list, quote(item.Value))
		}
	}
	for _, a := range add {
		list = append(list, quote(a))
	}
	line := string(runes[:start]) + "[" + strings.Join(list, ", ") + "]" + string(runes[end+1:])
	return []edit{{line: val.Line - 1, remove: 1, insert: []string{line}}}, nil
}

// apply runs edits from the bottom of the file up, so earlier line numbers
// stay valid. Where a removal and an insertion meet on one line the removal
// goes first, or it would take the inserted lines with it.
func (f *sourceFile) apply(edits []edit) {
	sort.SliceStable(edits, func(i, j int) bool {
		if edits[i].line != edits[j].line {
			return edits[i].line > edits[j].line
		}
		return edits[i].remove > edits[j].remove
	})
	for _, e := range edits {
		f.lines = slices.Replace(f.lines, e.line, e.line+e.remove, e.insert...)
	}
}

// writeFile replaces path's contents, keeping its mode. It writes a sibling
// temp file and renames it so a reader never sees half a config. A config
// that is a symlink (a Kubernetes ConfigMap) is written through to its
// target, and one that cannot be renamed over (a file bind-mounted into a
// container) is rewritten in place.
func writeFile(path string, data []byte) error {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return fmt.Errorf("failed to resolve config %s: %w", path, err)
	}
	info, err := os.Stat(real)
	if err != nil {
		return fmt.Errorf("failed to stat config %s: %w", path, err)
	}

	tmp, err := os.CreateTemp(filepath.Dir(real), "."+filepath.Base(real)+".*.tmp")
	if err == nil {
		name := tmp.Name()
		_, werr := tmp.Write(data)
		if cerr := tmp.Close(); werr == nil {
			werr = cerr
		}
		if werr == nil {
			werr = os.Chmod(name, info.Mode().Perm())
		}
		if werr == nil {
			werr = os.Rename(name, real)
		}
		if werr == nil {
			return nil
		}
		os.Remove(name)
	}

	if err := os.WriteFile(real, data, info.Mode().Perm()); err != nil {
		return fmt.Errorf("failed to write config %s: %w", path, err)
	}
	return nil
}
