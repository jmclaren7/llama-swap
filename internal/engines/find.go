// Package engines finds the inference servers installed on this machine.
package engines

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// usualDirs are where package managers and people put llama-server. A service
// often runs with a PATH that leaves some of them out.
func usualDirs() []string {
	dirs := []string{"/usr/local/bin", "/usr/bin", "/opt/homebrew/bin", "/home/linuxbrew/.linuxbrew/bin"}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".local", "bin"))
	}
	return dirs
}

// LlamaServers returns the full paths of the llama-server programs found:
// beside this program, on the PATH, then in the usual places. One that is
// reachable under several names is listed once, by the first.
func LlamaServers() []string {
	var beside []string
	if exe, err := os.Executable(); err == nil {
		beside = append(beside, filepath.Dir(exe))
	}
	dirs := append(beside, filepath.SplitList(os.Getenv("PATH"))...)
	return find("llama-server", append(dirs, usualDirs()...))
}

func find(name string, dirs []string) []string {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	found := []string{}
	seen := map[string]bool{}
	for _, dir := range dirs {
		// A relative entry would depend on where the server was started.
		if !filepath.IsAbs(dir) {
			continue
		}
		path, err := exec.LookPath(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		real, err := filepath.EvalSymlinks(path)
		if err != nil || seen[real] {
			continue
		}
		seen[real] = true
		found = append(found, path)
	}
	return found
}
