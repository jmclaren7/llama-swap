// Package gguf reads the metadata header of a GGUF model file.
//
// Only the key/value section is read. Tensor descriptions and tensor data
// are never touched, so a 60 GB file costs the few megabytes its tokenizer
// tables take to skip.
package gguf

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
)

// ErrNotGGUF is returned for a file that does not start with the GGUF magic.
var ErrNotGGUF = errors.New("not a GGUF file")

const (
	magic = "GGUF"

	// Limits that keep a damaged or hostile header from being read forever.
	maxPairs     = 1 << 16
	maxKeyLen    = 1 << 10
	maxStringLen = 1 << 12
	maxArrayKeep = 64
	maxHeader    = 256 << 20
)

const (
	typeUint8 uint32 = iota
	typeInt8
	typeUint16
	typeInt16
	typeUint32
	typeInt32
	typeFloat32
	typeBool
	typeString
	typeArray
	typeUint64
	typeInt64
	typeFloat64
)

// Metadata is the key/value section of a GGUF file.
//
// Values are uint64, int64, float64, bool or string. A string longer than
// 4 KiB (a chat template) is left out. An array is kept as a []any of those
// when it has at most 64 elements, and as an ArrayLen otherwise.
type Metadata struct {
	Version     uint32
	TensorCount uint64
	Values      map[string]any
}

// ArrayLen stands in for an array that was too long to keep.
type ArrayLen uint64

// ReadFile reads the metadata of the GGUF file at path.
func ReadFile(path string) (Metadata, error) {
	f, err := os.Open(path)
	if err != nil {
		return Metadata{}, err
	}
	defer f.Close()
	return Read(f)
}

// Read reads GGUF metadata from r, which must be positioned at the start of
// the file.
func Read(r io.Reader) (Metadata, error) {
	d := decoder{r: bufio.NewReaderSize(io.LimitReader(r, maxHeader), 1<<20)}

	head := make([]byte, 4)
	if _, err := io.ReadFull(d.r, head); err != nil || string(head) != magic {
		return Metadata{}, ErrNotGGUF
	}
	md := Metadata{Version: d.u32()}
	if md.Version < 2 || md.Version > 3 {
		// Version 1 used 32-bit lengths and is long gone; a big-endian file
		// shows up here as a huge version number.
		return Metadata{}, fmt.Errorf("gguf: unsupported version %d", md.Version)
	}
	md.TensorCount = d.u64()
	pairs := d.u64()
	if d.err != nil {
		return Metadata{}, fmt.Errorf("gguf: reading header: %w", d.err)
	}
	if pairs > maxPairs {
		return Metadata{}, fmt.Errorf("gguf: %d metadata pairs is more than a model file has", pairs)
	}

	md.Values = make(map[string]any, pairs)
	for i := uint64(0); i < pairs; i++ {
		key, ok := d.str(maxKeyLen)
		if d.err == nil && !ok {
			d.err = errors.New("key is too long")
		}
		value, keep := d.value(d.u32())
		if d.err != nil {
			return Metadata{}, fmt.Errorf("gguf: reading pair %d (%s): %w", i, key, d.err)
		}
		if keep {
			md.Values[key] = value
		}
	}
	return md, nil
}

// String returns the string stored under key.
func (m Metadata) String(key string) string {
	s, _ := m.Values[key].(string)
	return s
}

// Uint returns the non-negative integer stored under key. It reports false
// for a missing key and for a value of another kind.
func (m Metadata) Uint(key string) (uint64, bool) {
	switch v := m.Values[key].(type) {
	case uint64:
		return v, true
	case int64:
		if v >= 0 {
			return uint64(v), true
		}
	}
	return 0, false
}

// Bool returns the boolean stored under key, false when there is none.
func (m Metadata) Bool(key string) bool {
	b, _ := m.Values[key].(bool)
	return b
}

// Has reports whether key is present, whatever its value.
func (m Metadata) Has(key string) bool {
	_, ok := m.Values[key]
	return ok
}

type decoder struct {
	r   *bufio.Reader
	err error
	buf [8]byte
}

func (d *decoder) read(n int) []byte {
	if d.err != nil {
		return d.buf[:n]
	}
	if _, err := io.ReadFull(d.r, d.buf[:n]); err != nil {
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		d.err = err
		clear(d.buf[:])
	}
	return d.buf[:n]
}

func (d *decoder) u32() uint32 { return binary.LittleEndian.Uint32(d.read(4)) }
func (d *decoder) u64() uint64 { return binary.LittleEndian.Uint64(d.read(8)) }

func (d *decoder) skip(n uint64) {
	if d.err != nil {
		return
	}
	if n > maxHeader {
		d.err = errors.New("length runs past the header")
		return
	}
	if _, err := d.r.Discard(int(n)); err != nil {
		d.err = io.ErrUnexpectedEOF
	}
}

// str reads a length-prefixed string. One longer than limit is skipped and
// reported as not kept.
func (d *decoder) str(limit uint64) (string, bool) {
	n := d.u64()
	if d.err != nil {
		return "", false
	}
	if n > limit {
		d.skip(n)
		return "", false
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(d.r, b); err != nil {
		d.err = io.ErrUnexpectedEOF
		return "", false
	}
	return string(b), true
}

// scalarSize is the encoded size of each fixed-width type.
var scalarSize = map[uint32]uint64{
	typeUint8: 1, typeInt8: 1, typeBool: 1,
	typeUint16: 2, typeInt16: 2,
	typeUint32: 4, typeInt32: 4, typeFloat32: 4,
	typeUint64: 8, typeInt64: 8, typeFloat64: 8,
}

func (d *decoder) value(kind uint32) (any, bool) {
	switch kind {
	case typeUint8:
		return uint64(d.read(1)[0]), true
	case typeInt8:
		return int64(int8(d.read(1)[0])), true
	case typeBool:
		return d.read(1)[0] != 0, true
	case typeUint16:
		return uint64(binary.LittleEndian.Uint16(d.read(2))), true
	case typeInt16:
		return int64(int16(binary.LittleEndian.Uint16(d.read(2)))), true
	case typeUint32:
		return uint64(d.u32()), true
	case typeInt32:
		return int64(int32(d.u32())), true
	case typeFloat32:
		return float64(math.Float32frombits(d.u32())), true
	case typeUint64:
		return d.u64(), true
	case typeInt64:
		return int64(d.u64()), true
	case typeFloat64:
		return math.Float64frombits(d.u64()), true
	case typeString:
		return d.str(maxStringLen)
	case typeArray:
		return d.array(), true
	}
	if d.err == nil {
		d.err = fmt.Errorf("unknown value type %d", kind)
	}
	return nil, false
}

func (d *decoder) array() any {
	kind := d.u32()
	n := d.u64()
	if d.err != nil {
		return nil
	}
	if kind == typeArray {
		d.err = errors.New("nested arrays are not supported")
		return nil
	}
	if n <= maxArrayKeep {
		items := make([]any, 0, n)
		for i := uint64(0); i < n && d.err == nil; i++ {
			item, _ := d.value(kind)
			items = append(items, item)
		}
		return items
	}
	if size, fixed := scalarSize[kind]; fixed {
		if n > maxHeader/size {
			d.err = errors.New("array runs past the header")
			return nil
		}
		d.skip(n * size)
		return ArrayLen(n)
	}
	if kind != typeString {
		d.err = fmt.Errorf("unknown array type %d", kind)
		return nil
	}
	// A tokenizer vocabulary: hundreds of thousands of short strings.
	for i := uint64(0); i < n && d.err == nil; i++ {
		d.skip(d.u64())
	}
	return ArrayLen(n)
}
