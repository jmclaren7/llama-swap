package engines

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEngines_Find(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses file modes and symlinks")
	}
	root := t.TempDir()
	dir := func(name string) string {
		d := filepath.Join(root, name)
		require.NoError(t, os.Mkdir(d, 0o755))
		return d
	}
	program := func(dir string, mode os.FileMode) string {
		p := filepath.Join(dir, "llama-server")
		require.NoError(t, os.WriteFile(p, []byte("#!/bin/sh\n"), mode))
		return p
	}
	first, second, linked, plain := dir("first"), dir("second"), dir("linked"), dir("plain")
	a, b := program(first, 0o755), program(second, 0o755)
	require.NoError(t, os.Symlink(a, filepath.Join(linked, "llama-server")))
	program(plain, 0o644)
	require.NoError(t, os.Mkdir(filepath.Join(dir("isdir"), "llama-server"), 0o755))

	assert.Equal(t, []string{a, b}, find("llama-server", []string{
		filepath.Join(root, "missing"), "relative", "", first, linked, plain, filepath.Join(root, "isdir"), second, first,
	}), "each program once, only ones that can be run")
	assert.Equal(t, []string{}, find("llama-server", nil))
}
