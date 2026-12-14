package modelinfo

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Option kinds.
const (
	KindChoice = "choice"
	KindInt    = "int"
	KindFloat  = "float"
	KindSwitch = "switch"
)

// Option is one llama-server argument the config editor may set on a model.
//
// The catalog is the whole of what the editor can put into a cmd, beside the
// model file and its vision projector, which are picked from the models
// directory. Arguments that take a path, a URL, a host or a key are left out
// on purpose: an API that could set them could read or write files, or open
// the model's server to the network.
type Option struct {
	Key   string `json:"key"`
	Group string `json:"group"`
	Label string `json:"label"`
	Help  string `json:"help,omitempty"`
	Kind  string `json:"kind"`
	// Flags are the argument's spellings, the one to write first. For a
	// switch they turn it on.
	Flags []string `json:"flags"`
	// OffFlags turn a switch off. A switch without them is off when absent.
	OffFlags []string `json:"off_flags,omitempty"`
	Choices  []string `json:"choices,omitempty"`
	// ChoiceLabels says what a choice does, where its name does not.
	ChoiceLabels map[string]string `json:"choice_labels,omitempty"`
	// List lets a choice hold several values joined by commas.
	List bool     `json:"list,omitempty"`
	Min  *float64 `json:"min,omitempty"`
	Max  *float64 `json:"max,omitempty"`
	// Words are values an int option accepts beside a number.
	Words []string `json:"words,omitempty"`
	Unit  string   `json:"unit,omitempty"`
	// Default describes what llama-server does when the argument is absent.
	Default string `json:"default,omitempty"`
	// For names the file feature this option is about, so the UI can put it
	// forward for the models that have it.
	For string `json:"for,omitempty"`
}

func rng(min, max float64) (*float64, *float64) { return &min, &max }

func intOpt(key, group, label, help, def string, min, max float64, flags ...string) Option {
	o := Option{Key: key, Group: group, Label: label, Help: help, Kind: KindInt, Flags: flags, Default: def}
	o.Min, o.Max = rng(min, max)
	return o
}

func floatOpt(key, group, label, help, def string, min, max float64, flags ...string) Option {
	o := intOpt(key, group, label, help, def, min, max, flags...)
	o.Kind = KindFloat
	return o
}

func choiceOpt(key, group, label, help, def string, choices []string, flags ...string) Option {
	return Option{Key: key, Group: group, Label: label, Help: help, Kind: KindChoice, Flags: flags, Choices: choices, Default: def}
}

func switchOpt(key, group, label, help, def string, on, off []string) Option {
	return Option{Key: key, Group: group, Label: label, Help: help, Kind: KindSwitch, Flags: on, OffFlags: off, Default: def}
}

const (
	groupContext   = "Context and slots"
	groupMemory    = "Memory"
	groupSpec      = "Speculative decoding"
	groupReasoning = "Reasoning"
	groupSampling  = "Sampling defaults"
	groupVision    = "Vision"
	groupPerf      = "Performance"
)

var kvTypes = []string{"f32", "f16", "bf16", "f8_e4m3", "q8_0", "q4_0", "q4_1", "iq4_nl", "q5_0", "q5_1"}

var catalog = buildCatalog()

