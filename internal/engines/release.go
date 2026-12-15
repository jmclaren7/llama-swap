package engines

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

var (
	// ErrNotFound is a build, variant or job that does not exist.
	ErrNotFound = errors.New("not found")
	// ErrInvalid is a request that names something it cannot.
	ErrInvalid = errors.New("invalid")
	// ErrConflict is a request that does not fit what is installed or
	// running now.
	ErrConflict = errors.New("conflict")
	// ErrUpstream is GitHub not answering, or answering with something else.
	ErrUpstream = errors.New("could not read the releases")
)

// Asset is a file of a release.
type Asset struct {
	Name   string
	URL    string
	Size   int64
	SHA256 string
}

// Release is one build of a project.
type Release struct {
	// Build is the tag, such as b12977.
	Build string
	// Version is the release the build was published as, such as v1.1.1.
	// Most llama.cpp builds have none.
	Version   string
	Published time.Time
	Assets    []Asset
}

// Releases reads a project's releases from GitHub. Answers are kept for a
// while: GitHub allows 60 requests an hour without an account.
type Releases struct {
	// Project is whose releases they are; nil is llama.cpp.
	Project *Project
	// API is the repository's address in GitHub's API.
	API  string
	HTTP *http.Client
	Keep time.Duration

	mu    sync.Mutex
	cache map[string]cachedRelease
}

type cachedRelease struct {
	release Release
	at      time.Time
}

// NewReleases reads from the project's own repository.
func NewReleases(p *Project) *Releases {
	return &Releases{
		Project: p,
		API:     "https://api.github.com/repos/" + p.Repo,
		HTTP:    &http.Client{},
		Keep:    15 * time.Minute,
	}
}

func (r *Releases) project() *Project {
	if r.Project == nil {
		return LlamaCpp
	}
	return r.Project
}

type githubRelease struct {
	Tag        string    `json:"tag_name"`
	Draft      bool      `json:"draft"`
	Prerelease bool      `json:"prerelease"`
	Published  time.Time `json:"published_at"`
	Assets     []struct {
		Name   string `json:"name"`
		URL    string `json:"browser_download_url"`
		Size   int64  `json:"size"`
		Digest string `json:"digest"`
	} `json:"assets"`
}

func (g githubRelease) release() Release {
	r := Release{Build: g.Tag, Published: g.Published}
	for _, a := range g.Assets {
		sha, ok := strings.CutPrefix(a.Digest, "sha256:")
		if !ok {
			sha = ""
		}
		r.Assets = append(r.Assets, Asset{Name: a.Name, URL: a.URL, Size: a.Size, SHA256: strings.ToLower(sha)})
	}
	return r
}

func (r *Releases) get(ctx context.Context, url string, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "llama-swap")
	resp, err := r.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, ErrNotFound
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests:
		return nil, fmt.Errorf("%w: GitHub allows no more requests from this address for now, try again in an hour", ErrUpstream)
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("%w: GitHub answered %s", ErrUpstream, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	return data, nil
}

func (r *Releases) read(ctx context.Context, path string, into any) error {
	data, err := r.get(ctx, r.API+path, 16<<20)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, into); err != nil {
		return fmt.Errorf("%w: %v", ErrUpstream, err)
	}
	return nil
}

func (r *Releases) cached(key string, load func() (Release, error)) (Release, error) {
	r.mu.Lock()
	c, found := r.cache[key]
	r.mu.Unlock()
	if found && time.Since(c.at) < r.Keep {
		return c.release, nil
	}
	release, err := load()
	if err != nil {
		return Release{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cache == nil {
		r.cache = map[string]cachedRelease{}
	}
	r.cache[key] = cachedRelease{release, time.Now()}
	return release, nil
}

// Build returns the build with the given tag.
func (r *Releases) Build(ctx context.Context, build string) (Release, error) {
	p := r.project()
	if !p.build.MatchString(build) {
		return Release{}, fmt.Errorf("%w: %q is not a %s build, which looks like %s", ErrInvalid, build, p.Key, p.buildExample)
	}
	release, err := r.cached(build, func() (Release, error) {
		var g githubRelease
		if err := r.read(ctx, "/releases/tags/"+build, &g); err != nil {
			if errors.Is(err, ErrNotFound) {
				err = fmt.Errorf("%w: %s has no build %s", ErrNotFound, p.Key, build)
			}
			return Release{}, err
		}
		if g.Tag != build {
			return Release{}, fmt.Errorf("%w: asked for %s and got %q", ErrUpstream, build, g.Tag)
		}
		return g.release(), nil
	})
	if err != nil {
		return Release{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if stable, found := r.cache["stable"]; found && stable.release.Build == build {
		release.Version = stable.release.Version
	}
	return release, nil
}

// Stable returns the build to take: for llama.cpp, the one its latest
// version release was made from.
func (r *Releases) Stable(ctx context.Context) (Release, error) {
	return r.cached("stable", func() (Release, error) { return r.project().stable(ctx, r) })
}

// Newest returns the latest build, which came out within hours and has had
// no more testing than the project's own checks.
func (r *Releases) Newest(ctx context.Context) (Release, error) {
	return r.cached("newest", func() (Release, error) { return r.project().newest(ctx, r) })
}

// llamaStable is the build of llama.cpp's latest version release. That
// release holds no programs, only a file that names the build it was made
// from.
func llamaStable(ctx context.Context, r *Releases) (Release, error) {
	var g githubRelease
	if err := r.read(ctx, "/releases/latest", &g); err != nil {
		return Release{}, err
	}
	if r.project().build.MatchString(g.Tag) {
		return g.release(), nil
	}
	for _, a := range g.Assets {
		if a.Name != "nightly-tag.txt" {
			continue
		}
		data, err := r.get(ctx, a.URL, 64)
		if err != nil {
			return Release{}, err
		}
		release, err := r.Build(ctx, strings.TrimSpace(string(data)))
		if err != nil {
			return Release{}, err
		}
		release.Version = g.Tag
		return release, nil
	}
	return Release{}, fmt.Errorf("%w: release %s does not say which build it is", ErrUpstream, g.Tag)
}

func llamaNewest(ctx context.Context, r *Releases) (Release, error) {
	return latestWithVariants(ctx, r)
}
