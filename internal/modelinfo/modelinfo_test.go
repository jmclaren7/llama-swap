package modelinfo_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mostlygeek/llama-swap/internal/gguf/gguftest"
	"github.com/mostlygeek/llama-swap/internal/modelinfo"
)

type pair = gguftest.Pair

func qwen4(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	gguftest.Write(t, path,
		pair{Key: "general.architecture", Value: "qwen4exp"},
		pair{Key: "general.name", Value: "Qwen4-35B-A3B"},
		pair{Key: "general.size_label", Value: "35B-A3B"},
		pair{Key: "general.file_type", Value: uint32(18)},
		pair{Key: "qwen4exp.context_length", Value: uint32(1048576)},
		pair{Key: "qwen4exp.expert_count", Value: uint32(256)},
		pair{Key: "qwen4exp.expert_used_count", Value: uint32(8)},
		pair{Key: "qwen4exp.nextn_predict_layers", Value: uint32(1)},
		pair{Key: "qwen4exp.ple.ngram_size", Value: uint32(3)},
	)
	return path
}

func featureKeys(features []modelinfo.Feature) map[string]modelinfo.Feature {
	byKey := make(map[string]modelinfo.Feature)
	for _, f := range features {
		byKey[f.Key] = f
	}
	return byKey
}

func TestModelInfo_File(t *testing.T) {
	dir := t.TempDir()
	files := modelinfo.NewFiles()

	f, ok := files.Read(qwen4(t, dir, "Qwen4-35B-A3B-UD-Q6_K_XL-00001-of-00002.gguf"))
	require.True(t, ok)
	assert.Equal(t, modelinfo.KindModel, f.Kind)
	assert.Equal(t, "qwen4exp", f.Architecture)
	assert.Equal(t, "35B-A3B", f.SizeLabel)
	assert.Equal(t, "UD-Q6_K_XL", f.Quant, "the name is more exact than file_type")
	assert.Equal(t, 1048576, f.TrainContext)
	assert.Equal(t, 256, f.Experts)
	assert.Equal(t, 8, f.ExpertsUsed)
	assert.True(t, f.MTPHead)
	assert.Equal(t, 3, f.NgramSize)
	keys := featureKeys(f.Features)
	assert.Contains(t, keys, modelinfo.FeatureMoE)
	assert.Contains(t, keys, modelinfo.FeatureMTP)
	assert.Contains(t, keys, modelinfo.FeatureNgram)
	assert.Contains(t, keys[modelinfo.FeatureMoE].Detail, "256 experts, 8 used per token")

	plain := filepath.Join(dir, "plain.gguf")
	gguftest.Write(t, plain,
		pair{Key: "general.architecture", Value: "llama"},
		pair{Key: "general.file_type", Value: uint32(15)},
		pair{Key: "llama.context_length", Value: uint32(8192)},
	)
	f, ok = files.Read(plain)
	require.True(t, ok)
	assert.Equal(t, "Q4_K_M", f.Quant, "file_type is the fallback")
	assert.Empty(t, f.Features)

	embed := filepath.Join(dir, "embed.gguf")
	gguftest.Write(t, embed,
		pair{Key: "general.architecture", Value: "bert"},
		pair{Key: "bert.pooling_type", Value: uint32(2)},
	)
	f, _ = files.Read(embed)
	assert.Equal(t, modelinfo.KindEmbedding, f.Kind)

	proj := filepath.Join(dir, "mmproj-F16.gguf")
	gguftest.Write(t, proj,
		pair{Key: "general.architecture", Value: "clip"},
		pair{Key: "general.type", Value: "mmproj"},
	)
	f, _ = files.Read(proj)
	assert.Equal(t, modelinfo.KindProjector, f.Kind)
}

func TestModelInfo_QuantThroughLinks(t *testing.T) {
	dir := t.TempDir()
	blob := filepath.Join(dir, "blobs", "0f3a")
	named := filepath.Join(dir, "snapshots", "Model-UD-Q6_K-00001-of-00002.gguf")
	byID := filepath.Join(dir, "model-ssd-00001-of-00002.gguf")
	require.NoError(t, os.MkdirAll(filepath.Dir(blob), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Dir(named), 0o755))
	gguftest.Write(t, blob,
		pair{Key: "general.architecture", Value: "llama"},
		pair{Key: "general.file_type", Value: uint32(18)},
	)
	require.NoError(t, os.Symlink("../blobs/0f3a", named))
	require.NoError(t, os.Symlink(named, byID))

	f, ok := modelinfo.NewFiles().Read(byID)
	require.True(t, ok)
	assert.Equal(t, "UD-Q6_K", f.Quant, "the name the link points at, not the metadata's Q6_K")
}

