package configedit

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/mostlygeek/llama-swap/internal/config"
	"github.com/mostlygeek/llama-swap/internal/modelinfo"
	"gopkg.in/yaml.v3"
)

// field is one whitespace-separated word of a cmd line.
type field struct{ start, end int }

func fieldsOf(line string, from int) []field {
	var out []field
	start := -1
	for i := from; i <= len(line); i++ {
		space := i == len(line) || line[i] == ' ' || line[i] == '\t'
		switch {
		case !space && start < 0:
			start = i
		case space && start >= 0:
			out = append(out, field{start, i})
			start = -1
		}
	}
	return out
}

// cmdText is the lines of a model's cmd key, the key line first.
type cmdText struct {
	lines []string
	style yaml.Style
}

// contentFrom is where words start on a line: after "cmd:" on the key line.
func (c *cmdText) contentFrom(i int) int {
	if i == 0 {
		return strings.Index(c.lines[0], ":") + 1
	}
	return 0
}

func (c *cmdText) isComment(i int) bool {
	return i > 0 && strings.HasPrefix(strings.TrimSpace(c.lines[i]), "#")
}

// use is one place a flag stands in the cmd: the flag's word, and the word
// holding its value when that is a separate one.
type use struct {
	line        int
	flag, value field
	// joined is the --flag=value spelling, where value is part of flag.
	joined bool
}

// uses finds every use of the flags, last first.
func (c *cmdText) uses(flags []string, hasValue bool) ([]use, error) {
	var out []use
	for i := len(c.lines) - 1; i >= 0; i-- {
		if c.isComment(i) {
			continue
		}
		line := c.lines[i]
		fs := fieldsOf(line, c.contentFrom(i))
		for j := len(fs) - 1; j >= 0; j-- {
			word := line[fs[j].start:fs[j].end]
			u := use{line: i, flag: fs[j], value: fs[j]}
			switch {
			case slices.Contains(flags, word):
				if hasValue {
					if j+1 >= len(fs) {
						return nil, fmt.Errorf("%w: the value of %s is not on the same line", ErrUnsupported, word)
					}
					u.value = fs[j+1]
				}
			case hasValue && slices.ContainsFunc(flags, func(f string) bool {
				return strings.HasPrefix(f, "--") && strings.HasPrefix(word, f+"=")
			}):
				u.joined = true
				u.value.start = fs[j].start + strings.Index(word, "=") + 1
			default:
				continue
			}
			if strings.ContainsAny(line, `"'`) {
				return nil, fmt.Errorf("%w: %s is on a line with quoted arguments", ErrUnsupported, word)
			}
			out = append(out, u)
		}
	}
	return out, nil
}

