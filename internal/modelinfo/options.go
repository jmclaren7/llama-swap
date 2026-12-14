package modelinfo

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Option kinds.
const (
	KindChoice = "choice"
	KindInt    = "int"
	KindFloat  = "float"
	KindSwitch = "switch"
	// KindText is a short name, such as a voice. Its Pattern is all it may
	// hold.
	KindText = "text"
)

// Option is one server argument the config editor may set on a model.
//
// The catalog is the whole of what the editor can put into a cmd, beside the
// model file and the files it loads with it, which are picked from the
// models directory. Arguments that take a path, a URL, a host or a key are
// left out on purpose: an API that could set them could read or write files,
// or open the model's server to the network.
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
	// Pattern is the regular expression a text option's value must match.
	Pattern string `json:"pattern,omitempty"`
	Unit    string `json:"unit,omitempty"`
	// Default describes what the server does when the argument is absent.
	Default string `json:"default,omitempty"`
	// For names the file feature this option is about, so the UI can put it
	// forward for the models that have it.
	For string `json:"for,omitempty"`
	// Engine is the server the option belongs to. "" is llama-server.
	Engine string `json:"engine,omitempty"`
}

// Engines are the servers whose arguments the catalog knows.
const (
	EngineLlama = "llama-server"
	EngineSD    = "sd-server"
	EngineAudio = "audiocpp_server"
)

// ForImage and ForSpeech are the For values of the image and the speech
// options worth showing first.
const (
	ForImage  = "image"
	ForSpeech = "speech"
)