func TestModelInfo_FilesCache(t *testing.T) {
	dir := t.TempDir()
	files := modelinfo.NewFiles()

	_, ok := files.Read(filepath.Join(dir, "missing.gguf"))
	assert.False(t, ok)
	_, ok = files.Read(filepath.Join(dir, "notes.txt"))
	assert.False(t, ok)

	junk := filepath.Join(dir, "junk.gguf")
	require.NoError(t, os.WriteFile(junk, []byte("not a model"), 0o644))
	_, ok = files.Read(junk)
	assert.False(t, ok)

	// The same path with new content is read again.
	gguftest.Write(t, junk, pair{Key: "general.architecture", Value: "llama"})
	require.NoError(t, os.Chtimes(junk, time.Now(), time.Now().Add(time.Hour)))
	f, ok := files.Read(junk)
	assert.True(t, ok)
	assert.Equal(t, "llama", f.Architecture)

	var none *modelinfo.Files
	f, ok = none.Read(junk)
	assert.True(t, ok, "a nil cache still reads")
	assert.Equal(t, "llama", f.Architecture)
}

func TestModelInfo_Describe(t *testing.T) {
	dir := t.TempDir()
	files := modelinfo.NewFiles()
	path := qwen4(t, dir, "Qwen4-35B-A3B-UD-Q6_K.gguf")
	base := "/opt/ai/bin/llama-server-rocm --host 127.0.0.1 --port 9100 --jinja -m " + path

	t.Run("mtp and table on disk", func(t *testing.T) {
		m := modelinfo.Describe(base+"\n--spec-type draft-mtp --spec-draft-n-max 3\n--lazy-mode on\n--ctx-size 65536", files)
		require.NotNil(t, m)
		assert.Equal(t, path, m.Path)
		assert.Equal(t, 65536, m.Context)
		require.NotNil(t, m.File)
		assert.Equal(t, "UD-Q6_K", m.File.Quant)
		keys := featureKeys(m.Features)
		assert.Equal(t, "ROCm", keys[modelinfo.FeatureBackend].Label)
		assert.Equal(t, "MoE", keys[modelinfo.FeatureMoE].Label)
		assert.Equal(t, "MTP", keys[modelinfo.FeatureMTP].Label)
		assert.False(t, keys[modelinfo.FeatureMTP].Off)
		assert.Contains(t, keys[modelinfo.FeatureMTP].Detail, "up to 3 per step")
		assert.Equal(t, "N-gram on SSD", keys[modelinfo.FeatureNgram].Label)
		assert.Equal(t, map[string]string{
			"spec-type": "draft-mtp", "spec-draft-n-max": "3", "lazy-mode": "on",
			"ctx-size": "65536", "jinja": "on",
		}, m.Options)
	})

	t.Run("defaults", func(t *testing.T) {
		m := modelinfo.Describe(base, files)
		keys := featureKeys(m.Features)
		assert.True(t, keys[modelinfo.FeatureMTP].Off, "the head is there but unused")
		assert.Equal(t, "N-gram auto", keys[modelinfo.FeatureNgram].Label)
		assert.Zero(t, m.Context)
		assert.Empty(t, m.Capabilities)
	})

	t.Run("later arguments win", func(t *testing.T) {
		m := modelinfo.Describe(base+" --lazy-mode on --lazy-mode=off --spec-type draft-mtp --spec-type none --no-jinja", files)
		keys := featureKeys(m.Features)
		assert.Equal(t, "N-gram in RAM", keys[modelinfo.FeatureNgram].Label)
		assert.True(t, keys[modelinfo.FeatureMTP].Off)
		assert.Equal(t, "off", m.Options["jinja"])
	})

	t.Run("other features", func(t *testing.T) {
		m := modelinfo.Describe(base+" --spec-type ngram-mod -np 4 -ctk q8_0 -ctv q8_0 --n-cpu-moe 10 --lora a.gguf --mmproj p.gguf --device Vulkan0", files)
		keys := featureKeys(m.Features)
		assert.Equal(t, "Spec ngram-mod", keys[modelinfo.FeatureSpec].Label)
		assert.Equal(t, "4 slots", keys[modelinfo.FeatureSlots].Label)
		assert.Equal(t, "KV q8_0", keys[modelinfo.FeatureKV].Label)
		assert.Equal(t, "MoE on CPU", keys[modelinfo.FeatureCPUMoE].Label)
		assert.Contains(t, keys, modelinfo.FeatureLoRA)
		assert.Contains(t, keys[modelinfo.FeatureBackend].Detail, "device Vulkan0")
		assert.Equal(t, []string{"vision"}, m.Capabilities)
	})

	t.Run("embedding and reranking", func(t *testing.T) {
		m := modelinfo.Describe("llama-server-cuda --embedding --rerank -m "+path, files)
		assert.Equal(t, []string{"embeddings", "reranker"}, m.Capabilities)
		assert.Equal(t, "CUDA", featureKeys(m.Features)[modelinfo.FeatureBackend].Label)
	})

	t.Run("file missing", func(t *testing.T) {
		m := modelinfo.Describe("llama-server -m /nowhere/model.gguf --lazy-mode on -c 4096", files)
		require.NotNil(t, m)
		assert.Nil(t, m.File)
		assert.Equal(t, 4096, m.Context)
		assert.NotContains(t, featureKeys(m.Features), modelinfo.FeatureNgram, "without the file there is no table to speak of")
	})

	t.Run("other servers", func(t *testing.T) {
		assert.Nil(t, modelinfo.Describe("docker run vllm/vllm-openai --model org/name --lora x", files))
		assert.Nil(t, modelinfo.Describe("", files))
	})
}

