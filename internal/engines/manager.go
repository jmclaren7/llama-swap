package engines

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mostlygeek/llama-swap/internal/modeldl"
)

const (
	// currentName links to the build in use, so that a model's cmd names a
	// path that stays the same when the build changes.
	currentName = "current"
	infoName    = ".llama-swap.json"
	tempPrefix  = ".tmp-"
	// spaceReserve is left free on the disk on top of the build itself.
	spaceReserve = 1 << 30
)

// State is how far an install has come.
type State string

const (
	StateDownloading State = "downloading"
	StateUnpacking   State = "unpacking"
	StateTesting     State = "testing"
	StateDone        State = "done"
	StateFailed      State = "failed"
	StateCancelled   State = "cancelled"
)

// Active reports whether the install is still running.
func (s State) Active() bool {
	return s == StateDownloading || s == StateUnpacking || s == StateTesting
}

// Job is the install that runs now, or the last one.
type Job struct {
	Variant    string `json:"variant"`
	Label      string `json:"label"`
	Build      string `json:"build"`
	Version    string `json:"version,omitempty"`
	State      State  `json:"state"`
	Error      string `json:"error,omitempty"`
	BytesDone  int64  `json:"bytes_done"`
	BytesTotal int64  `json:"bytes_total"`
}

// Build is an installed build.
type Build struct {
	Build     string    `json:"build"`
	Version   string    `json:"version,omitempty"`
	Installed time.Time `json:"installed"`
	Current   bool      `json:"current"`
	// Devices are the GPUs the build found when it was tried out.
	Devices []string `json:"devices,omitempty"`
}

// Installed is a variant with the builds that are on disk.
type Installed struct {
	Variant string `json:"variant"`
	Label   string `json:"label"`
	// Server is the program a model's cmd names, such as llama-server. It
	// runs the current build.
	Server string  `json:"server"`
	Builds []Build `json:"builds"`
}

