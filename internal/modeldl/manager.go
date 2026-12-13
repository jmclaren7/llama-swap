package modeldl

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	// ErrConflict is a download that cannot start as asked: the file is
	// already there, is being downloaded, or a different file has its name.
	ErrConflict = errors.New("conflict")
	// ErrNoSpace is the disk not having room for the download.
	ErrNoSpace = errors.New("not enough disk space")
)

const (
	partSuffix = ".part"
	// spaceReserve is left free on the disk on top of the download itself.
	spaceReserve = 1 << 30
	// maxFinished is how many finished jobs are kept for display.
	maxFinished = 20
	// maxListed bounds the directory listing.
	maxListed    = 2000
	maxListDepth = 4
)

type State string

const (
	StateQueued      State = "queued"
	StateDownloading State = "downloading"
	StateVerifying   State = "verifying"
	StateDone        State = "done"
	StateFailed      State = "failed"
	StateCancelled   State = "cancelled"
)

func (s State) finished() bool {
	return s == StateDone || s == StateFailed || s == StateCancelled
}

// JobFile is one file of a job.
type JobFile struct {
	// Path is the file's path in the repo.
	Path string `json:"path"`
	// Dest is where it goes, relative to the models directory.
	Dest string `json:"dest"`
	Size int64  `json:"size"`
	Done int64  `json:"done"`
}

// Job is a snapshot of one download.
type Job struct {
	ID          string     `json:"id"`
	Repo        string     `json:"repo"`
	Commit      string     `json:"commit"`
	Name        string     `json:"name"`
	State       State      `json:"state"`
	Error       string     `json:"error,omitempty"`
	Files       []JobFile  `json:"files"`
	BytesDone   int64      `json:"bytes_done"`
	BytesTotal  int64      `json:"bytes_total"`
	BytesPerSec float64    `json:"bytes_per_sec"`
	Created     time.Time  `json:"created"`
	Finished    *time.Time `json:"finished,omitempty"`
}

type jobFile struct {
	repoFile RepoFile
	dest     string // relative to the models directory
	done     int64
}

type sample struct {
	at    time.Time
	bytes int64
}

type job struct {
	id       string
	repo     string
	commit   string
	name     string
	state    State
	err      string
	files    []*jobFile
	created  time.Time
	finished time.Time
	samples  []sample
	cancel   context.CancelFunc
}

// StartRequest names files of one repo to download.
type StartRequest struct {
	Repo string `json:"repo"`
	// Revision is a branch, tag or commit; "" is the default branch.
	Revision string   `json:"revision"`
	Files    []string `json:"files"`
	// Subdir, relative to the models directory, keeps files apart whose
	// names would collide, such as the mmproj-F16.gguf of two repos.
	Subdir string `json:"subdir"`
}

// Manager owns the models directory. It runs one download at a time and
// queues the rest, so two downloads do not halve each other's speed and the
// disk-space check stays honest.
type Manager struct {
	dir string
	hub *Hub

	// retryWait and stallTimeout are shortened by tests.
	retryWait    time.Duration
	stallTimeout time.Duration
	now          func() time.Time
	freeBytes    func(dir string) (uint64, bool)

	// Logf, when set before the first download, reports how each one ended.
	Logf func(format string, args ...any)

	mu      sync.Mutex
	jobs    []*job
	seq     int
	running bool
	closed  bool
	wg      sync.WaitGroup
}