func TestModelInfo_Options(t *testing.T) {
	seen := make(map[string]bool)
	flags := make(map[string]string)
	for _, o := range modelinfo.Options() {
		assert.False(t, seen[o.Key], "duplicate key %s", o.Key)
		seen[o.Key] = true
		assert.NotEmpty(t, o.Label, o.Key)
		assert.NotEmpty(t, o.Group, o.Key)
		require.NotEmpty(t, o.Flags, o.Key)
		// A spelling belongs to one option of an engine. Two engines may
		// share one, such as --threads.
		assert.Equal(t, o.EngineName() == modelinfo.EngineSD, strings.HasPrefix(o.Key, "sd-"), o.Key)
		for _, f := range append(append([]string{}, o.Flags...), o.OffFlags...) {
			assert.Regexp(t, `^--?[A-Za-z][a-z0-9-]*$`, f)
			spelling := o.EngineName() + " " + f
			assert.Empty(t, flags[spelling], "%s is used by %s and %s", f, flags[spelling], o.Key)
			flags[spelling] = o.Key
		}
	}

	norm := func(key, value string) (string, error) {
		o, ok := modelinfo.FindOption(key)
		require.True(t, ok, key)
		return o.Normalize(value)
	}
	for _, ok := range [][2]string{
		{"lazy-mode", "on"}, {"spec-type", "draft-mtp,ngram-mod"}, {"ctx-size", "65536"},
		{"n-gpu-layers", "all"}, {"n-gpu-layers", "12"}, {"temp", "0.7"}, {"reasoning-budget", "-1"},
		{"jinja", "off"}, {"load-mode", "mmap+mlock"}, {"presence-penalty", "-0.5"},
	} {
		v, err := norm(ok[0], " "+ok[1]+" ")
		assert.NoError(t, err, ok)
		assert.Equal(t, ok[1], v)
	}
	for _, bad := range [][2]string{
		{"lazy-mode", "maybe"}, {"lazy-mode", "on,off"}, {"spec-type", "draft-mtp,evil"},
		{"ctx-size", "64k"}, {"ctx-size", "-5"}, {"ctx-size", "1.5"}, {"ctx-size", "99999999"},
		{"temp", "9"}, {"temp", "0.7 --log-file /etc/passwd"}, {"jinja", "yes"},
		{"n-gpu-layers", "most"}, {"ctx-size", ""}, {"temp", "1e3"},
	} {
		_, err := norm(bad[0], bad[1])
		assert.Error(t, err, bad)
	}
	_, ok := modelinfo.FindOption("log-file")
	assert.False(t, ok)
}

