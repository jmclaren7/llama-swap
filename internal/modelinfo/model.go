package modelinfo

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/mostlygeek/llama-swap/internal/config"
)

// Args is a model's cmd, split into arguments.
type Args []string

// ParseCmd splits a cmd the way llama-swap does before running it.
func ParseCmd(cmd string) Args {
	args, err := config.SanitizeCommand(cmd)
	if err != nil {
		return nil
	}
	return args
}

// Value returns what the last occurrence of any of the flags is set to,
// written as "--flag value" or "--flag=value".
func (a Args) Value(flags ...string) (string, bool) {
	value, found := "", false
	for i, arg := range a {
		for _, flag := range flags {
			if arg == flag && i+1 < len(a) {
				value, found = a[i+1], true
			} else if rest, ok := strings.CutPrefix(arg, flag+"="); ok && strings.HasPrefix(flag, "--") {
				value, found = rest, true
			}
		}
	}
	return value, found
}

// last returns the index of the last argument that is one of the flags, or
// -1.
func (a Args) last(flags ...string) int {
	for i := len(a) - 1; i >= 0; i-- {
		if contains(flags, a[i]) {
			return i
		}
	}
	return -1
}

// Has reports whether any of the flags is present.
func (a Args) Has(flags ...string) bool {
	return a.last(flags...) >= 0
}

// Option returns the value the cmd sets for a catalog option. It reports
// false when the cmd leaves the option at llama-server's default.
func (a Args) Option(o Option) (string, bool) {
	if o.Kind != KindSwitch {
		return a.Value(o.Flags...)
	}
	on, off := a.last(o.Flags...), a.last(o.OffFlags...)
	switch {
	case on < 0 && off < 0:
		return "", false
	case on > off:
		return "on", true
	}
	return "off", true
}

// Options returns every catalog option the cmd sets, by option key, or nil
// when it sets none.
func (a Args) Options() map[string]string {
	var out map[string]string
	for _, o := range catalog {
		if v, ok := a.Option(o); ok {
			if out == nil {
				out = make(map[string]string)
			}
			out[o.Key] = v
		}
	}
	return out
}

// Model is what can be said about a configured model without loading it.
type Model struct {
	// Path is the model file the cmd names.
	Path string `json:"path,omitempty"`
	// Projector is the vision projector the cmd loads beside the model.
	Projector string `json:"projector,omitempty"`
	// File is absent when the file is missing or is not a GGUF.
	File *File `json:"file,omitempty"`
	// Context is the context size the cmd asks for.
	Context int `json:"context,omitempty"`
	// Capabilities are the ones the cmd turns on, in the names /v1/models
	// uses. They are what to expect, not what the server confirmed.
	Capabilities []string  `json:"capabilities,omitempty"`
	Features     []Feature `json:"features,omitempty"`
	// Options are the catalog options the cmd sets, by option key.
	Options map[string]string `json:"options,omitempty"`
}

// backends maps a marker in the server binary's name to the backend it was
// built for.
var backends = []struct{ marker, label string }{
	{"rocm", "ROCm"}, {"hip", "ROCm"}, {"cuda", "CUDA"}, {"vulkan", "Vulkan"},
	{"metal", "Metal"}, {"sycl", "SYCL"}, {"opencl", "OpenCL"}, {"cpu", "CPU"},
}

// ProjectorFlags are the spellings of the llama-server argument that loads
// a vision projector, the one to write first.
var ProjectorFlags = []string{"--mmproj", "-mm"}