func buildCatalog() []Option {
	lazy := choiceOpt("lazy-mode", groupMemory, "Large tables (n-gram)",
		"Where tensors that are read row by row live, such as a per-layer n-gram embedding table. on: read from disk on demand, which saves the table's size in RAM. off: keep them in RAM. auto: on demand only for tensors over 4 GiB.",
		"auto", []string{"on", "auto", "off"}, "--lazy-mode", "-lzm")
	lazy.For = FeatureNgram
	lazy.ChoiceLabels = map[string]string{
		"on":   "on: read from disk (SSD) on demand",
		"off":  "off: keep in RAM",
		"auto": "auto: from disk when over 4 GiB",
	}

	spec := choiceOpt("spec-type", groupSpec, "Speculative decoding",
		"draft-mtp uses the model's own multi-token prediction head and needs a file that has one. The ngram types draft from text already in the context. none turns it off.",
		"none", []string{"none", "draft-mtp", "ngram-mod", "ngram-simple", "ngram-map-k", "ngram-map-k4v", "ngram-cache"}, "--spec-type")
	spec.List = true
	spec.For = FeatureMTP
	spec.ChoiceLabels = map[string]string{
		"none":      "none: off",
		"draft-mtp": "draft-mtp: the model's own MTP head",
		"ngram-mod": "ngram-mod: from the context",
	}

	gpuLayers := intOpt("n-gpu-layers", groupMemory, "GPU layers",
		"How many layers go to the GPU: a number, all, or auto.", "auto", 0, 9999,
		"--n-gpu-layers", "--gpu-layers", "-ngl")
	gpuLayers.Words = []string{"all", "auto"}

	cpuMoE := intOpt("n-cpu-moe", groupMemory, "MoE layers on CPU",
		"Keep the expert weights of the first N layers in system RAM instead of on the GPU.", "0", 0, 9999,
		"--n-cpu-moe", "-ncmoe")
	cpuMoE.For = FeatureMoE

	cacheRAM := intOpt("cache-ram", groupContext, "Prompt cache",
		"Upper limit for the prompt cache held in system RAM. -1 is no limit, 0 turns it off.", "8192", -1, 1<<20,
		"--cache-ram", "-cram")
	cacheRAM.Unit = "MiB"

	return []Option{
		intOpt("ctx-size", groupContext, "Context size",
			"Tokens of context. 0 takes the model's own. Memory use grows with it, so re-check the capacity after changing it.",
			"from the model", 0, 1<<22, "--ctx-size", "-c"),
		intOpt("parallel", groupContext, "Slots",
			"Requests served at the same time. They share the context unless the unified KV buffer is off.",
			"auto", 1, 64, "--parallel", "-np"),
		switchOpt("kv-unified", groupContext, "Unified KV buffer",
			"One KV buffer shared by all slots, instead of the context divided between them.",
			"on when slots are auto", []string{"--kv-unified", "-kvu"}, []string{"--no-kv-unified", "-no-kvu"}),
		switchOpt("context-shift", groupContext, "Context shift",
			"When the context is full, drop the oldest tokens and continue instead of stopping.",
			"off", []string{"--context-shift"}, []string{"--no-context-shift"}),
		cacheRAM,
		intOpt("ctx-checkpoints", groupContext, "Context checkpoints",
			"Checkpoints kept per slot, which let a conversation be resumed without reprocessing it.",
			"32", 0, 1024, "--ctx-checkpoints", "-ctxcp", "--swa-checkpoints"),

		lazy,
		choiceOpt("load-mode", groupMemory, "Load mode",
			"How the file is read. mlock keeps the model from being swapped out.",
			"auto", []string{"auto", "none", "mmap", "mlock", "mmap+mlock", "dio"}, "--load-mode", "-lm"),
		gpuLayers,
		cpuMoE,
		switchOpt("cpu-moe", groupMemory, "All MoE weights on CPU",
			"Keep every expert weight in system RAM.", "off", []string{"--cpu-moe", "-cmoe"}, nil),
		choiceOpt("cache-type-k", groupMemory, "KV cache type (K)",
			"A quantized KV cache takes less memory per token of context, at some cost in quality.",
			"f16", kvTypes, "--cache-type-k", "-ctk"),
		choiceOpt("cache-type-v", groupMemory, "KV cache type (V)", "", "f16", kvTypes, "--cache-type-v", "-ctv"),
		choiceOpt("flash-attn", groupMemory, "Flash attention", "", "auto", []string{"on", "off", "auto"}, "--flash-attn", "-fa"),

		spec,
		intOpt("spec-draft-n-max", groupSpec, "Draft tokens, max", "Most tokens drafted per step.", "3", 1, 256, "--spec-draft-n-max"),
		intOpt("spec-draft-n-min", groupSpec, "Draft tokens, min", "A shorter draft is not used.", "0", 0, 256, "--spec-draft-n-min"),
		floatOpt("spec-draft-p-min", groupSpec, "Draft probability, min",
			"Stop drafting when the next token is less likely than this.", "0", 0, 1, "--spec-draft-p-min", "--draft-p-min"),

		choiceOpt("reasoning", groupReasoning, "Thinking",
			"Whether the model thinks before answering. auto follows the chat template.",
			"auto", []string{"on", "off", "auto"}, "--reasoning", "-rea"),
		intOpt("reasoning-budget", groupReasoning, "Thinking budget",
			"Tokens of thinking allowed. -1 is unlimited, 0 ends thinking at once.", "-1", -1, 1<<20, "--reasoning-budget"),
		choiceOpt("reasoning-effort", groupReasoning, "Thinking effort",
			"The effort level handed to the chat template.",
			"default", []string{"default", "minimal", "low", "medium", "high", "xhigh", "max"}, "--reasoning-effort"),
		switchOpt("jinja", groupReasoning, "Model's chat template",
			"Use the chat template stored in the model file. Tool calling needs it.",
			"on", []string{"--jinja"}, []string{"--no-jinja"}),

		floatOpt("temp", groupSampling, "Temperature", "Used when a request does not set its own.", "0.8", 0, 5, "--temp", "--temperature"),
		intOpt("top-k", groupSampling, "Top-k", "0 turns it off.", "40", 0, 100000, "--top-k"),
		floatOpt("top-p", groupSampling, "Top-p", "1 turns it off.", "0.95", 0, 1, "--top-p"),
		floatOpt("min-p", groupSampling, "Min-p", "0 turns it off.", "0.05", 0, 1, "--min-p"),
		floatOpt("repeat-penalty", groupSampling, "Repeat penalty", "1 turns it off.", "1", 0, 3, "--repeat-penalty"),
		floatOpt("presence-penalty", groupSampling, "Presence penalty", "", "0", -2, 2, "--presence-penalty"),
		floatOpt("frequency-penalty", groupSampling, "Frequency penalty", "", "0", -2, 2, "--frequency-penalty"),
		intOpt("predict", groupSampling, "Max new tokens", "-1 is no limit.", "-1", -1, 1<<22, "--predict", "--n-predict", "-n"),

		switchOpt("mmproj-offload", groupVision, "Projector on the GPU",
			"Run the vision projector on the GPU. Off keeps it in system RAM, which is slower on each image.",
			"on", []string{"--mmproj-offload"}, []string{"--no-mmproj-offload"}),
		intOpt("image-min-tokens", groupVision, "Image tokens, min",
			"Fewest tokens an image takes, for models that scale images to fit.", "from the model", 1, 1<<20, "--image-min-tokens"),
		intOpt("image-max-tokens", groupVision, "Image tokens, max",
			"Most tokens an image takes. A lower value saves context and time on large images.", "from the model", 1, 1<<20, "--image-max-tokens"),

		intOpt("threads", groupPerf, "CPU threads", "-1 lets llama-server choose.", "-1", -1, 1024, "--threads", "-t"),
		intOpt("batch-size", groupPerf, "Batch size", "Logical maximum batch size.", "2048", 1, 65536, "--batch-size", "-b"),
		intOpt("ubatch-size", groupPerf, "Micro-batch size", "Physical maximum batch size.", "512", 1, 65536, "--ubatch-size", "-ub"),
		switchOpt("warmup", groupPerf, "Warm-up run",
			"Run the model once empty after loading, so the first request is not the slow one.",
			"on", []string{"--warmup"}, []string{"--no-warmup"}),
	}
}

