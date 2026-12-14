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
// false when the cmd leaves the option at the server's default.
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

// AudioModelIDFlag gives an audio.cpp model the ID audiocpp_server answers
// to. A request for any other ID is refused.
const AudioModelIDFlag = "--model-id"

// Engine names the server the cmd runs: sd-server for stable-diffusion.cpp,
// audiocpp_server for audio.cpp, llama-server for llama.cpp, or "" for one
// the catalog does not know.
func (a Args) Engine() string {
	if len(a) == 0 {
		return ""
	}
	binary := strings.ToLower(filepath.Base(a[0]))
	switch {
	case strings.HasPrefix(binary, "sd-server"), strings.HasPrefix(binary, "sd-cli"), a.Has("--diffusion-model"):
		return EngineSD
	// audio.cpp also loads a .gguf with --model, so it is told apart before
	// that is taken for llama-server.
	case strings.HasPrefix(binary, "audiocpp"), a.Has("--family") && a.Has("--task"):
		return EngineAudio
	case strings.Contains(binary, "llama"):
		return EngineLlama
	}
	if path, _ := a.Value("-m", "--model"); strings.HasSuffix(strings.ToLower(path), ".gguf") {
		return EngineLlama
	}
	return ""
}

// ModelFile returns the file the cmd loads as its model: the diffusion model
// of an image model, the -m file otherwise.
func (a Args) ModelFile() string {
	if path, ok := a.Value("--diffusion-model"); ok {
		return path
	}
	path, _ := a.Value("-m", "--model")
	return path
}

// ComponentRole is a kind of file an image model loads beside its diffusion
// model, and the argument that names it.
type ComponentRole struct {
	Role  string   `json:"role"`
	Label string   `json:"label"`
	Flags []string `json:"flags"`
}

var componentRoles = []ComponentRole{
	{"vae", "VAE", []string{"--vae"}},
	{"llm", "Text encoder", []string{"--llm", "--qwen2vl"}},
	{"llm_vision", "Text encoder's vision tower", []string{"--llm_vision", "--qwen2vl_vision"}},
	{"connectors", "Embeddings connectors", []string{"--embeddings-connectors"}},
	{"clip_l", "CLIP-L text encoder", []string{"--clip_l"}},
	{"clip_g", "CLIP-G text encoder", []string{"--clip_g"}},
	{"t5xxl", "T5-XXL text encoder", []string{"--t5xxl"}},
}

// ComponentRoles lists the component kinds, the usual ones first.
func ComponentRoles() []ComponentRole {
	return componentRoles
}

// FindComponentRole returns the component kind with the given role.
func FindComponentRole(role string) (ComponentRole, bool) {
	for _, r := range componentRoles {
		if r.Role == role {
			return r, true
		}
	}
	return ComponentRole{}, false
}

// Component is a file an image model's cmd loads beside its diffusion model.
type Component struct {
	Role  string `json:"role"`
	Label string `json:"label"`
	Path  string `json:"path"`
}

// Components returns the component files the cmd names.
func (a Args) Components() []Component {
	var out []Component
	for _, r := range componentRoles {
		if path, ok := a.Value(r.Flags...); ok {
			out = append(out, Component{Role: r.Role, Label: r.Label, Path: path})
		}
	}
	return out
}