// Manager installs the builds of one project under one directory:
//
//	<dir>/llama.cpp/<variant>/<build>/llama-server
//	<dir>/llama.cpp/<variant>/current -> <build>
type Manager struct {
	Logf func(format string, args ...any)

	dir      string
	project  *Project
	releases *Releases
	goos     string
	goarch   string
	free     func(dir string) (uint64, bool)
	// try runs an unpacked server and returns the GPUs it can use.
	try func(ctx context.Context, server string, devices func(string) []string) ([]string, error)

	mu     sync.Mutex
	job    *Job
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

// New installs the project releases reads from under dir, which has to
// exist. What an install left behind when llama-swap was stopped is cleared
// away.
func New(dir string, releases *Releases) (*Manager, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("engines directory %s: %w", dir, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, fmt.Errorf("engines directory: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("engines directory %s is not a directory", abs)
	}
	project := LlamaCpp
	if releases != nil {
		project = releases.project()
	}
	leftovers, _ := filepath.Glob(filepath.Join(abs, project.Key, tempPrefix+"*"))
	for _, path := range leftovers {
		_ = os.RemoveAll(path)
	}
	return &Manager{
		dir: abs, project: project, releases: releases, goos: runtime.GOOS, goarch: runtime.GOARCH,
		free: modeldl.DiskFree, try: tryServer,
	}, nil
}

// Project is what the manager installs.
func (m *Manager) Project() *Project { return m.project }

// Dir is the directory builds are installed under.
func (m *Manager) Dir() string { return m.dir }

// FreeBytes is the space left on the directory's disk.
func (m *Manager) FreeBytes() (uint64, bool) { return m.free(m.dir) }

// Platform names the system builds are chosen for.
func (m *Manager) Platform() string { return m.goos + "/" + m.goarch }

// Supported says why nothing can be installed on this system, or "".
func (m *Manager) Supported() string {
	if m.project.Supports(m.goos, m.goarch) {
		return ""
	}
	return fmt.Sprintf("llama-swap cannot install %s on %s. Get it from https://github.com/%s/releases", m.project.Key, m.Platform(), m.project.Repo)
}

// Close stops a running install and waits for it to clean up.
func (m *Manager) Close() {
	m.Cancel()
	m.wg.Wait()
}

func (m *Manager) logf(format string, args ...any) {
	if m.Logf != nil {
		m.Logf(format, args...)
	}
}

// Offer is a release with the variants that can be installed here.
type Offer struct {
	Release
	Variants []Variant
}

func (m *Manager) offer(release Release, err error) (Offer, error) {
	if err != nil {
		return Offer{}, err
	}
	return Offer{Release: release, Variants: m.project.variants(release, m.goos, m.goarch)}, nil
}

// Stable is the build to take: for llama.cpp, that of its latest version
// release.
func (m *Manager) Stable(ctx context.Context) (Offer, error) { return m.offer(m.releases.Stable(ctx)) }

// Newest is the project's latest build.
func (m *Manager) Newest(ctx context.Context) (Offer, error) { return m.offer(m.releases.Newest(ctx)) }

// variantDir is safe to build a path from only after the key was found among
// a release's variants or the installed ones.
func (m *Manager) variantDir(key string) string { return filepath.Join(m.dir, m.project.Key, key) }

// List returns what is installed, the variant to prefer first and the
// newest build of each first.
func (m *Manager) List() []Installed {
	out := []Installed{}
	entries, _ := os.ReadDir(filepath.Join(m.dir, m.project.Key))
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		dir := m.variantDir(e.Name())
		v := Installed{Variant: e.Name(), Label: Label(e.Name()), Server: filepath.Join(dir, currentName, m.project.Server), Builds: []Build{}}
		current, _ := os.Readlink(filepath.Join(dir, currentName))
		builds, _ := os.ReadDir(dir)
		for _, b := range builds {
			if !b.IsDir() || !m.project.build.MatchString(b.Name()) {
				continue
			}
			build := Build{Build: b.Name(), Current: b.Name() == current}
			if data, err := os.ReadFile(filepath.Join(dir, b.Name(), infoName)); err == nil {
				var info Build
				if json.Unmarshal(data, &info) == nil {
					build.Version, build.Installed, build.Devices = info.Version, info.Installed, info.Devices
				}
			}
			v.Builds = append(v.Builds, build)
		}
		if len(v.Builds) == 0 {
			continue
		}
		slices.SortFunc(v.Builds, func(a, b Build) int { return compareBuilds(b.Build, a.Build) })
		out = append(out, v)
	}
	slices.SortStableFunc(out, func(a, b Installed) int { return rank(a.Variant) - rank(b.Variant) })
	return out
}

// Servers returns the server of each variant that has a current build.
func (m *Manager) Servers() []string {
	var out []string
	for _, v := range m.List() {
		if slices.ContainsFunc(v.Builds, func(b Build) bool { return b.Current }) {
			out = append(out, v.Server)
		}
	}
	return out
}

func (m *Manager) find(variant, build string) (Installed, Build, error) {
	for _, v := range m.List() {
		if v.Variant != variant {
			continue
		}
		for _, b := range v.Builds {
			if b.Build == build {
				return v, b, nil
			}
		}
	}
	return Installed{}, Build{}, fmt.Errorf("%w: %s of %s %s is not installed", ErrNotFound, variant, m.project.Key, build)
}

// busy is called with the lock held.
func (m *Manager) busy() bool { return m.job != nil && m.job.State.Active() }

// Job returns the install that runs now or the last one, or nil.
func (m *Manager) Job() *Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.job == nil {
		return nil
	}
	j := *m.job
	return &j
}

// Cancel stops a running install. One that is over is forgotten instead. It
// reports whether there was one.
func (m *Manager) Cancel() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.job == nil {
		return false
	}
	if m.busy() {
		m.cancel()
	} else {
		m.job = nil
	}
	return true
}