// Options returns the catalog, in display order.
func Options() []Option {
	return catalog
}

// FindOption returns the catalog entry with the given key.
func FindOption(key string) (Option, bool) {
	for _, o := range catalog {
		if o.Key == key {
			return o, true
		}
	}
	return Option{}, false
}

var numberPattern = regexp.MustCompile(`^-?\d+(\.\d+)?$`)

// Normalize checks a value for the option and returns it the way it is
// written into a cmd. A switch takes "on" or "off".
func (o Option) Normalize(value string) (string, error) {
	value = strings.TrimSpace(value)
	bad := func(format string, args ...any) (string, error) {
		return "", fmt.Errorf("%s: %s", o.Label, fmt.Sprintf(format, args...))
	}
	switch o.Kind {
	case KindSwitch:
		if value == "on" || value == "off" {
			return value, nil
		}
		return bad("takes on or off, not %q", value)
	case KindChoice:
		parts := []string{value}
		if o.List {
			parts = strings.Split(value, ",")
		}
		for _, part := range parts {
			if !contains(o.Choices, part) {
				return bad("%q is not one of %s", part, strings.Join(o.Choices, ", "))
			}
		}
		return value, nil
	case KindInt, KindFloat:
		if contains(o.Words, value) {
			return value, nil
		}
		if !numberPattern.MatchString(value) || (o.Kind == KindInt && strings.Contains(value, ".")) {
			return bad("%q is not a number", value)
		}
		n, err := strconv.ParseFloat(value, 64)
		if err != nil {
			return bad("%q is not a number", value)
		}
		if (o.Min != nil && n < *o.Min) || (o.Max != nil && n > *o.Max) {
			return bad("%s is outside %s to %s", value, formatBound(o.Min), formatBound(o.Max))
		}
		return value, nil
	}
	return bad("cannot be set")
}

func formatBound(f *float64) string {
	if f == nil {
		return "any"
	}
	return strconv.FormatFloat(*f, 'f', -1, 64)
}

func contains(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}