// remove takes uses out of the cmd. They must be in the order uses returns
// them, so that removing one does not move the ones still to come.
func (c *cmdText) remove(found []use) {
	for _, u := range found {
		line := c.lines[u.line]
		fs := fieldsOf(line, c.contentFrom(u.line))
		// Take the gap in front of the words with them, or the gap after
		// them when they start the line, so the indentation stays.
		from, to := u.flag.start, u.value.end
		first := slices.IndexFunc(fs, func(f field) bool { return f.start == u.flag.start })
		last := slices.IndexFunc(fs, func(f field) bool { return f.end == u.value.end })
		if first > 0 {
			from = fs[first-1].end
		} else if last >= 0 && last+1 < len(fs) {
			to = fs[last+1].start
		}
		line = line[:from] + line[to:]
		rest := strings.TrimSpace(line[c.contentFrom(u.line):])
		if u.line > 0 && (rest == "" || rest == `\`) {
			c.lines = slices.Delete(c.lines, u.line, u.line+1)
			continue
		}
		c.lines[u.line] = line
	}
}

// add puts words on a line of their own at the end of the cmd.
func (c *cmdText) add(words string) error {
	last := 0
	for i := len(c.lines) - 1; i > 0; i-- {
		if strings.TrimSpace(c.lines[i]) != "" {
			last = i
			break
		}
	}
	quoted := c.style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle) != 0
	if last == 0 || quoted {
		return fmt.Errorf("%w: to add arguments, write the cmd as a block (cmd: |) with its arguments on the lines below", ErrUnsupported)
	}
	indent := ""
	for i := last; i > 0; i-- {
		if !c.isComment(i) && strings.TrimSpace(c.lines[i]) != "" {
			indent = c.lines[i][:leadingSpaces(c.lines[i])]
			break
		}
	}
	if indent == "" {
		return fmt.Errorf("%w: the cmd has no argument lines to add to", ErrUnsupported)
	}
	c.lines = slices.Insert(c.lines, last+1, indent+words)
	return nil
}

// setCmdOptions sets catalog options in a cmd as it is written in the
// config. values maps a catalog key to a normalized value; an empty value
// takes the argument out, which leaves it to the server's default.
//
// An argument that is already written out is changed where it stands. One
// that is not, including one that only a macro supplies, is added on a new
// last line, where it wins over anything earlier.
func setCmdOptions(lines []string, style yaml.Style, values map[string]string) ([]string, error) {
	c := &cmdText{lines: slices.Clone(lines), style: style}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	for _, key := range keys {
		o, ok := modelinfo.FindOption(key)
		if !ok {
			return nil, fmt.Errorf("%w: %q is not an option that can be set", ErrInvalidModel, key)
		}
		value := values[key]
		isSwitch := o.Kind == modelinfo.KindSwitch
		found, err := c.uses(append(slices.Clone(o.Flags), o.OffFlags...), !isSwitch)
		if err != nil {
			return nil, err
		}

		word := value
		if isSwitch {
			switch {
			case value == "on":
				word = o.Flags[0]
			case value == "off" && len(o.OffFlags) > 0:
				word = o.OffFlags[0]
			default:
				word = ""
			}
		}
		switch {
		case word == "":
			c.remove(found)
		case len(found) == 0 && isSwitch:
			err = c.add(word)
		case len(found) == 0:
			err = c.add(o.Flags[0] + " " + word)
		default:
			// A switch is replaced by its other spelling, an argument's
			// value by the new one. Either way the last use decides, so
			// the earlier ones go.
			at := found[0]
			target := at.value
			if isSwitch {
				target = at.flag
			}
			line := c.lines[at.line]
			c.lines[at.line] = line[:target.start] + word + line[target.end:]
			c.remove(found[1:])
		}
		if err != nil {
			return nil, err
		}
	}
	return c.lines, nil
}

// setCmdArgument sets one argument that takes a value, the way setCmdOptions
// sets an option: changed where it stands, added on a new last line, or
// taken out when value is empty.
func setCmdArgument(lines []string, style yaml.Style, flags []string, value string) ([]string, error) {
	c := &cmdText{lines: slices.Clone(lines), style: style}
	found, err := c.uses(flags, true)
	if err != nil {
		return nil, err
	}
	switch {
	case value == "":
		c.remove(found)
	case len(found) == 0:
		err = c.add(flags[0] + " " + value)
	default:
		at := found[0]
		line := c.lines[at.line]
		c.lines[at.line] = line[:at.value.start] + value + line[at.value.end:]
		c.remove(found[1:])
	}
	if err != nil {
		return nil, err
	}
	return c.lines, nil
}

// ProjectorArg returns the vision projector a cmd loads beside its model.
func ProjectorArg(cmd string) (string, bool) {
	return modelinfo.ParseCmd(cmd).Value(modelinfo.ProjectorFlags...)
}

// checkProjector confirms that a loaded cmd has, or no longer has, a
// projector after an edit that set one.
func checkProjector(cmd string, want *string) error {
	if want == nil {
		return nil
	}
	_, set := ProjectorArg(cmd)
	switch {
	case *want == "" && set:
		return fmt.Errorf("the cmd still loads a vision projector after the edit; a macro in the cmd names it, so take it out of the macro")
	case *want != "" && !set:
		return fmt.Errorf("the cmd does not load the vision projector after the edit")
	}
	return nil
}

func checkProjectorArg(arg *string) error {
	if arg != nil && *arg != "" && !modelArgValue.MatchString(*arg) {
		return fmt.Errorf("%w: the projector's path %q has characters that are not safe in a cmd; rename the file", ErrInvalidModel, *arg)
	}
	return nil
}

// engineOf names the server a loaded cmd runs. A server the catalog does not
// know is edited with llama-server's options, as every model once was.
func engineOf(cmd string) string {
	if engine := modelinfo.ParseCmd(cmd).Engine(); engine != "" {
		return engine
	}
	return modelinfo.EngineLlama
}

// checkFileArguments refuses a projector or components the model's server
// does not take, and paths that are not safe in a cmd.
func checkFileArguments(engine string, projector *string, components map[string]string) error {
	if err := checkProjectorArg(projector); err != nil {
		return err
	}
	if projector != nil && *projector != "" {
		switch engine {
		case modelinfo.EngineSD:
			return fmt.Errorf("%w: a vision projector is a llama-server argument; an image model takes a text encoder instead", ErrInvalidModel)
		case modelinfo.EngineAudio:
			return fmt.Errorf("%w: a vision projector is a llama-server argument, and this model runs %s", ErrInvalidModel, engine)
		}
	}
	for role, path := range components {
		r, ok := modelinfo.FindComponentRole(role)
		if !ok {
			return fmt.Errorf("%w: %q is not a file an image model loads", ErrInvalidModel, role)
		}
		if engine != modelinfo.EngineSD {
			return fmt.Errorf("%w: a %s belongs to an image model, and this model runs %s", ErrInvalidModel, r.Label, engine)
		}
		if path != "" && !modelArgValue.MatchString(path) {
			return fmt.Errorf("%w: the path %q of the %s has characters that are not safe in a cmd; rename the file", ErrInvalidModel, path, r.Label)
		}
	}
	return nil
}

// setCmdComponents sets an image model's component files in its cmd.
func setCmdComponents(lines []string, style yaml.Style, components map[string]string) ([]string, error) {
	roles := make([]string, 0, len(components))
	for role := range components {
		roles = append(roles, role)
	}
	sort.Strings(roles)
	for _, role := range roles {
		r, _ := modelinfo.FindComponentRole(role)
		var err error
		if lines, err = setCmdArgument(lines, style, r.Flags, components[role]); err != nil {
			return nil, err
		}
	}
	return lines, nil
}

// checkComponents confirms that a loaded cmd has, or no longer has, the
// components an edit set.
func checkComponents(cmd string, components map[string]string) error {
	args := modelinfo.ParseCmd(cmd)
	for role, want := range components {
		r, _ := modelinfo.FindComponentRole(role)
		_, set := args.Value(r.Flags...)
		switch {
		case want == "" && set:
			return fmt.Errorf("the cmd still loads a %s after the edit; a macro in the cmd names it, so take it out of the macro", r.Label)
		case want != "" && !set:
			return fmt.Errorf("the cmd does not load the %s after the edit", r.Label)
		}
	}
	return nil
}

// modelIDUses returns every value a loaded cmd gives --model-id.
func modelIDUses(cmd string) []string {
	var out []string
	args := modelinfo.ParseCmd(cmd)
	for i, arg := range args {
		if arg == modelinfo.AudioModelIDFlag && i+1 < len(args) {
			out = append(out, args[i+1])
		} else if rest, ok := strings.CutPrefix(arg, modelinfo.AudioModelIDFlag+"="); ok {
			out = append(out, rest)
		}
	}
	return out
}

// audioModelID returns the ID a copy of an audio.cpp model has to give its
// model, or "" when the copied cmd can stay as it is. audiocpp_server
// answers only to the ID in its cmd, and llama-swap sends it the ID a
// request asked for unless useModelName replaces that.
func audioModelID(from config.ModelConfig, id string) string {
	if modelinfo.ParseCmd(from.Cmd).Engine() != modelinfo.EngineAudio || from.UseModelName != "" || len(modelIDUses(from.Cmd)) == 0 {
		return ""
	}
	return id
}

// checkModelID confirms that a loaded cmd gives its audio.cpp model the ID
// an edit set, and no other.
func checkModelID(cmd, want string) error {
	if want == "" {
		return nil
	}
	uses := modelIDUses(cmd)
	if len(uses) == 0 {
		return fmt.Errorf("the cmd does not name the model %q for audiocpp_server after the edit", want)
	}
	for _, got := range uses {
		if got != want {
			return fmt.Errorf("the cmd would still name the model %q for audiocpp_server, which answers only to that ID; a macro in the cmd sets %s, so take it out of the macro", got, modelinfo.AudioModelIDFlag)
		}
	}
	return nil
}

// checkOptions confirms that a loaded cmd has the options the way they were
// asked for. It is what catches an argument a macro sets after the edit.
func checkOptions(cmd string, values map[string]string) error {
	args := modelinfo.ParseCmd(cmd)
	for key, want := range values {
		o, ok := modelinfo.FindOption(key)
		if !ok {
			continue
		}
		got, set := args.Option(o)
		switch {
		case want == "" && !set:
		case want == "off" && !set && o.Kind == modelinfo.KindSwitch && len(o.OffFlags) == 0:
		case set && got == want:
		case want == "":
			return fmt.Errorf("%s is still set to %q after the edit; a macro in the cmd sets it, so give it a value instead of the default", o.Label, got)
		default:
			return fmt.Errorf("%s would be %q, not %q; something later in the cmd sets it", o.Label, got, want)
		}
	}
	return nil
}

// normalizeOptions checks option values against the catalog of the server
// the model runs.
func normalizeOptions(values map[string]string, engine string) (map[string]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	out := make(map[string]string, len(values))
	for key, value := range values {
		o, ok := modelinfo.FindOption(key)
		if !ok {
			return nil, fmt.Errorf("%w: %q is not an option that can be set", ErrInvalidModel, key)
		}
		if o.EngineName() != engine {
			return nil, fmt.Errorf("%w: %s is an option of %s, and this model runs %s", ErrInvalidModel, o.Label, o.EngineName(), engine)
		}
		if strings.TrimSpace(value) == "" {
			out[key] = ""
			continue
		}
		v, err := o.Normalize(value)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidModel, err)
		}
		out[key] = v
	}
	return out, nil
}