// New returns a manager for dir, which must exist.
func New(dir string, hub *Hub) (*Manager, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("models directory %s: %w", dir, err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, fmt.Errorf("models directory: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("models directory %s is not a directory", abs)
	}
	return &Manager{
		dir:          abs,
		hub:          hub,
		retryWait:    3 * time.Second,
		stallTimeout: 60 * time.Second,
		now:          time.Now,
		freeBytes:    diskFree,
	}, nil
}

func (m *Manager) Dir() string { return m.dir }

// HasToken reports whether requests to the hub carry an access token.
func (m *Manager) HasToken() bool { return m.hub.hasToken() }

// FreeBytes is the space left on the models directory's disk. ok is false
// where the platform does not report it.
func (m *Manager) FreeBytes() (free uint64, ok bool) {
	return m.freeBytes(m.dir)
}

// Listing is a repo's download choices.
type Listing struct {
	Repo   string  `json:"repo"`
	Commit string  `json:"commit"`
	Gated  bool    `json:"gated"`
	Quant  string  `json:"quant,omitempty"`
	Groups []Group `json:"groups"`
}

// Lookup resolves what the user typed and lists the repo. A quant or a file
// in the spec narrows the listing to what matches.
func (m *Manager) Lookup(ctx context.Context, input string) (Listing, error) {
	spec, err := ParseSpec(input)
	if err != nil {
		return Listing{}, err
	}
	repo, err := m.hub.Repo(ctx, spec.Repo, "")
	if err != nil {
		return Listing{}, err
	}
	groups := groupFiles(repo.Files)
	switch {
	case spec.File != "":
		groups = slices.DeleteFunc(groups, func(g Group) bool { return !slices.Contains(g.Files, spec.File) })
	case spec.Quant != "":
		groups = slices.DeleteFunc(groups, func(g Group) bool { return !strings.EqualFold(g.Quant, spec.Quant) })
	}
	if groups == nil {
		groups = []Group{}
	}
	return Listing{Repo: repo.ID, Commit: repo.Commit, Gated: repo.Gated, Quant: spec.Quant, Groups: groups}, nil
}

func cleanSubdir(subdir string) (string, error) {
	subdir = strings.TrimSpace(filepath.ToSlash(subdir))
	absolute := strings.HasPrefix(subdir, "/") || filepath.IsAbs(filepath.FromSlash(subdir))
	subdir = strings.TrimRight(subdir, "/")
	if subdir == "" {
		return "", nil
	}
	local := filepath.FromSlash(subdir)
	if absolute || !filepath.IsLocal(local) {
		return "", fmt.Errorf("%w: the folder must be inside the models directory", ErrInvalid)
	}
	for _, segment := range strings.Split(subdir, "/") {
		if strings.HasPrefix(segment, ".") {
			return "", fmt.Errorf("%w: folder names cannot start with a dot", ErrInvalid)
		}
	}
	return filepath.Clean(local), nil
}

// Start queues a download. The repo is looked up again here, so sizes and
// checksums come from the hub and not from the caller.
func (m *Manager) Start(ctx context.Context, req StartRequest) (Job, error) {
	if len(req.Files) == 0 {
		return Job{}, fmt.Errorf("%w: no files named", ErrInvalid)
	}
	subdir, err := cleanSubdir(req.Subdir)
	if err != nil {
		return Job{}, err
	}
	repo, err := m.hub.Repo(ctx, req.Repo, req.Revision)
	if err != nil {
		return Job{}, err
	}

	j := &job{repo: repo.ID, commit: repo.Commit, state: StateQueued}
	seen := map[string]bool{}
	for _, name := range req.Files {
		f, ok := repo.file(name)
		if !ok {
			return Job{}, fmt.Errorf("%w: %s has no file %q", ErrNotFound, repo.ID, name)
		}
		base := path.Base(f.Path)
		if strings.HasPrefix(base, ".") || strings.HasSuffix(base, partSuffix) || !filepath.IsLocal(base) {
			return Job{}, fmt.Errorf("%w: %q cannot be downloaded", ErrInvalid, name)
		}
		dest := filepath.Join(subdir, base)
		if seen[dest] {
			return Job{}, fmt.Errorf("%w: two of the files would both be saved as %s", ErrInvalid, dest)
		}
		seen[dest] = true
		j.files = append(j.files, &jobFile{repoFile: f, dest: dest})
	}
	j.name = strings.TrimSuffix(path.Base(req.Files[0]), ".gguf")
	if parts := splitSiblings(req.Files[0]); parts != nil {
		j.name = strings.TrimSuffix(path.Base(splitPattern.ReplaceAllString(req.Files[0], ".gguf")), ".gguf")
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return Job{}, fmt.Errorf("%w: llama-swap is shutting down", ErrConflict)
	}

	// Bytes other unfinished jobs still have to write count against the
	// free space too.
	var pending int64
	for _, other := range m.jobs {
		if other.state.finished() {
			continue
		}
		for _, f := range other.files {
			if seen[f.dest] {
				return Job{}, fmt.Errorf("%w: %s is already being downloaded", ErrConflict, f.dest)
			}
			pending += f.repoFile.Size - f.done
		}
	}

	var need int64
	missing := 0
	for _, f := range j.files {
		abs := filepath.Join(m.dir, f.dest)
		if info, err := os.Stat(abs); err == nil {
			if info.IsDir() || info.Size() != f.repoFile.Size {
				return Job{}, fmt.Errorf("%w: a different file named %s is already there; delete it or choose a folder", ErrConflict, f.dest)
			}
			f.done = f.repoFile.Size
			continue
		}
		missing++
		have := int64(0)
		if info, err := os.Stat(abs + partSuffix); err == nil && info.Size() <= f.repoFile.Size {
			have = info.Size()
		}
		need += f.repoFile.Size - have
	}
	if missing == 0 {
		return Job{}, fmt.Errorf("%w: already downloaded", ErrConflict)
	}
	if free, ok := m.freeBytes(m.dir); ok && uint64(need+pending+spaceReserve) > free {
		return Job{}, fmt.Errorf("%w: %s needs %s and the disk has %s free", ErrNoSpace, j.name, formatBytes(need+pending), formatBytes(int64(free)))
	}

	// A new try replaces the record of an earlier one for the same files.
	m.jobs = slices.DeleteFunc(m.jobs, func(other *job) bool {
		return other.state.finished() && slices.ContainsFunc(other.files, func(f *jobFile) bool { return seen[f.dest] })
	})

	m.seq++
	j.id = fmt.Sprintf("%d", m.seq)
	j.created = m.now()
	m.jobs = append(m.jobs, j)
	m.trim()
	if !m.running {
		m.running = true
		m.wg.Add(1)
		go m.run()
	}
	return m.snapshot(j), nil
}

// trim forgets the oldest finished jobs beyond maxFinished.
func (m *Manager) trim() {
	finished := 0
	for _, j := range m.jobs {
		if j.state.finished() {
			finished++
		}
	}
	m.jobs = slices.DeleteFunc(m.jobs, func(j *job) bool {
		if finished > maxFinished && j.state.finished() {
			finished--
			return true
		}
		return false
	})
}

func (m *Manager) snapshot(j *job) Job {
	out := Job{
		ID: j.id, Repo: j.repo, Commit: j.commit, Name: j.name,
		State: j.state, Error: j.err, Created: j.created,
		Files: make([]JobFile, 0, len(j.files)),
	}
	for _, f := range j.files {
		out.Files = append(out.Files, JobFile{Path: f.repoFile.Path, Dest: filepath.ToSlash(f.dest), Size: f.repoFile.Size, Done: f.done})
		out.BytesDone += f.done
		out.BytesTotal += f.repoFile.Size
	}
	if !j.finished.IsZero() {
		finished := j.finished
		out.Finished = &finished
	}
	if j.state == StateDownloading && len(j.samples) > 1 {
		first, last := j.samples[0], j.samples[len(j.samples)-1]
		if dt := last.at.Sub(first.at).Seconds(); dt > 0 {
			out.BytesPerSec = float64(last.bytes-first.bytes) / dt
		}
	}
	return out
}

// Jobs returns every job the manager remembers, oldest first.
func (m *Manager) Jobs() []Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Job, 0, len(m.jobs))
	for _, j := range m.jobs {
		out = append(out, m.snapshot(j))
	}
	return out
}

