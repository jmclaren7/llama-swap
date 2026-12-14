// Package modelinfo works out what a model is and how it is run without
// starting it: from the metadata of its GGUF file and from the arguments in
// its cmd. It also holds the catalog of server options the config editor may
// set.
package modelinfo

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mostlygeek/llama-swap/internal/gguf"
	"github.com/mostlygeek/llama-swap/internal/modeldl"
)

// Feature keys. The UI styles badges by key.
const (
	FeatureMoE     = "moe"
	FeatureMTP     = "mtp"
	FeatureNgram   = "ngram"
	FeatureSpec    = "spec"
	FeatureDraft   = "draft"
	FeatureBackend = "backend"
	FeatureSlots   = "slots"
	FeatureKV      = "kv"
	FeatureLoRA    = "lora"
	FeatureCPUMoE  = "cpu_moe"
	// Features of an image model.
	FeatureSteps     = "steps"
	FeatureResidency = "residency"
	FeatureOffload   = "offload"
	// Features of an audio.cpp model.
	FeatureFamily    = "family"
	FeatureTask      = "task"
	FeatureVoice     = "voice"
	FeatureStreaming = "streaming"
	// FeatureAudioIn is a llama-server model whose projector hears.
	FeatureAudioIn = "audio_in"
)

// File kinds.
const (
	KindModel     = "model"
	KindProjector = "projector"
	KindEmbedding = "embedding"
	// KindDiffusion is the diffusion model of an image or video model, which
	// stable-diffusion.cpp loads with a VAE and a text encoder beside it.
	KindDiffusion = "diffusion"
	// KindAudio is a model in audio.cpp's own GGUF layout: speech,
	// transcription and other audio tasks. llama-server cannot load it.
	KindAudio = "audio"
)

// audioArchitecture is what audio.cpp writes as the architecture of every
// model it converts. The model's family is a key of its own.
const (
	audioArchitecture = "audiocpp"
	audioFamilyKey    = "audiocpp.model_spec.family"
)

// diffusionArchitectures are the names converters write into the GGUF of a
// diffusion model. Such a file has no context length and no tokenizer.
var diffusionArchitectures = []string{
	"flux", "sd1", "sdxl", "sd3", "aura", "hidream", "cosmos", "ltxv", "hyvid", "wan", "lumina2", "qwen_image",
}

// Feature is one thing about a model that changes how it works.
type Feature struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Detail string `json:"detail,omitempty"`
	// Off marks something the file can do that the cmd leaves unused.
	Off bool `json:"off,omitempty"`
}

// File is what a GGUF file says about itself.
type File struct {
	Kind         string `json:"kind"`
	Architecture string `json:"architecture,omitempty"`
	Name         string `json:"name,omitempty"`
	SizeLabel    string `json:"size_label,omitempty"`
	Quant        string `json:"quant,omitempty"`
	// TrainContext is the context length the model was trained with, not
	// the one it is loaded with.
	TrainContext int `json:"train_context,omitempty"`
	// Experts and ExpertsUsed are set for a mixture-of-experts model.
	Experts     int `json:"experts,omitempty"`
	ExpertsUsed int `json:"experts_used,omitempty"`
	// MTPHead reports a multi-token prediction head, which lets the model
	// draft its own next tokens.
	MTPHead bool `json:"mtp_head,omitempty"`
	// NgramSize is set when the model has a per-layer n-gram embedding
	// table, the large tensor --lazy-mode can leave on disk.
	NgramSize int `json:"ngram_size,omitempty"`
	// EmbeddingLength is the width of a model's token embeddings. A vision
	// projector fits a model when it projects to this width.
	EmbeddingLength int `json:"embedding_length,omitempty"`
	// ProjectionDim and ProjectorType are set for a projector.
	ProjectionDim int    `json:"projection_dim,omitempty"`
	ProjectorType string `json:"projector_type,omitempty"`
	// Vision and Audio say which encoders a projector declares. A model sees
	// through one and hears through the other.
	Vision bool `json:"vision,omitempty"`
	Audio  bool `json:"audio,omitempty"`
	// Family is the audio.cpp model family of an audio model, which its cmd
	// has to name with --family.
	Family   string    `json:"family,omitempty"`
	Features []Feature `json:"features,omitempty"`

	// names are the model names in the metadata, reduced to letters and
	// digits, which is what a projector and its model have in common.
	names []string
}