// EngineName is the server the option belongs to.
func (o Option) EngineName() string {
	if o.Engine == "" {
		return EngineLlama
	}
	return o.Engine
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

func textOpt(key, group, label, help, def, pattern string, flags ...string) Option {
	return Option{Key: key, Group: group, Label: label, Help: help, Kind: KindText, Flags: flags, Default: def, Pattern: pattern}
}

const (
	groupContext   = "Context and slots"
	groupMemory    = "Memory"
	groupSpec      = "Speculative decoding"
	groupReasoning = "Reasoning"
	groupSampling  = "Sampling defaults"
	groupVision    = "Vision"
	groupPerf      = "Performance"

	groupImage       = "Image defaults"
	groupImageMemory = "Image memory"

	groupAudioRequest = "Request defaults"
	groupAudioOutput  = "Speech output"
	groupAudioServer  = "Server"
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

	return slices.Concat(sdOptions(), audioOptions(), llamaOptions(lazy, spec, gpuLayers, cpuMoE, cacheRAM))
}

// audioOptions are audio.cpp's audiocpp_server arguments, with keys that
// start with audio-. The server takes any argument without complaint and
// ignores the ones it does not know, so each one here was seen to change
// what the server does. --speaking-rate is not among them because the server
// ignored it, and the sampling arguments are left out until they are seen to
// work on a model that samples.
func audioOptions() []Option {
	voice := textOpt("audio-voice-id", groupAudioRequest, "Default voice",
		"The voice of a speech request that names none. It is one of the model's own voices, or several blended, as in af_heart(1)+af_bella(0.5).",
		"from the model", `^[A-Za-z0-9_.()+-]{1,128}$`, "--voice-id")
	voice.For = ForSpeech
	language := textOpt("audio-language", groupAudioRequest, "Default language",
		"The language code of a request that names none, such as en-us or zh. A voice made for another language refuses it.",
		"from the voice, or detected", `^[A-Za-z0-9_-]{1,32}$`, "--language")

	gain := floatOpt("audio-output-gain-db", groupAudioOutput, "Output gain",
		"Makes whole speech responses louder or quieter. A streamed speech request is refused while it is not 0.",
		"0", -60, 60, "--output-gain-db")
	gain.Unit = "dB"
	peak := choiceOpt("audio-peak-policy", groupAudioOutput, "Peaks",
		"What happens to samples over full scale.", "hard_clip", []string{"hard_clip", "lookahead"}, "--peak-policy")
	peak.ChoiceLabels = map[string]string{
		"hard_clip": "hard_clip: cut them off",
		"lookahead": "lookahead: turn the level down ahead of them",
	}
	ceiling := floatOpt("audio-ceiling-dbfs", groupAudioOutput, "Peak ceiling",
		"The highest level the lookahead limiter lets through.", "-1", -60, 0, "--ceiling-dbfs")
	ceiling.Unit = "dBFS"

	backend := choiceOpt("audio-backend", groupAudioServer, "Backend",
		"What the model runs on. The installed build has to include it: audiocpp_server --version lists the ones it has.",
		"cuda", []string{"cpu", "vulkan", "cuda", "hip", "rocm", "metal", "sycl", "webgpu"}, "--backend")
	backend.ChoiceLabels = map[string]string{"hip": "hip: AMD ROCm", "rocm": "rocm: AMD ROCm, same as hip"}
	mode := choiceOpt("audio-mode", groupAudioServer, "Session mode",
		"offline takes whole requests. streaming is for the live endpoints, which take audio as it arrives; a model can then be stricter about whole files, as Parakeet is, which takes only mono 16 kHz audio.",
		"offline", []string{"offline", "streaming"}, "--mode")
	idle := intOpt("audio-idle-unload-ms", groupAudioServer, "Free memory when idle",
		"The server drops the model after this long without a request and loads it again for the next one. 0 keeps it loaded. llama-swap's own unload stops the whole server instead.",
		"0", 0, 86400000, "--idle-unload-ms")
	idle.Unit = "ms"
	minFree := intOpt("audio-min-free-memory-mb", groupAudioServer, "Memory to leave free",
		"The model is not loaded unless this much system and GPU memory would stay free. 0 turns the check off.",
		"0", 0, 1<<20, "--min-free-memory-mb")
	minFree.Unit = "MiB"

	opts := []Option{
		voice, language,
		gain, peak, ceiling,
		backend, mode,
		intOpt("audio-threads", groupAudioServer, "CPU threads", "", "4", 1, 1024, "--threads"),
		idle, minFree,
	}
	for i := range opts {
		opts[i].Engine = EngineAudio
	}
	return opts
}

// sdOptions are stable-diffusion.cpp's sd-server arguments. Their keys start
// with sd-, because several share a spelling with a llama-server argument.
// The generation ones are defaults: a request can ask for other values.
func sdOptions() []Option {
	samplers := []string{
		"euler", "euler_a", "heun", "dpm2", "dpm++2s_a", "dpm++2m", "dpm++2mv2", "ipndm", "ipndm_v", "lcm",
		"ddim_trailing", "tcd", "res_multistep", "res_2s", "er_sde", "euler_cfg_pp", "euler_a_cfg_pp", "euler_ge",
		"dpm++2m_sde", "dpm++2m_sde_bt", "lms",
	}
	schedulers := []string{
		"discrete", "karras", "exponential", "ays", "gits", "sgm_uniform", "simple", "smoothstep", "kl_optimal", "lcm",
		"bong_tangent", "ltx2", "logit_normal", "flux2", "flux", "beta", "llada_image",
	}
	sigmas := []string{
		"qwen-image-2.1-turbo", "p-h3-image", "minimax-h3-image", "hyperflow-h3-flash-4", "hyperflow-h3-flash-6", "hyperflow-h3-flash-8",
	}

	steps := intOpt("sd-steps", groupImage, "Steps", "Sampling steps per image. A distilled model is made for one number of steps.", "20", 1, 1000, "--steps")
	width := intOpt("sd-width", groupImage, "Width", "Image width in pixels when a request names no size.", "512", 64, 16384, "--width", "-W")
	height := intOpt("sd-height", groupImage, "Height", "Image height in pixels when a request names no size.", "512", 64, 16384, "--height", "-H")
	cfg := floatOpt("sd-cfg-scale", groupImage, "CFG scale", "How strongly the prompt is followed. 1 turns guidance off, which is what a distilled model expects.", "7.0", 0, 100, "--cfg-scale")
	sampler := choiceOpt("sd-sampling-method", groupImage, "Sampler", "", "by model", samplers, "--sampling-method")
	residency := intOpt("sd-weight-residency-ttl", groupImageMemory, "Keep files loaded",
		"Seconds the model's files stay loaded after a request. -1 keeps them until the model is unloaded, 0 frees them at once: each image then loads them again, which takes a few seconds.",
		"-1", -1, 86400, "--weight-residency-ttl")
	residency.Unit = "s"
	for _, o := range []*Option{&steps, &width, &height, &cfg, &sampler, &residency} {
		o.For = ForImage
	}
	maxVRAM := floatOpt("sd-max-vram", groupImageMemory, "GPU memory budget",
		"Most GPU memory the model's files and buffers may take. What does not fit stays in system RAM and is slower. 0 uses what is free.",
		"0", -1024, 1024, "--max-vram")
	maxVRAM.Unit = "GiB"
	maxRAM := floatOpt("sd-max-ram", groupImageMemory, "System RAM budget", "Most system RAM the model's files may take. 0 is no limit.", "0", 0, 4096, "--max-ram")
	maxRAM.Unit = "GiB"

	opts := []Option{
		steps, width, height, cfg, sampler,
		choiceOpt("sd-scheduler", groupImage, "Scheduler", "How the noise levels of the steps are spaced.", "by model", schedulers, "--scheduler"),
		choiceOpt("sd-sigmas", groupImage, "Sigma preset", "A fixed list of noise levels made for one model. It replaces the scheduler.", "none", sigmas, "--sigmas"),
		floatOpt("sd-guidance", groupImage, "Distilled guidance", "For models that take the guidance scale as an input.", "3.5", 0, 100, "--guidance"),
		floatOpt("sd-img-cfg-scale", groupImage, "Image CFG scale", "How strongly an edit follows its reference image.", "the CFG scale", 0, 100, "--img-cfg-scale"),
		floatOpt("sd-strength", groupImage, "Strength", "How far image-to-image moves away from the input image.", "0.75", 0, 1, "--strength"),
		intOpt("sd-seed", groupImage, "Seed", "A negative value picks a new seed for each image.", "random", -1, 1<<31-1, "--seed", "-s"),
		choiceOpt("sd-rng", groupImage, "Random numbers", "cpu gives the same image for a seed on every backend.", "cuda", []string{"std_default", "cuda", "cpu"}, "--rng"),

		residency,
		switchOpt("sd-offload-to-cpu", groupImageMemory, "Keep weights in RAM",
			"Hold the files in system RAM and copy each to the GPU only while it is used.", "off", []string{"--offload-to-cpu"}, nil),
		maxVRAM, maxRAM,
		switchOpt("sd-vae-tiling", groupImageMemory, "VAE tiling", "Decode the image in tiles, which takes less memory on large images.", "off", []string{"--vae-tiling"}, nil),
		choiceOpt("sd-auto-fit", groupImageMemory, "Fit to free memory", "Move files between the GPU and system RAM to fit what is free.", "on", []string{"on", "off"}, "--auto-fit"),
		choiceOpt("sd-flash-attn", groupImageMemory, "Flash attention", "", "auto", []string{"on", "off", "auto"}, "--flash-attn"),
		intOpt("sd-threads", groupImageMemory, "CPU threads", "", "all cores", 1, 1024, "--threads", "-t"),
	}
	for i := range opts {
		opts[i].Engine = EngineSD
	}
	return opts
}

func llamaOptions(lazy, spec, gpuLayers, cpuMoE, cacheRAM Option) []Option {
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

// Options returns the catalog of every engine, in display order.
func Options() []Option {
	return catalog
}

// OptionsFor returns one engine's options.
func OptionsFor(engine string) []Option {
	var out []Option
	for _, o := range catalog {
		if o.EngineName() == engine {
			out = append(out, o)
		}
	}
	return out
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
	case KindText:
		if ok, err := regexp.MatchString(o.Pattern, value); err != nil || o.Pattern == "" || !ok {
			return bad("%q is not a name that can be written into the cmd", value)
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