// Install starts installing a build and makes it the current one when it
// turns out to run. The build that was current stays on disk.
func (m *Manager) Install(ctx context.Context, variant, build string) (Job, error) {
	if reason := m.Supported(); reason != "" {
		return Job{}, fmt.Errorf("%w: %s", ErrConflict, reason)
	}
	release, err := m.releases.Build(ctx, build)
	if err != nil {
		return Job{}, err
	}
	variants := m.project.variants(release, m.goos, m.goarch)
	i := slices.IndexFunc(variants, func(v Variant) bool { return v.Key == variant })
	if i < 0 {
		return Job{}, fmt.Errorf("%w: %s %s has no %q build for %s", ErrNotFound, m.project.Key, build, variant, m.Platform())
	}
	v := variants[i]
	if _, _, err := m.find(v.Key, build); err == nil {
		return Job{}, fmt.Errorf("%w: %s of %s %s is already installed", ErrConflict, Label(v.Key), m.project.Key, build)
	}
	// Builds unpack to between two and four times the size of the archive.
	if free, ok := m.FreeBytes(); ok && free < uint64(5*v.Size()+spaceReserve) {
		return Job{}, fmt.Errorf("%w: not enough space on the disk: the build needs up to %d MiB while it is installed", ErrConflict, 5*v.Size()>>20)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy() {
		return Job{}, fmt.Errorf("%w: %s %s is being installed, wait for it or cancel it", ErrConflict, m.job.Label, m.job.Build)
	}
	m.job = &Job{Variant: v.Key, Label: Label(v.Key), Build: build, Version: release.Version, State: StateDownloading, BytesTotal: v.Size()}
	var run context.Context
	run, m.cancel = context.WithCancel(context.Background())
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		err := m.install(run, v, release)
		m.mu.Lock()
		defer m.mu.Unlock()
		m.cancel()
		switch {
		case err == nil:
			m.job.State = StateDone
			m.logf("engines: %s %s (%s) is installed and current", m.project.Key, build, v.Key)
		case errors.Is(err, context.Canceled):
			m.job.State = StateCancelled
		default:
			m.job.State, m.job.Error = StateFailed, err.Error()
			m.logf("engines: installing %s %s (%s) failed: %v", m.project.Key, build, v.Key, err)
		}
	}()
	return *m.job, nil
}

func (m *Manager) setState(s State) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.job.State = s
}

func (m *Manager) install(ctx context.Context, v Variant, release Release) error {
	base := filepath.Join(m.dir, m.project.Key)
	if err := os.MkdirAll(base, 0o755); err != nil {
		return err
	}
	temp, err := os.MkdirTemp(base, tempPrefix)
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	out := filepath.Join(temp, "out")
	if err := os.Mkdir(out, 0o755); err != nil {
		return err
	}

	var archives []string
	for i, a := range v.Assets {
		path := filepath.Join(temp, fmt.Sprintf("%d%s", i, archiveExt(a.Name)))
		progress := func(n int64) {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.job.BytesDone += n
		}
		if err := fetch(ctx, m.releases.HTTP, a, path, progress); err != nil {
			return fmt.Errorf("%s: %w", a.Name, err)
		}
		archives = append(archives, path)
	}

	m.setState(StateUnpacking)
	for i, path := range archives {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := unpackFile(path, out, m.project.strip); err != nil {
			return fmt.Errorf("%s: %w", v.Assets[i].Name, err)
		}
		_ = os.Remove(path)
	}

	m.setState(StateTesting)
	devices, err := m.try(ctx, filepath.Join(out, m.project.Server), m.project.devices)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("the build does not run on this machine, so it was not installed: %w", err)
	}
	if len(devices) == 0 && v.Key != "cpu" {
		// It would start all the same, and run models on the CPU.
		return fmt.Errorf("the build finds no GPU it can use, so it was not installed. %s", missingRuntime(v.Key))
	}

	info, err := json.Marshal(Build{Build: release.Build, Version: release.Version, Installed: time.Now().UTC().Truncate(time.Second), Devices: devices})
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, infoName), info, 0o644); err != nil {
		return err
	}
	if err := os.MkdirAll(m.variantDir(v.Key), 0o755); err != nil {
		return err
	}
	if err := os.Rename(out, filepath.Join(m.variantDir(v.Key), release.Build)); err != nil {
		return err
	}
	return m.link(v.Key, release.Build)
}