// Projector fits, from surest to none.
const (
	FitYes   = "yes"
	FitMaybe = "maybe"
	FitNo    = "no"
)

// ProjectorFit says whether projector can give model image input, and why
// not when it cannot. FitYes is a projector made for the model: the same
// width and the same model name. FitMaybe is the same width under another
// name, which llama-server loads but which may not have been trained
// together.
func ProjectorFit(model, projector File) (fit, reason string) {
	if projector.Kind != KindProjector {
		return FitNo, "not a projector file"
	}
	if model.EmbeddingLength > 0 && projector.ProjectionDim > 0 && model.EmbeddingLength != projector.ProjectionDim {
		return FitNo, fmt.Sprintf("made for a model %d wide, this one is %d", projector.ProjectionDim, model.EmbeddingLength)
	}
	for _, name := range projector.names {
		if slices.Contains(model.names, name) {
			return FitYes, ""
		}
	}
	if projector.Name != "" {
		return FitMaybe, "made for " + projector.Name
	}
	return FitMaybe, ""
}

func plainName(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			return r
		case r >= 'A' && r <= 'Z':
			return r + 'a' - 'A'
		}
		return -1
	}, s)
}

// fileTypes maps general.file_type to llama.cpp's name for it. It is the
// fallback for a file whose name carries no quantization label.
var fileTypes = map[uint64]string{
	0: "F32", 1: "F16", 2: "Q4_0", 3: "Q4_1", 7: "Q8_0", 8: "Q5_0", 9: "Q5_1",
	10: "Q2_K", 11: "Q3_K_S", 12: "Q3_K_M", 13: "Q3_K_L", 14: "Q4_K_S",
	15: "Q4_K_M", 16: "Q5_K_S", 17: "Q5_K_M", 18: "Q6_K", 19: "IQ2_XXS",
	20: "IQ2_XS", 21: "Q2_K_S", 22: "IQ3_XS", 23: "IQ3_XXS", 24: "IQ1_S",
	25: "IQ4_NL", 26: "IQ3_S", 27: "IQ3_M", 28: "IQ2_S", 29: "IQ2_M",
	30: "IQ4_XS", 31: "IQ1_M", 32: "BF16", 36: "TQ1_0", 37: "TQ2_0",
}