// Options returns every catalog option of the cmd's engine that the cmd
// sets, by option key, or nil when it sets none.
func (a Args) Options() map[string]string {
	var out map[string]string
	for _, o := range OptionsFor(a.Engine()) {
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
	// Engine is the server the cmd runs: llama-server, sd-server or
	// audiocpp_server.
	Engine string `json:"engine"`
	// Path is the model file the cmd names. For an image model it is the
	// diffusion model.
	Path string `json:"path,omitempty"`
	// Components are the files an image model loads beside it.
	Components []Component `json:"components,omitempty"`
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

// backendFeature says which build of the server the cmd runs, going by the
// binary's name.
func backendFeature(args Args, server string) (Feature, bool) {
	binary := strings.ToLower(filepath.Base(args[0]))
	for _, b := range backends {
		if strings.Contains(binary, b.marker) {
			detail := "Runs on the " + b.label + " build of " + server
			if dev, ok := args.Value("--device", "-dev"); ok {
				detail += ", device " + dev
			}
			return Feature{Key: FeatureBackend, Label: b.label, Detail: detail}, true
		}
	}
	return Feature{}, false
}

// describeImage reads the cmd of an image model, which runs
// stable-diffusion.cpp's sd-server.
func describeImage(args Args, files *Files) *Model {
	m := &Model{Engine: EngineSD, Path: args.ModelFile(), Components: args.Components(), Options: args.Options()}
	// Making images is what sd-server does. Whether it also edits them
	// depends on the model, which the cmd does not say.
	m.Capabilities = []string{"image_generation"}
	if f, ok := files.Read(m.Path); ok {
		if f.Kind == KindModel {
			f.Kind = KindDiffusion
		}
		m.File = &f
	}
	add := func(key, label, detail string) {
		m.Features = append(m.Features, Feature{Key: key, Label: label, Detail: detail})
	}
	if f, ok := backendFeature(args, "sd-server"); ok {
		m.Features = append(m.Features, f)
	}
	if n := m.Options["sd-steps"]; n != "" {
		add(FeatureSteps, n+" steps", "An image takes "+n+" sampling steps unless the request asks for another number (--steps)")
	}
	switch ttl := m.Options["sd-weight-residency-ttl"]; ttl {
	case "", "-1":
	case "0":
		add(FeatureResidency, "Frees memory when idle", "The model's files are unloaded when a request finishes and loaded again for the next one (--weight-residency-ttl 0)")
	default:
		add(FeatureResidency, "Frees memory after "+ttl+" s", "The model's files are unloaded after "+ttl+" seconds without a request (--weight-residency-ttl)")
	}
	if m.Options["sd-offload-to-cpu"] == "on" {
		add(FeatureOffload, "Weights in RAM", "The files are held in system RAM and copied to the GPU only while they are used (--offload-to-cpu)")
	}
	return m
}

// audioTasks maps the audio.cpp tasks with an OpenAI-style endpoint to the
// capability each one gives a model. The other tasks are run through
// /audioapi/v1/tasks/run.
var audioTasks = map[string]string{
	"tts": "audio_speech",
	"asr": "audio_transcriptions",
}

// audioBackends maps a value of audiocpp_server's --backend to its name.
var audioBackends = map[string]string{
	"cpu": "CPU", "vulkan": "Vulkan", "cuda": "CUDA", "hip": "ROCm", "rocm": "ROCm",
	"metal": "Metal", "sycl": "SYCL", "webgpu": "WebGPU",
}

// describeAudio reads the cmd of an audio model, which runs audio.cpp's
// audiocpp_server.
func describeAudio(args Args, files *Files) *Model {
	m := &Model{Engine: EngineAudio, Path: args.ModelFile(), Options: args.Options()}
	if f, ok := files.Read(m.Path); ok {
		m.File = &f
	}
	add := func(key, label, detail string) {
		m.Features = append(m.Features, Feature{Key: key, Label: label, Detail: detail})
	}
	// The backend is an argument here, not a build of its own.
	if label, ok := audioBackends[m.Options["audio-backend"]]; ok {
		add(FeatureBackend, label, "Runs on audio.cpp's "+label+" backend (--backend)")
	}
	task, _ := args.Value("--task")
	if capability, ok := audioTasks[task]; ok {
		m.Capabilities = []string{capability}
	} else if task != "" {
		add(FeatureTask, "Task "+task, "Runs audio.cpp's "+task+" task (--task), which is called through /audioapi/v1/tasks/run")
	}
	if family, ok := args.Value("--family"); ok {
		add(FeatureFamily, family, "The audio.cpp model family (--family)")
	}
	if voice := m.Options["audio-voice-id"]; voice != "" {
		add(FeatureVoice, "Voice "+voice, "The voice of a speech request that names none (--voice-id)")
	}
	if m.Options["audio-mode"] == "streaming" {
		add(FeatureStreaming, "Streaming", "Its session takes audio as it arrives, for the live endpoints (--mode streaming)")
	}
	if ms, _ := strconv.Atoi(m.Options["audio-idle-unload-ms"]); ms > 0 {
		after := strconv.FormatFloat(float64(ms)/1000, 'f', -1, 64)
		add(FeatureResidency, "Frees memory after "+after+" s", "The server drops the model after "+after+" seconds without a request and loads it again for the next one (--idle-unload-ms)")
	}
	return m
}

// Describe reads a model's cmd, and its file through files. It returns nil
// for a cmd that runs none of llama-server on a GGUF file, sd-server and
// audiocpp_server, because the same flags mean other things to other
// servers.
func Describe(cmd string, files *Files) *Model {
	args := ParseCmd(cmd)
	switch args.Engine() {
	case EngineSD:
		return describeImage(args, files)
	case EngineAudio:
		return describeAudio(args, files)
	case EngineLlama:
	default:
		return nil
	}
	path, _ := args.Value("-m", "--model")

	m := &Model{Engine: EngineLlama, Path: path}
	var file File
	if f, ok := files.Read(path); ok {
		file = f
		m.File = &f
	}
	if n, err := strconv.Atoi(first(args.Value("--ctx-size", "-c"))); err == nil && n > 0 {
		m.Context = n
	}
	hears := false
	if projector, ok := args.Value(ProjectorFlags...); ok {
		m.Projector = projector
		// A projector gives a model sight unless its file says that all it
		// has is an audio encoder.
		p, known := files.Read(projector)
		hears = known && p.Audio
		if !hears || p.Vision {
			m.Capabilities = append(m.Capabilities, "vision")
		}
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

	if f, ok := backendFeature(args, "llama-server"); ok {
		m.Features = append(m.Features, f)
	}
	if hears {
		add(FeatureAudioIn, "Audio input", "The projector has an audio encoder, so the model takes sound as input (--mmproj)")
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
