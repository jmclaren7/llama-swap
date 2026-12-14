package configedit

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

const emptyConfig = `# yaml-language-server: $schema=https://raw.githubusercontent.com/mostlygeek/llama-swap/refs/heads/main/docs/config-schema.json
#
# Created by llama-swap. Add models on the Downloads page of the web UI, or
# write them here. Every setting is described in
# https://github.com/mostlygeek/llama-swap/blob/main/docs/config.example.yaml

models: {}
`

// CreateConfig writes a config without models to path when there is no file
// yet. It reports whether it did.
func CreateConfig(path string) (bool, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, os.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_, err = f.WriteString(emptyConfig)
	return true, errors.Join(err, f.Close())
}

// NewServer is the program a model runs that is not a copy of another one.
// Its cmd comes from a fixed template, so like a copy it cannot introduce a
// command of the caller's choosing.
type NewServer struct {
	// Path is the llama-server to run.
	Path string
	// Embedding starts it for an embedding model.
	Embedding bool
	// Pools are the capacity pools the model has to declare a value in.
	Pools []string
}

// newModelID stands in for the model's ID in the template. No model can have
// it: IDs do not hold spaces.
const newModelID = "new model"

// template returns the built-in block as if it were a model in a config, so
// that it goes through the same changes and checks as a copied one.
func (n NewServer) template() (*block, error) {
	if !modelArgValue.MatchString(n.Path) {
		return nil, fmt.Errorf("%w: the path %q has characters that are not safe in a cmd", ErrInvalidModel, n.Path)
	}
	text := "models:\n  \"" + newModelID + "\":\n    cmd: |\n      " + n.Path + " --host 127.0.0.1 --port ${PORT}\n      -m model.gguf\n"
	if n.Embedding {
		text += "      --embedding\n"
	}
	if len(n.Pools) > 0 {
		text += "    capacities:\n"
		for _, pool := range n.Pools {
			text += "      " + quoteKey(pool) + ": " + strconv.Itoa(0) + "\n"
		}
	}
	f, err := parseFile("the built-in template", []byte(text))
	if err != nil {
		return nil, err
	}
	return findBlock([]*sourceFile{f}, newModelID)
}

// placement is where a new model's lines go.
type placement struct {
	f *sourceFile
	// edits make room first, such as turning "models: {}" into "models:".
	edits []edit
	// line is the index the lines are inserted at.
	line int
	// gap puts a blank line in front.
	gap               bool
	keyIndent, indent string
	quoted            bool
}

// noModels matches the models key when it holds nothing.
var noModels = regexp.MustCompile(`^models:\s*(?:\{\s*\}|~|null)?\s*(#.*)?$`)

// placeNew finds the place for a model that is not a copy: after the last
// model, or under a models key that is empty or not there yet.
func placeNew(files []*sourceFile) (placement, error) {
	p := placement{keyIndent: "  ", indent: "    ", quoted: true}
	if len(files) == 0 {
		return p, fmt.Errorf("%w: there is no config file to add a model to", ErrUnsupported)
	}
	for _, f := range files {
		if f.models == nil || len(f.models.Content) < 2 {
			continue
		}
		if f.models.Style&yaml.FlowStyle != 0 {
			return p, fmt.Errorf("%w: the models in %s are written in braces", ErrUnsupported, f.path)
		}
		last := f.models.Content[len(f.models.Content)-2]
		b, err := findBlock(files, last.Value)
		if err != nil {
			return p, err
		}
		return placement{f: f, line: b.end, gap: true, keyIndent: b.keyIndent, indent: b.indent, quoted: b.quoted}, nil
	}

	for _, f := range files {
		if f.root == nil {
			continue
		}
		key, _ := mappingValue(f.root, "models")
		if key == nil {
			continue
		}
		at := key.Line - 1
		m := noModels.FindStringSubmatch(strings.TrimRight(f.lines[at], "\r"))
		if m == nil {
			return p, fmt.Errorf("%w: the models key in %s is not written as a block", ErrUnsupported, f.path)
		}
		p.f, p.line = f, at+1
		p.edits = []edit{{line: at, remove: 1, insert: []string{f.eol(strings.TrimSpace("models: " + m[1]))}}}
		return p, nil
	}

	f := files[0]
	if f.root != nil && f.root.Style&yaml.FlowStyle != 0 {
		return p, fmt.Errorf("%w: %s is written in braces", ErrUnsupported, f.path)
	}
	p.f, p.line = f, lastContent(f.lines)
	insert := []string{f.eol("models:")}
	if p.line > 0 {
		insert = []string{f.eol(""), f.eol("models:")}
	}
	p.edits = []edit{{line: p.line, remove: len(f.lines) - p.line, insert: append(slices.Clone(insert), "")}}
	p.line += len(insert)
	return p, nil
}