// FromMetadata describes a file from its GGUF metadata. names are the names
// the file goes by, the preferred one first: a name usually states the
// quantization more exactly than the metadata does.
func FromMetadata(md gguf.Metadata, names ...string) File {
	arch := md.String("general.architecture")
	f := File{
		Kind:         KindModel,
		Architecture: arch,
		Name:         md.String("general.name"),
		SizeLabel:    md.String("general.size_label"),
	}
	for _, name := range names {
		if f.Quant = strings.ToUpper(modeldl.Quant(name)); f.Quant != "" {
			break
		}
	}
	if f.Quant == "" {
		if ft, ok := md.Uint("general.file_type"); ok {
			f.Quant = fileTypes[ft]
		}
	}
	uintOf := func(suffix string) int {
		n, _ := md.Uint(arch + "." + suffix)
		if n > 1<<40 {
			return 0
		}
		return int(n)
	}
	f.TrainContext = uintOf("context_length")
	f.EmbeddingLength = uintOf("embedding_length")
	for _, key := range []string{"general.name", "general.basename", "general.base_model.0.name"} {
		// A name too short to be a model's is a placeholder, such as "Model".
		if name := plainName(md.String(key)); len(name) > 5 && !slices.Contains(f.names, name) {
			f.names = append(f.names, name)
		}
	}

	switch {
	case arch == audioArchitecture:
		f.Kind = KindAudio
		f.Family = md.String(audioFamilyKey)
		f.EmbeddingLength = 0
		return f
	case md.String("general.type") == "mmproj" || md.String("general.type") == "projector" || arch == "clip":
		f.Kind = KindProjector
		f.EmbeddingLength = 0
		f.Vision, f.Audio = md.Bool("clip.has_vision_encoder"), md.Bool("clip.has_audio_encoder")
		for _, key := range []string{"clip.vision.projection_dim", "clip.audio.projection_dim", "clip.projection_dim"} {
			if n, ok := md.Uint(key); ok && n > 0 && n < 1<<30 {
				f.ProjectionDim = int(n)
				break
			}
		}
		for _, key := range []string{"clip.projector_type", "clip.vision.projector_type", "clip.audio.projector_type"} {
			if f.ProjectorType = md.String(key); f.ProjectorType != "" {
				break
			}
		}
		return f
	case md.Has(arch + ".pooling_type"):
		f.Kind = KindEmbedding
	case f.TrainContext == 0 && slices.Contains(diffusionArchitectures, arch):
		f.Kind = KindDiffusion
		return f
	}

	if n := uintOf("expert_count"); n > 1 {
		f.Experts, f.ExpertsUsed = n, uintOf("expert_used_count")
		detail := fmt.Sprintf("Mixture of experts: %d experts", f.Experts)
		if f.ExpertsUsed > 0 {
			detail += fmt.Sprintf(", %d used per token", f.ExpertsUsed)
		}
		f.Features = append(f.Features, Feature{Key: FeatureMoE, Label: "MoE", Detail: detail})
	}
	if uintOf("nextn_predict_layers") > 0 {
		f.MTPHead = true
		f.Features = append(f.Features, Feature{
			Key: FeatureMTP, Label: "MTP head",
			Detail: "Has a multi-token prediction head: the model can draft its own next tokens, with no second model",
		})
	}
	if n := uintOf("ple.ngram_size"); n > 0 {
		f.NgramSize = n
		f.Features = append(f.Features, Feature{
			Key: FeatureNgram, Label: "N-gram table",
			Detail: fmt.Sprintf("Has a per-layer %d-gram embedding table, which can stay in RAM or be read from disk on demand", n),
		})
	}
	return f
}

// Files reads and remembers file metadata. A file is read again only when
// its size or modification time changes.
type Files struct {
	mu      sync.Mutex
	entries map[string]fileEntry
}

type fileEntry struct {
	size    int64
	modTime time.Time
	file    File
	ok      bool
}

// NewFiles returns an empty cache.
func NewFiles() *Files {
	return &Files{entries: make(map[string]fileEntry)}
}

// Read describes the GGUF file at path. It reports false for a file that is
// missing, is not a GGUF, or cannot be read; that answer is remembered too.
// A nil cache reads the file every time.
func (c *Files) Read(path string) (File, bool) {
	if !strings.HasSuffix(strings.ToLower(path), ".gguf") {
		return File{}, false
	}
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return File{}, false
	}
	if c == nil {
		return readFile(path)
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if e, found := c.entries[path]; found && e.size == st.Size() && e.modTime.Equal(st.ModTime()) {
		return e.file, e.ok
	}
	e := fileEntry{size: st.Size(), modTime: st.ModTime()}
	e.file, e.ok = readFile(path)
	c.entries[path] = e
	return e.file, e.ok
}

func readFile(path string) (File, bool) {
	md, err := gguf.ReadFile(path)
	if err != nil {
		return File{}, false
	}
	// A link named after the model's ID points at the file's own name, and
	// in a Hugging Face cache that is a link again, to a blob named by its
	// hash. Each name on the way is a candidate.
	names := []string{path}
	for at := path; len(names) < 8; {
		target, err := os.Readlink(at)
		if err != nil {
			break
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(at), target)
		}
		names = append(names, target)
		at = target
	}
	return FromMetadata(md, names...), true
}