// link makes a build the current one. The link is replaced in one step, so a
// model that starts meanwhile finds either build.
func (m *Manager) link(variant, build string) error {
	dir := m.variantDir(variant)
	next := filepath.Join(dir, "."+currentName)
	_ = os.Remove(next)
	if err := os.Symlink(build, next); err != nil {
		return err
	}
	return os.Rename(next, filepath.Join(dir, currentName))
}

// Use makes an installed build the current one. Models that are loaded keep
// the build they started with.
func (m *Manager) Use(variant, build string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy() {
		return fmt.Errorf("%w: wait until the running install is over", ErrConflict)
	}
	if _, _, err := m.find(variant, build); err != nil {
		return err
	}
	if err := m.link(variant, build); err != nil {
		return err
	}
	m.logf("engines: %s %s (%s) is current", m.project.Key, build, variant)
	return nil
}

// Remove deletes an installed build. The current one can go only when it is
// the last of its variant.
func (m *Manager) Remove(variant, build string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy() {
		return fmt.Errorf("%w: wait until the running install is over", ErrConflict)
	}
	v, b, err := m.find(variant, build)
	if err != nil {
		return err
	}
	if b.Current && len(v.Builds) > 1 {
		return fmt.Errorf("%w: %s is in use, switch to another build first", ErrConflict, build)
	}
	dir := m.variantDir(variant)
	if b.Current {
		if err := os.Remove(filepath.Join(dir, currentName)); err != nil {
			return err
		}
	}
	if err := os.RemoveAll(filepath.Join(dir, build)); err != nil {
		return err
	}
	_ = os.Remove(dir) // only when nothing is left in it
	m.logf("engines: removed %s %s (%s)", m.project.Key, build, variant)
	return nil
}

// devicePattern matches a line of llama-server --list-devices:
//
//	Vulkan0: AMD Radeon 8060S Graphics (104448 MiB, 61446 MiB free)
var devicePattern = regexp.MustCompile(`(?m)^\s+\w+: (.+?)(?: \([0-9]+ MiB.*\))?\s*$`)

func llamaDevices(output string) []string {
	devices := []string{}
	_, list, _ := strings.Cut(output, "Available devices:")
	for _, m := range devicePattern.FindAllStringSubmatch(list, -1) {
		devices = append(devices, m[1])
	}
	return devices
}

// tryServer asks a server which GPUs it can use. The servers say they found
// none, without an error, when the libraries of their GPU runtime are
// missing.
func tryServer(ctx context.Context, server string, devices func(string) []string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	output, err := exec.CommandContext(ctx, server, "--list-devices").CombinedOutput()
	text := strings.TrimSpace(string(output))
	if err != nil {
		if len(text) > 400 {
			text = text[len(text)-400:]
		}
		if text == "" {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %s", err, text)
	}
	return devices(text), nil
}

func missingRuntime(variant string) string {
	switch variant {
	case "vulkan":
		return "Check that the GPU's Vulkan driver is installed, and that the account llama-swap runs as may use the GPU (groups render and video)"
	case "rocm":
		return "It needs AMD's ROCm runtime, with its libraries where the system looks for them (a file in /etc/ld.so.conf.d, then sudo ldconfig), and an account that may use the GPU (groups render and video)"
	case "cuda12", "cuda13":
		return "Check that nvidia-smi works and that the driver is new enough for this version of CUDA"
	}
	return "Check the GPU's driver"
}