func TestModelInfo_Projector(t *testing.T) {
	dir := t.TempDir()
	files := modelinfo.NewFiles()
	write := func(name string, pairs ...pair) modelinfo.File {
		t.Helper()
		path := filepath.Join(dir, name)
		gguftest.Write(t, path, pairs...)
		f, ok := files.Read(path)
		require.True(t, ok)
		return f
	}

	model := write("Qwen4-35B-A3B-UD-Q6_K.gguf",
		pair{Key: "general.architecture", Value: "qwen4exp"},
		pair{Key: "general.name", Value: "Qwen4-35B-A3B"},
		pair{Key: "qwen4exp.embedding_length", Value: uint32(2048)},
	)
	renamed := write("abliterated.gguf",
		pair{Key: "general.architecture", Value: "qwen4exp"},
		pair{Key: "general.name", Value: "Model"},
		pair{Key: "qwen4exp.embedding_length", Value: uint32(2048)},
	)
	wide := write("gemma-4-31B-it-Q4_K.gguf",
		pair{Key: "general.architecture", Value: "gemma4"},
		pair{Key: "general.name", Value: "Gemma-4 31B IT (QAT)"},
		pair{Key: "general.basename", Value: "gemma-4-31B-it"},
		pair{Key: "gemma4.embedding_length", Value: uint32(5376)},
	)
	projector := write("mmproj-F16.gguf",
		pair{Key: "general.architecture", Value: "clip"},
		pair{Key: "general.type", Value: "mmproj"},
		pair{Key: "general.name", Value: "Qwen4-35B-A3B"},
		pair{Key: "clip.projector_type", Value: "qwen3vl_merger"},
		pair{Key: "clip.vision.projection_dim", Value: uint32(2048)},
	)
	gemmaProjector := write("gemma-mmproj-F16.gguf",
		pair{Key: "general.architecture", Value: "clip"},
		pair{Key: "general.name", Value: "Gemma-4-31B-It"},
		pair{Key: "clip.vision.projector_type", Value: "gemma4v"},
		pair{Key: "clip.vision.projection_dim", Value: uint32(5376)},
	)

	assert.Equal(t, 2048, model.EmbeddingLength)
	assert.Equal(t, modelinfo.KindProjector, projector.Kind)
	assert.Equal(t, 2048, projector.ProjectionDim)
	assert.Equal(t, "qwen3vl_merger", projector.ProjectorType)
	assert.Zero(t, projector.EmbeddingLength)
	assert.Equal(t, modelinfo.KindProjector, gemmaProjector.Kind, "the clip architecture alone marks a projector")
	assert.Equal(t, "gemma4v", gemmaProjector.ProjectorType)

	for name, tc := range map[string]struct {
		model, projector modelinfo.File
		fit, reason      string
	}{
		"made for the model":              {model, projector, modelinfo.FitYes, ""},
		"matched by the base name":        {wide, gemmaProjector, modelinfo.FitYes, ""},
		"same width under another name":   {renamed, projector, modelinfo.FitMaybe, "made for Qwen4-35B-A3B"},
		"another width cannot be loaded":  {wide, projector, modelinfo.FitNo, "made for a model 2048 wide, this one is 5376"},
		"a model is not a projector file": {model, renamed, modelinfo.FitNo, "not a projector file"},
	} {
		t.Run(name, func(t *testing.T) {
			fit, reason := modelinfo.ProjectorFit(tc.model, tc.projector)
			assert.Equal(t, tc.fit, fit)
			assert.Equal(t, tc.reason, reason)
		})
	}

	t.Run("the cmd's projector", func(t *testing.T) {
		m := modelinfo.Describe("/bin/llama-server -m "+filepath.Join(dir, "abliterated.gguf")+" -mm /x/a.gguf --mmproj /x/b.gguf", files)
		require.NotNil(t, m)
		assert.Equal(t, "/x/b.gguf", m.Projector)
		assert.Equal(t, []string{"vision"}, m.Capabilities)

		m = modelinfo.Describe("/bin/llama-server -m "+filepath.Join(dir, "abliterated.gguf"), files)
		assert.Empty(t, m.Projector)
		assert.Empty(t, m.Capabilities)
	})

	for _, ok := range [][2]string{{"mmproj-offload", "off"}, {"image-max-tokens", "1024"}, {"image-min-tokens", "64"}} {
		o, found := modelinfo.FindOption(ok[0])
		require.True(t, found, ok[0])
		_, err := o.Normalize(ok[1])
		assert.NoError(t, err, ok)
	}
}

