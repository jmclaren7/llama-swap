// Package gguftest builds small GGUF files for tests.
package gguftest

import (
	"bytes"
	"encoding/binary"
	"os"
	"testing"
)

// Pair is one metadata entry. Value is a string, uint32, uint64, int32,
// bool, float32, []string or []uint32.
type Pair struct {
	Key   string
	Value any
}

// Bytes returns a version 3 GGUF header holding the pairs and no tensors.
func Bytes(pairs ...Pair) []byte {
	var b bytes.Buffer
	le := func(v any) { binary.Write(&b, binary.LittleEndian, v) }
	str := func(s string) { le(uint64(len(s))); b.WriteString(s) }

	b.WriteString("GGUF")
	le(uint32(3))
	le(uint64(0))
	le(uint64(len(pairs)))
	for _, p := range pairs {
		str(p.Key)
		switch v := p.Value.(type) {
		case uint32:
			le(uint32(4))
			le(v)
		case int32:
			le(uint32(5))
			le(v)
		case float32:
			le(uint32(6))
			le(v)
		case bool:
			le(uint32(7))
			le(v)
		case string:
			le(uint32(8))
			str(v)
		case uint64:
			le(uint32(10))
			le(v)
		case []string:
			le(uint32(9))
			le(uint32(8))
			le(uint64(len(v)))
			for _, s := range v {
				str(s)
			}
		case []uint32:
			le(uint32(9))
			le(uint32(4))
			le(uint64(len(v)))
			le(v)
		default:
			panic("gguftest: unsupported value type")
		}
	}
	return b.Bytes()
}

// Write puts a GGUF file holding the pairs at path.
func Write(t testing.TB, path string, pairs ...Pair) {
	t.Helper()
	if err := os.WriteFile(path, Bytes(pairs...), 0o644); err != nil {
		t.Fatal(err)
	}
}
