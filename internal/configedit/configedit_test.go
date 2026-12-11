package configedit

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeConfig(t *testing.T, text string) (*Editor, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(text), 0o640))
	return &Editor{ConfigPath: path, Watching: true}, path
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(data)
}

const twoModels = `# top comment
macros:
  bin: /bin/true

models:

  # the big one
  "big":
    name: "Big"   # trailing
    description: "A big model"
    # comment that belongs to cmd
    cmd: |
      ${bin} --port ${PORT}
    ttl: 60

  "small":
    cmd: ${bin} --port ${PORT}
    aliases:
      - "tiny"
      # why mini exists
      - mini
    ttl: 30
`

func TestConfigEdit_SetAliases(t *testing.T) {
	tests := []struct {
		name  string
		in    string
		model string
		want  []string
		move  bool
		out   string
	}{
		{
			name:  "new key goes after name and description, above the next key's comment",
			in:    twoModels,
			model: "big",
			want:  []string{"large", "org/Big-GGUF"},
			out: strings.Replace(twoModels, `    # comment that belongs to cmd
`, `    aliases:
      - "large"
      - "org/Big-GGUF"
    # comment that belongs to cmd
`, 1),
		},
		{
			name:  "append keeps the list's own indentation and its comments",
			in:    twoModels,
			model: "small",
			want:  []string{"tiny", "mini", "wee"},
			out: strings.Replace(twoModels, `      - mini
`, `      - mini
      - "wee"
`, 1),
		},
		{
			name:  "remove one",
			in:    twoModels,
			model: "small",
			want:  []string{"mini"},
			out:   strings.Replace(twoModels, "      - \"tiny\"\n", "", 1),
		},
		{
			name:  "replace the last item",
			in:    twoModels,
			model: "small",
			want:  []string{"tiny", "wee"},
			out: strings.Replace(twoModels, `      - mini
`, `      - "wee"
`, 1),
		},
		{
			name:  "remove all drops the key",
			in:    twoModels,
			model: "small",
			want:  nil,
			out: strings.Replace(twoModels, `    aliases:
      - "tiny"
      # why mini exists
      - mini
`, "", 1),
		},
		{
			name:  "no change leaves the file alone",
			in:    twoModels,
			model: "small",
			want:  []string{"mini", "tiny"},
			out:   twoModels,
		},
		{
			name:  "move takes the alias from its owner",
			in:    twoModels,
			model: "big",
			want:  []string{"tiny"},
			move:  true,
			out: strings.Replace(strings.Replace(twoModels, "      - \"tiny\"\n", "", 1), `    # comment that belongs to cmd
`, `    aliases:
      - "tiny"
    # comment that belongs to cmd
`, 1),
		},
		{
			name: "flow list on one line",
			in: `models:
  m:
    cmd: /bin/true --port ${PORT}
    aliases: [a, "b"]  # keep me
`,
			model: "m",
			want:  []string{"b", "c"},
			out: `models:
  m:
    cmd: /bin/true --port ${PORT}
    aliases: ["b", "c"]  # keep me
`,
		},
		{
			name: "empty flow list",
			in: `models:
  m:
    cmd: /bin/true --port ${PORT}
    aliases: []
`,
			model: "m",
			want:  []string{"a"},
			out: `models:
  m:
    cmd: /bin/true --port ${PORT}
    aliases: ["a"]
`,
		},
		{
			name: "flow list emptied drops the line",
			in: `models:
  m:
    aliases: [a]
    cmd: /bin/true --port ${PORT}
`,
			model: "m",
			want:  nil,
			out: `models:
  m:
    cmd: /bin/true --port ${PORT}
`,
		},
		{
			name: "key with no value",
			in: `models:
  m:
    aliases:
    cmd: /bin/true --port ${PORT}
`,
			model: "m",
			want:  []string{"a"},
			out: `models:
  m:
    aliases:
      - "a"
    cmd: /bin/true --port ${PORT}
`,
		},
		{
			name: "list items at the key's own indentation",
			in: `models:
  m:
    cmd: /bin/true --port ${PORT}
    aliases:
    - a
`,
			model: "m",
			want:  []string{"a", "b"},
			out: `models:
  m:
    cmd: /bin/true --port ${PORT}
    aliases:
    - a
    - "b"
`,
		},
		{
			name:  "CRLF line endings are kept",
			in:    "models:\r\n  m:\r\n    cmd: /bin/true --port ${PORT}\r\n",
			model: "m",
			want:  []string{"a"},
			out:   "models:\r\n  m:\r\n    aliases:\r\n      - \"a\"\r\n    cmd: /bin/true --port ${PORT}\r\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, path := writeConfig(t, tt.in)
			got, err := e.SetAliases(tt.model, tt.want, tt.move)
			require.NoError(t, err)
			assert.Equal(t, tt.out, readFile(t, path))
			assert.ElementsMatch(t, tt.want, got.Aliases)
			assert.Equal(t, path, got.Source)

			read, err := e.Aliases(tt.model)
			require.NoError(t, err)
			assert.ElementsMatch(t, tt.want, read.Aliases)
		})
	}
}