// Remove cancels a job that is queued or running, and forgets one that has
// finished. A cancelled download keeps its .part file, so starting it again
// resumes.
func (m *Manager) Remove(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, j := range m.jobs {
		if j.id != id {
			continue
		}
		switch {
		case j.state.finished():
			m.jobs = slices.Delete(m.jobs, i, i+1)
		case j.cancel != nil:
			j.cancel()
		default:
			j.state = StateCancelled
			j.finished = m.now()
		}
		return nil
	}
	return fmt.Errorf("%w: no download %s", ErrNotFound, id)
}

// Close stops every download and waits for the worker. Partial files stay.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	for _, j := range m.jobs {
		if j.state.finished() {
			continue
		}
		if j.cancel != nil {
			j.cancel()
		} else {
			j.state = StateCancelled
			j.finished = m.now()
		}
	}
	m.mu.Unlock()
	m.wg.Wait()
}

func (m *Manager) run() {
	defer m.wg.Done()
	for {
		m.mu.Lock()
		var next *job
		for _, j := range m.jobs {
			if j.state == StateQueued {
				next = j
				break
			}
		}
		if next == nil {
			m.running = false
			m.mu.Unlock()
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		next.cancel = cancel
		next.state = StateDownloading
		m.mu.Unlock()

		err := m.download(ctx, next)
		cancel()

		m.mu.Lock()
		next.cancel = nil
		next.finished = m.now()
		switch {
		case err == nil:
			next.state = StateDone
		case errors.Is(err, context.Canceled):
			next.state = StateCancelled
		default:
			next.state = StateFailed
			next.err = err.Error()
		}
		state, name, reason := next.state, next.name, next.err
		m.mu.Unlock()

		if m.Logf != nil {
			if reason != "" {
				m.Logf("downloads: %s %s: %s", name, state, reason)
			} else {
				m.Logf("downloads: %s %s", name, state)
			}
		}
	}
}

func (m *Manager) download(ctx context.Context, j *job) error {
	for _, f := range j.files {
		if f.done == f.repoFile.Size {
			continue // already on disk when the job started
		}
		if err := m.fetch(ctx, j, f); err != nil {
			return err
		}
	}
	return nil
}

// progress records bytes written for f and keeps a short history for the
// speed shown to the user.
func (m *Manager) progress(j *job, f *jobFile, done int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f.done = done
	now := m.now()
	if n := len(j.samples); n > 0 && now.Sub(j.samples[n-1].at) < time.Second {
		return
	}
	var total int64
	for _, file := range j.files {
		total += file.done
	}
	j.samples = append(j.samples, sample{now, total})
	if len(j.samples) > 15 {
		j.samples = j.samples[len(j.samples)-15:]
	}
}

func (m *Manager) setState(j *job, s State) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j.state = s
	j.samples = nil
}

