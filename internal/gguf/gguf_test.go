package gguf_test

import (
	"bytes"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mostlygeek/llama-swap/internal/gguf"
	"github.com/mostlygeek/llama-swap/internal/gguf/gguftest"
)

func TestGGUF_ReadsMetadata(t *testing.T) {
	vocab := make([]string, 5000)
	for i := range vocab {
		vocab[i] = fmt.Sprintf("token-%d", i)
	}
	template := string(bytes.Repeat([]byte("x"), 9000))

	md, err := gguf.Read(bytes.NewReader(gguftest.Bytes(
		gguftest.Pair{Key: "general.architecture", Value: "qwen4exp"},
		gguftest.Pair{Key: "tokenizer.ggml.tokens", Value: vocab},
		gguftest.Pair{Key: "tokenizer.ggml.token_type", Value: make([]uint32, 5000)},
		gguftest.Pair{Key: "tokenizer.chat_template", Value: template},
		gguftest.Pair{Key: "qwen4exp.context_length", Value: uint32(1048576)},
		gguftest.Pair{Key: "qwen4exp.big", Value: uint64(1) << 40},
		gguftest.Pair{Key: "qwen4exp.signed", Value: int32(-3)},
		gguftest.Pair{Key: "qwen4exp.flag", Value: true},
		gguftest.Pair{Key: "qwen4exp.rate", Value: float32(0.5)},
		gguftest.Pair{Key: "general.tags", Value: []string{"a", "b"}},
	)))
	require.NoError(t, err)

	assert.Equal(t, uint32(3), md.Version)
	assert.Equal(t, "qwen4exp", md.String("general.architecture"))
	n, ok := md.Uint("qwen4exp.context_length")
	assert.True(t, ok)
	assert.Equal(t, uint64(1048576), n)
	n, _ = md.Uint("qwen4exp.big")
	assert.Equal(t, uint64(1)<<40, n)
	_, ok = md.Uint("qwen4exp.signed")
	assert.False(t, ok, "a negative value is not a count")
	assert.Equal(t, int64(-3), md.Values["qwen4exp.signed"])
	assert.Equal(t, true, md.Values["qwen4exp.flag"])
	assert.Equal(t, 0.5, md.Values["qwen4exp.rate"])
	assert.Equal(t, []any{"a", "b"}, md.Values["general.tags"])

	assert.Equal(t, gguf.ArrayLen(5000), md.Values["tokenizer.ggml.tokens"], "a long array is skipped, not kept")
	assert.Equal(t, gguf.ArrayLen(5000), md.Values["tokenizer.ggml.token_type"])
	assert.False(t, md.Has("tokenizer.chat_template"), "a long string is skipped")
	assert.True(t, md.Has("qwen4exp.flag"))
}

func TestGGUF_RejectsOtherFiles(t *testing.T) {
	_, err := gguf.Read(bytes.NewReader([]byte("PK\x03\x04 not a model")))
	assert.ErrorIs(t, err, gguf.ErrNotGGUF)

	_, err = gguf.Read(bytes.NewReader(nil))
	assert.ErrorIs(t, err, gguf.ErrNotGGUF)

	_, err = gguf.ReadFile(t.TempDir() + "/missing.gguf")
	assert.Error(t, err)
	assert.False(t, errors.Is(err, gguf.ErrNotGGUF))
}

func TestGGUF_RejectsDamagedHeaders(t *testing.T) {
	whole := gguftest.Bytes(
		gguftest.Pair{Key: "general.architecture", Value: "llama"},
		gguftest.Pair{Key: "llama.context_length", Value: uint32(4096)},
	)
	for cut := 5; cut < len(whole); cut += 3 {
		_, err := gguf.Read(bytes.NewReader(whole[:cut]))
		assert.Error(t, err, "cut at %d", cut)
	}

	bigEndian := append([]byte("GGUF"), 0, 0, 0, 3)
	_, err := gguf.Read(bytes.NewReader(append(bigEndian, make([]byte, 16)...)))
	assert.ErrorContains(t, err, "unsupported version")

	// A string length far past the end of the file must not be allocated.
	huge := append([]byte("GGUF"), 3, 0, 0, 0)
	huge = append(huge, make([]byte, 8)...)                             // tensors
	huge = append(huge, 1, 0, 0, 0, 0, 0, 0, 0)                         // one pair
	huge = append(huge, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x7f) // key length
	_, err = gguf.Read(bytes.NewReader(huge))
	assert.Error(t, err)
}