func TestConfigEdit_SetAliasesRejects(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		model   string
		want    []string
		wantErr error
	}{
		{"unknown model", twoModels, "missing", []string{"a"}, ErrModelNotFound},
		{"alias of another model", twoModels, "big", []string{"tiny"}, ErrConflict},
		{"alias equal to a model ID", twoModels, "big", []string{"small"}, ErrConflict},
		{"alias equal to its own model ID", twoModels, "big", []string{"big"}, ErrConflict},
		{"space in alias", twoModels, "big", []string{"two words"}, ErrInvalid},
		{"quote in alias", twoModels, "big", []string{`a"b`}, ErrInvalid},
		{"empty alias", twoModels, "big", []string{""}, ErrInvalid},
		{
			"flow list over several lines",
			"models:\n  m:\n    cmd: /bin/true --port ${PORT}\n    aliases: [a,\n      b]\n",
			"m", []string{"a"}, ErrUnsupported,
		},
		{
			"model written as a flow mapping",
			"models:\n  m: {cmd: \"/bin/true --port ${PORT}\"}\n",
			"m", []string{"a"}, ErrUnsupported,
		},
		{
			"config on disk already broken",
			"models:\n  m:\n    cmd: /bin/true --port ${PORT}\n    aliases: [x]\n  n:\n    cmd: /bin/true --port ${PORT}\n    aliases: [x]\n",
			"m", []string{"a"}, ErrUnsupported,
		},
		{
			"alias taken by a setParamsByID key",
			"models:\n  m:\n    cmd: /bin/true --port ${PORT}\n  n:\n    cmd: /bin/true --port ${PORT}\n" +
				"    filters:\n      setParamsByID:\n        \"n:fast\":\n          temperature: 0\n",
			"m", []string{"n:fast"}, ErrConflict,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, path := writeConfig(t, tt.in)
			_, err := e.SetAliases(tt.model, tt.want, false)
			require.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.in, readFile(t, path), "a rejected edit must not touch the file")
		})
	}
}

func TestConfigEdit_MoveAcrossConfigDir(t *testing.T) {
	dir := t.TempDir()
	main := filepath.Join(dir, "config.yaml")
	extra := filepath.Join(dir, "conf.d")
	require.NoError(t, os.Mkdir(extra, 0o755))
	other := filepath.Join(extra, "other.yaml")
	require.NoError(t, os.WriteFile(main, []byte("models:\n  a:\n    cmd: /bin/true --port ${PORT}\n"), 0o644))
	require.NoError(t, os.WriteFile(other, []byte("models:\n  b:\n    cmd: /bin/true --port ${PORT}\n    aliases:\n      - shared\n"), 0o644))

	e := &Editor{ConfigPath: main, ConfigDir: extra, Watching: true}
	got, err := e.SetAliases("a", []string{"shared"}, true)
	require.NoError(t, err)
	assert.Equal(t, main, got.Source)
	assert.Equal(t, "models:\n  a:\n    aliases:\n      - \"shared\"\n    cmd: /bin/true --port ${PORT}\n", readFile(t, main))
	assert.Equal(t, "models:\n  b:\n    cmd: /bin/true --port ${PORT}\n", readFile(t, other))

	fromDir, err := e.SetAliases("b", []string{"second"}, false)
	require.NoError(t, err)
	assert.Equal(t, other, fromDir.Source)
}

func TestConfigEdit_ReloadOnlyWhenNotWatching(t *testing.T) {
	for _, watching := range []bool{true, false} {
		e, _ := writeConfig(t, twoModels)
		e.Watching = watching
		called := make(chan struct{}, 1)
		e.Reload = func() { called <- struct{}{} }

		_, err := e.SetAliases("big", []string{"large"}, false)
		require.NoError(t, err)
		if watching {
			assert.Empty(t, called)
			continue
		}
		<-called

		// A write that changes nothing must not reload.
		_, err = e.SetAliases("big", []string{"large"}, false)
		require.NoError(t, err)
		assert.Empty(t, called)
	}
}

func TestConfigEdit_WriteKeepsModeAndFollowsSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file modes and symlinks differ on Windows")
	}
	e, path := writeConfig(t, twoModels)
	link := filepath.Join(filepath.Dir(path), "link.yaml")
	require.NoError(t, os.Symlink(path, link))
	e.ConfigPath = link

	_, err := e.SetAliases("big", []string{"large"}, false)
	require.NoError(t, err)

	info, err := os.Lstat(link)
	require.NoError(t, err)
	assert.NotZero(t, info.Mode()&os.ModeSymlink, "the symlink must survive the write")
	target, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o640), target.Mode().Perm())
	assert.Contains(t, readFile(t, path), `- "large"`)

	leftovers, err := filepath.Glob(filepath.Join(filepath.Dir(path), ".*.tmp"))
	require.NoError(t, err)
	assert.Empty(t, leftovers)
}