// LocalFile is a file in the models directory.
type LocalFile struct {
	// Path is relative to the models directory, with forward slashes.
	Path     string    `json:"path"`
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
	// Partial is an unfinished download.
	Partial bool `json:"partial,omitempty"`
	// Link is a symlink. Deleting it leaves what it points at.
	Link bool `json:"link,omitempty"`
	// Busy is a file a queued or running download is writing.
	Busy bool `json:"busy,omitempty"`
}

// Files lists the models directory, skipping hidden entries.
func (m *Manager) Files() ([]LocalFile, error) {
	busy := m.busyPaths()
	var out []LocalFile
	err := filepath.WalkDir(m.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == m.dir {
				return err
			}
			return nil // an unreadable entry is not worth failing the listing
		}
		if p == m.dir {
			return nil
		}
		rel, relErr := filepath.Rel(m.dir, p)
		if relErr != nil {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if strings.Count(rel, string(filepath.Separator)) >= maxListDepth-1 {
				return filepath.SkipDir
			}
			return nil
		}
		if len(out) >= maxListed {
			return filepath.SkipAll
		}
		info, statErr := os.Stat(p)
		if statErr != nil {
			// A dangling symlink is still an entry the user can delete.
			info, statErr = os.Lstat(p)
			if statErr != nil {
				return nil
			}
		}
		if info.IsDir() {
			return nil // a symlink to a directory; not followed
		}
		out = append(out, LocalFile{
			Path:     filepath.ToSlash(rel),
			Size:     info.Size(),
			Modified: info.ModTime(),
			Partial:  strings.HasSuffix(d.Name(), partSuffix),
			Link:     d.Type()&fs.ModeSymlink != 0,
			Busy:     busy[rel],
		})
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list %s: %w", m.dir, err)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	if out == nil {
		out = []LocalFile{}
	}
	return out, nil
}

// busyPaths is every path an unfinished job writes, relative to the models
// directory.
func (m *Manager) busyPaths() map[string]bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	busy := map[string]bool{}
	for _, j := range m.jobs {
		if j.state.finished() {
			continue
		}
		for _, f := range j.files {
			if f.done < f.repoFile.Size {
				busy[f.dest] = true
				busy[f.dest+partSuffix] = true
			}
		}
	}
	return busy
}

// Abs returns the absolute path of a listed file.
func (m *Manager) Abs(rel string) string {
	return filepath.Join(m.dir, filepath.FromSlash(rel))
}

// DeleteFile removes one file from the models directory. A symlink is
// removed, not what it points at.
func (m *Manager) DeleteFile(rel string) error {
	local := filepath.FromSlash(rel)
	if rel == "" || !filepath.IsLocal(local) {
		return fmt.Errorf("%w: %q is not a file in the models directory", ErrInvalid, rel)
	}
	local = filepath.Clean(local)
	for _, segment := range strings.Split(local, string(filepath.Separator)) {
		if strings.HasPrefix(segment, ".") {
			return fmt.Errorf("%w: %q is not a file in the models directory", ErrInvalid, rel)
		}
	}
	if m.busyPaths()[local] {
		return fmt.Errorf("%w: %s is being downloaded; cancel the download first", ErrConflict, rel)
	}
	abs := filepath.Join(m.dir, local)
	info, err := os.Lstat(abs)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %s", ErrNotFound, rel)
	}
	if err != nil {
		return fmt.Errorf("failed to read %s: %w", rel, err)
	}
	if info.IsDir() {
		return fmt.Errorf("%w: %s is a folder", ErrInvalid, rel)
	}
	if err := os.Remove(abs); err != nil {
		return fmt.Errorf("failed to delete %s: %w", rel, err)
	}
	return nil
}

func formatBytes(n int64) string {
	const gib = 1 << 30
	if n >= gib {
		return fmt.Sprintf("%.1f GiB", float64(n)/gib)
	}
	return fmt.Sprintf("%.0f MiB", float64(n)/(1<<20))
}