// Describe reads a model's cmd, and its file through files. It returns nil
// for a cmd that does not run llama-server on a GGUF file, because the same
// flags mean other things to other servers.
func Describe(cmd string, files *Files) *Model {
	args := ParseCmd(cmd)
	if len(args) == 0 {
		return nil
	}
	path, _ := args.Value("-m", "--model")
	binary := strings.ToLower(filepath.Base(args[0]))
	if !strings.Contains(binary, "llama") && !strings.HasSuffix(strings.ToLower(path), ".gguf") {
		return nil
	}

	m := &Model{Path: path}
	var file File
	if f, ok := files.Read(path); ok {
		file = f
		m.File = &f
	}
	if n, err := strconv.Atoi(first(args.Value("--ctx-size", "-c"))); err == nil && n > 0 {
		m.Context = n
	}
	if projector, ok := args.Value(ProjectorFlags...); ok {
		m.Projector = projector
		m.Capabilities = append(m.Capabilities, "vision")
	}
	if args.Has("--embedding", "--embeddings") {
		m.Capabilities = append(m.Capabilities, "embeddings")
	}
	if args.Has("--rerank", "--reranking") {
		m.Capabilities = append(m.Capabilities, "reranker")
	}

	m.Options = args.Options()

	add := func(key, label, detail string) {
		m.Features = append(m.Features, Feature{Key: key, Label: label, Detail: detail})
	}

	for _, b := range backends {
		if strings.Contains(binary, b.marker) {
			detail := "Runs on the " + b.label + " build of llama-server"
			if dev, ok := args.Value("--device", "-dev"); ok {
				detail += ", device " + dev
			}
			add(FeatureBackend, b.label, detail)
			break
		}
	}

	for _, f := range file.Features {
		if f.Key == FeatureMoE {
			m.Features = append(m.Features, f)
		}
	}
	if n, _ := strconv.Atoi(m.Options["n-cpu-moe"]); n > 0 {
		add(FeatureCPUMoE, "MoE on CPU", fmt.Sprintf("Expert weights of the first %d layers stay in system RAM (--n-cpu-moe)", n))
	} else if m.Options["cpu-moe"] == "on" {
		add(FeatureCPUMoE, "MoE on CPU", "All expert weights stay in system RAM (--cpu-moe)")
	}

	var otherSpec []string
	mtp := false
	for _, t := range strings.Split(m.Options["spec-type"], ",") {
		switch t {
		case "draft-mtp":
			mtp = true
		case "", "none":
		default:
			otherSpec = append(otherSpec, t)
		}
	}
	switch {
	case mtp:
		detail := "Multi-token prediction is on: the model drafts its own next tokens (--spec-type draft-mtp)"
		if n := m.Options["spec-draft-n-max"]; n != "" {
			detail += ", up to " + n + " per step"
		}
		add(FeatureMTP, "MTP", detail)
	case file.MTPHead:
		m.Features = append(m.Features, Feature{
			Key: FeatureMTP, Label: "MTP", Off: true,
			Detail: "The file has a multi-token prediction head, but the cmd does not use it (--spec-type draft-mtp)",
		})
	}
	if len(otherSpec) > 0 {
		add(FeatureSpec, "Spec "+strings.Join(otherSpec, "+"), "Speculative decoding: "+strings.Join(otherSpec, ", ")+" (--spec-type)")
	}
	if draft, ok := args.Value("--spec-draft-model", "-md", "--model-draft"); ok {
		add(FeatureDraft, "Draft model", "Drafts with "+filepath.Base(draft))
	}

	if file.NgramSize > 0 {
		table := fmt.Sprintf("The per-layer %d-gram table ", file.NgramSize)
		switch m.Options["lazy-mode"] {
		case "on":
			add(FeatureNgram, "N-gram on SSD", table+"is read from disk on demand (--lazy-mode on): it takes no RAM, at a small cost in speed")
		case "off":
			add(FeatureNgram, "N-gram in RAM", table+"is kept in RAM (--lazy-mode off)")
		default:
			add(FeatureNgram, "N-gram auto", table+"is left to llama-server (--lazy-mode auto): read from disk on demand when it is over 4 GiB, kept in RAM otherwise")
		}
	}

	if n, _ := strconv.Atoi(m.Options["parallel"]); n > 1 {
		add(FeatureSlots, fmt.Sprintf("%d slots", n), fmt.Sprintf("Serves %d requests at the same time (--parallel)", n))
	}
	k, v := m.Options["cache-type-k"], m.Options["cache-type-v"]
	if (k != "" && k != "f16") || (v != "" && v != "f16") {
		label := k
		if label == "" || (v != "" && v != k) {
			label = strings.Trim(k+"/"+v, "/")
		}
		add(FeatureKV, "KV "+label, "The KV cache is stored as "+label+" instead of f16 (--cache-type-k, --cache-type-v)")
	}
	if args.Has("--lora", "--lora-scaled") {
		add(FeatureLoRA, "LoRA", "Loads a LoRA adapter (--lora)")
	}
	return m
}

func first(s string, _ bool) string { return s }