func TestModelInfo_ImageModel(t *testing.T) {
	dir := t.TempDir()
	files := modelinfo.NewFiles()
	dit := filepath.Join(dir, "minimax_h3_image_pruned-UD-Q4_K_XL.gguf")
	gguftest.Write(t, dit, pair{Key: "general.architecture", Value: "hyvid"}, pair{Key: "general.file_type", Value: uint32(15)})
	encoder := filepath.Join(dir, "qwen3vl_32b-Q4_K_M.gguf")
	gguftest.Write(t, encoder)

	f, ok := files.Read(dit)
	require.True(t, ok)
	assert.Equal(t, modelinfo.KindDiffusion, f.Kind)
	assert.Equal(t, "UD-Q4_K_XL", f.Quant)
	f, ok = files.Read(encoder)
	require.True(t, ok)
	assert.Equal(t, modelinfo.KindModel, f.Kind, "a file that says nothing about itself is not called a diffusion model")

	cmd := "/opt/ai/bin/sd-server-vulkan --listen-ip 127.0.0.1 --listen-port 9100\n" +
		"--diffusion-model " + dit + "\n--vae /m/vae.safetensors\n--llm " + encoder + "\n" +
		"--cfg-scale 1.0 --steps 6 --sampling-method euler --sigmas minimax-h3-image --rng cpu -t 8"
	m := modelinfo.Describe(cmd, files)
	require.NotNil(t, m)
	assert.Equal(t, modelinfo.EngineSD, m.Engine)
	assert.Equal(t, dit, m.Path)
	require.NotNil(t, m.File)
	assert.Equal(t, modelinfo.KindDiffusion, m.File.Kind)
	assert.Equal(t, []modelinfo.Component{
		{Role: "vae", Label: "VAE", Path: "/m/vae.safetensors"},
		{Role: "llm", Label: "Text encoder", Path: encoder},
	}, m.Components)
	assert.Equal(t, []string{"image_generation"}, m.Capabilities)
	assert.Equal(t, map[string]string{
		"sd-cfg-scale": "1.0", "sd-steps": "6", "sd-sampling-method": "euler", "sd-sigmas": "minimax-h3-image",
		"sd-rng": "cpu", "sd-threads": "8",
	}, m.Options, "only sd-server's options are read, though -t is llama-server's too")
	keys := featureKeys(m.Features)
	assert.Equal(t, "Vulkan", keys[modelinfo.FeatureBackend].Label)
	assert.Contains(t, keys[modelinfo.FeatureBackend].Detail, "sd-server")
	assert.Equal(t, "6 steps", keys[modelinfo.FeatureSteps].Label)
	assert.NotContains(t, keys, modelinfo.FeatureResidency)

	m = modelinfo.Describe(cmd+" --weight-residency-ttl 0 --offload-to-cpu", files)
	keys = featureKeys(m.Features)
	assert.Equal(t, "Frees memory when idle", keys[modelinfo.FeatureResidency].Label)
	assert.Equal(t, "Weights in RAM", keys[modelinfo.FeatureOffload].Label)
	assert.Equal(t, "Frees memory after 300 s", featureKeys(modelinfo.Describe(cmd+" --weight-residency-ttl 300", files).Features)[modelinfo.FeatureResidency].Label)

	t.Run("a diffusion model given with -m, and a file that is missing", func(t *testing.T) {
		m := modelinfo.Describe("sd-server -m /m/sd15.safetensors --steps 20", files)
		require.NotNil(t, m)
		assert.Equal(t, modelinfo.EngineSD, m.Engine)
		assert.Equal(t, "/m/sd15.safetensors", m.Path)
		assert.Nil(t, m.File)
	})

	t.Run("a llama-server model reads none of sd-server's options", func(t *testing.T) {
		m := modelinfo.Describe("/bin/llama-server -m "+encoder+" --threads 4 --flash-attn on", files)
		require.NotNil(t, m)
		assert.Equal(t, modelinfo.EngineLlama, m.Engine)
		assert.Equal(t, map[string]string{"threads": "4", "flash-attn": "on"}, m.Options)
		assert.Empty(t, m.Components)
	})

	for _, ok := range [][2]string{
		{"sd-steps", "6"}, {"sd-cfg-scale", "1.0"}, {"sd-width", "1024"}, {"sd-sampling-method", "dpm++2m"},
		{"sd-sigmas", "minimax-h3-image"}, {"sd-weight-residency-ttl", "-1"}, {"sd-offload-to-cpu", "on"}, {"sd-max-vram", "24.5"},
	} {
		o, found := modelinfo.FindOption(ok[0])
		require.True(t, found, ok[0])
		assert.Equal(t, modelinfo.EngineSD, o.EngineName())
		_, err := o.Normalize(ok[1])
		assert.NoError(t, err, ok)
	}
	for _, bad := range [][2]string{{"sd-steps", "0"}, {"sd-sampling-method", "fast"}, {"sd-sigmas", "1.0,0.5 --rpc x"}, {"sd-width", "1024x1024"}} {
		o, _ := modelinfo.FindOption(bad[0])
		_, err := o.Normalize(bad[1])
		assert.Error(t, err, bad)
	}
	assert.Len(t, modelinfo.OptionsFor(modelinfo.EngineSD), 20)
	assert.Equal(t, len(modelinfo.Options()), len(modelinfo.OptionsFor(modelinfo.EngineLlama))+len(modelinfo.OptionsFor(modelinfo.EngineSD)))
}
