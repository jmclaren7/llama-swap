// Package modeldl downloads model files from Hugging Face into one directory
// on the host, and lists and deletes what is there.
//
// A download is resumable and checked: bytes go to a ".part" file next to the
// destination, and the file only takes its final name once its size and
// checksum match what the hub published for the pinned commit.
package modeldl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var (
	// ErrInvalid is a request this package refuses before talking to the hub.
	ErrInvalid = errors.New("invalid request")
	// ErrNotFound is a repo, revision, file or job that does not exist.
	ErrNotFound = errors.New("not found")
	// ErrAccess is the hub refusing the request: a private or gated repo, or
	// one that does not exist asked for without a token.
	ErrAccess = errors.New("access denied")
	// ErrUnreachable is the hub not answering, or answering with an error
	// that is not about the request.
	ErrUnreachable = errors.New("hub unreachable")
)

const defaultEndpoint = "https://huggingface.co"

var repoPattern = regexp.MustCompile(`^[\w.-]+/[\w.-]+$`)

// Hub is a Hugging Face endpoint.
type Hub struct {
	// BaseURL has no trailing slash.
	BaseURL string
	// Token returns the access token, or "" for anonymous requests. It is
	// called per request so a token added while llama-swap runs is used.
	Token  func() string
	Client *http.Client
}

// NewHub returns the hub at HF_ENDPOINT, or huggingface.co when that is
// unset, using the token the Hugging Face tools use.
func NewHub() *Hub {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("HF_ENDPOINT")), "/")
	if base == "" {
		base = defaultEndpoint
	}
	return &Hub{BaseURL: base, Token: DefaultToken, Client: newHTTPClient()}
}

// newHTTPClient has no overall timeout, because a model takes as long as it
// takes. A stalled transfer is caught by the reader, not here.
func newHTTPClient() *http.Client {
	return &http.Client{Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          4,
		IdleConnTimeout:       60 * time.Second,
	}}
}

// DefaultToken reads HF_TOKEN, then the file `hf auth login` writes.
func DefaultToken() string {
	if tok := strings.TrimSpace(os.Getenv("HF_TOKEN")); tok != "" {
		return tok
	}
	home := os.Getenv("HF_HOME")
	if home == "" {
		userHome, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		home = filepath.Join(userHome, ".cache", "huggingface")
	}
	data, err := os.ReadFile(filepath.Join(home, "token"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

// Spec is what a user typed or pasted to name a repo.
type Spec struct {
	Repo string
	// Quant narrows the listing, from "owner/repo:Q4_K_M".
	Quant string
	// File is the one file a pasted file URL points at.
	File string
}

var fileURLPattern = regexp.MustCompile(`^([^/]+/[^/:]+)/(?:blob|resolve)/[^/]+/(.+)$`)

// ParseSpec accepts owner/repo, owner/repo:QUANT, or a huggingface.co URL of
// a repo or of one file in it.
func ParseSpec(s string) (Spec, error) {
	s = strings.TrimSpace(s)
	if u, err := url.Parse(s); err == nil && u.Host != "" {
		s = u.Host + u.Path
	}
	for _, host := range []string{"www.huggingface.co/", "huggingface.co/", "hf.co/"} {
		if rest, ok := strings.CutPrefix(s, host); ok {
			s = rest
			break
		}
	}
	s = strings.Trim(s, "/")

	if m := fileURLPattern.FindStringSubmatch(s); m != nil {
		if !repoPattern.MatchString(m[1]) {
			return Spec{}, specError(s)
		}
		return Spec{Repo: m[1], File: m[2]}, nil
	}
	if i := strings.Index(s, "/tree/"); i >= 0 {
		s = s[:i]
	}
	var spec Spec
	spec.Repo, spec.Quant, _ = strings.Cut(s, ":")
	if !repoPattern.MatchString(spec.Repo) {
		return Spec{}, specError(s)
	}
	return spec, nil
}

func specError(s string) error {
	return fmt.Errorf("%w: %q is not a Hugging Face repo; use owner/repo, for example unsloth/Qwen3-0.6B-GGUF", ErrInvalid, s)
}

// RepoFile is one file of a repo at a pinned commit.
type RepoFile struct {
	Path string
	Size int64
	// SHA256 is set for files stored in LFS, which is every model file.
	SHA256 string
	// BlobID is the git blob hash, the only checksum of a non-LFS file.
	BlobID string
}

// Repo is a repo's file list at one commit.
type Repo struct {
	ID string
	// Commit is the hash the revision resolved to. Downloads use it, so a
	// push to the repo mid-download cannot mix two versions of a file.
	Commit string
	Gated  bool
	Files  []RepoFile
}

func (r Repo) file(p string) (RepoFile, bool) {
	for _, f := range r.Files {
		if f.Path == p {
			return f, true
		}
	}
	return RepoFile{}, false
}

func (h *Hub) request(ctx context.Context, rawURL string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "llama-swap")
	if h.Token != nil {
		if tok := h.Token(); tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
	}
	return req, nil
}

func (h *Hub) hasToken() bool {
	return h.Token != nil && h.Token() != ""
}

// statusError turns a hub status into one of this package's errors. Without
// a token the hub answers 401 for a repo that does not exist too, so the
// message cannot tell the two apart.
func (h *Hub) statusError(status int, what string) error {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		if h.hasToken() {
			return fmt.Errorf("%w: %s is private or gated and this token may not read it; accept the model's terms on its Hugging Face page", ErrAccess, what)
		}
		return fmt.Errorf("%w: %s was not found, or it is private or gated; check the name, and for a gated model set HF_TOKEN for llama-swap", ErrAccess, what)
	case http.StatusNotFound:
		return fmt.Errorf("%w: %s", ErrNotFound, what)
	default:
		return fmt.Errorf("%w: Hugging Face answered HTTP %d for %s", ErrUnreachable, status, what)
	}
}

// Repo lists the files of repo at revision ("" for the default branch).
func (h *Hub) Repo(ctx context.Context, repo, revision string) (Repo, error) {
	if !repoPattern.MatchString(repo) {
		return Repo{}, specError(repo)
	}
	u := h.BaseURL + "/api/models/" + repo
	if revision != "" {
		u += "/revision/" + url.PathEscape(revision)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := h.request(ctx, u+"?blobs=true")
	if err != nil {
		return Repo{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	resp, err := h.Client.Do(req)
	if err != nil {
		return Repo{}, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Repo{}, h.statusError(resp.StatusCode, repo)
	}

	var body struct {
		ID  string `json:"id"`
		SHA string `json:"sha"`
		// Gated is false, "auto" or "manual".
		Gated    any `json:"gated"`
		Siblings []struct {
			Name   string `json:"rfilename"`
			Size   int64  `json:"size"`
			BlobID string `json:"blobId"`
			LFS    *struct {
				SHA256 string `json:"sha256"`
				Size   int64  `json:"size"`
			} `json:"lfs"`
		} `json:"siblings"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return Repo{}, fmt.Errorf("%w: unreadable answer for %s: %v", ErrUnreachable, repo, err)
	}
	if body.SHA == "" {
		return Repo{}, fmt.Errorf("%w: no commit in the answer for %s", ErrUnreachable, repo)
	}

	out := Repo{ID: repo, Commit: body.SHA}
	switch gated := body.Gated.(type) {
	case bool:
		out.Gated = gated
	case string:
		out.Gated = gated != ""
	}
	for _, s := range body.Siblings {
		f := RepoFile{Path: s.Name, Size: s.Size, BlobID: s.BlobID}
		if s.LFS != nil {
			f.SHA256 = s.LFS.SHA256
			f.Size = s.LFS.Size
		}
		out.Files = append(out.Files, f)
	}
	return out, nil
}

// fileURL is where a file's bytes are served at a pinned commit.
func (h *Hub) fileURL(repo, commit, file string) string {
	segments := strings.Split(file, "/")
	for i, s := range segments {
		segments[i] = url.PathEscape(s)
	}
	return h.BaseURL + "/" + repo + "/resolve/" + url.PathEscape(commit) + "/" + strings.Join(segments, "/")
}

const (
	KindModel     = "model"
	KindProjector = "projector"
	KindOther     = "other"
)

// Group is one thing a user would download: a model with all the parts of
// its split GGUF, or a single other file.
type Group struct {
	// Name is the file name, without the part number of a split GGUF.
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Quant string `json:"quant,omitempty"`
	Size  int64  `json:"size"`
	// Files are the repo paths to download, in part order.
	Files []string `json:"files"`
}

var (
	splitPattern = regexp.MustCompile(`-(\d{5})-of-(\d{5})\.gguf$`)
	quantPattern = regexp.MustCompile(`(?i)((?:UD-)?(?:I?Q\d\w*|BF16|F16|F32))$`)
)

// splitSiblings returns every part of the split GGUF that name is a part of,
// or nil when name is not one.
func splitSiblings(name string) []string {
	m := splitPattern.FindStringSubmatchIndex(name)
	if m == nil {
		return nil
	}
	total, err := strconv.Atoi(name[m[4]:m[5]])
	if err != nil || total < 1 || total > 999 {
		return nil
	}
	stem := name[:m[0]]
	parts := make([]string, 0, total)
	for i := 1; i <= total; i++ {
		parts = append(parts, fmt.Sprintf("%s-%05d-of-%05d.gguf", stem, i, total))
	}
	return parts
}

// Parts returns every part of the split GGUF that name is a part of, or
// name alone when it is not one.
func Parts(name string) []string {
	if parts := splitSiblings(name); parts != nil {
		return parts
	}
	return []string{name}
}

// Stem returns a model file's base name without .gguf and without the part
// number of a split GGUF.
func Stem(name string) string {
	return strings.TrimSuffix(path.Base(splitPattern.ReplaceAllString(filepath.ToSlash(name), ".gguf")), ".gguf")
}

// Quant returns the quantization label a model file's name ends in, such as
// Q4_K_M or UD-Q6_K_XL, or "" when it has none.
func Quant(name string) string {
	return quantPattern.FindString(Stem(name))
}

// FirstPart returns the first part of the split GGUF that name is a part of,
// or name itself when it is not one.
func FirstPart(name string) string {
	if parts := splitSiblings(name); parts != nil {
		return parts[0]
	}
	return name
}

// groupFiles turns a repo's files into download choices. GGUF helpers that
// are not models on their own (vision projectors, importance matrices, MTP
// draft heads) are listed as such, and a split GGUF missing a part is left
// out because it cannot be loaded.
func groupFiles(files []RepoFile) []Group {
	byPath := map[string]RepoFile{}
	for _, f := range files {
		byPath[f.Path] = f
	}

	var groups []Group
	for _, f := range files {
		base := path.Base(f.Path)
		if strings.HasPrefix(base, ".") {
			continue
		}
		low := strings.ToLower(f.Path)
		if !strings.HasSuffix(low, ".gguf") {
			groups = append(groups, Group{Name: f.Path, Kind: KindOther, Size: f.Size, Files: []string{f.Path}})
			continue
		}

		g := Group{Name: f.Path, Kind: KindModel, Size: f.Size, Files: []string{f.Path}}
		if parts := splitSiblings(f.Path); parts != nil {
			if parts[0] != f.Path {
				continue
			}
			g.Size = 0
			complete := true
			for _, p := range parts {
				part, ok := byPath[p]
				if !ok {
					complete = false
					break
				}
				g.Size += part.Size
			}
			if !complete {
				continue
			}
			g.Files = parts
			g.Name = splitPattern.ReplaceAllString(f.Path, ".gguf")
		}

		lowBase := strings.ToLower(base)
		switch {
		case strings.Contains(lowBase, "mmproj"):
			g.Kind = KindProjector
		case strings.Contains(lowBase, "imatrix"), strings.HasPrefix(lowBase, "mtp-"), strings.HasPrefix(low, "mtp/"):
			g.Kind = KindOther
		}
		if g.Kind != KindOther {
			stem := strings.TrimSuffix(path.Base(g.Name), path.Ext(g.Name))
			g.Quant = quantPattern.FindString(stem)
		}
		groups = append(groups, g)
	}

	rank := map[string]int{KindModel: 0, KindProjector: 1, KindOther: 2}
	sort.SliceStable(groups, func(i, j int) bool {
		if rank[groups[i].Kind] != rank[groups[j].Kind] {
			return rank[groups[i].Kind] < rank[groups[j].Kind]
		}
		if groups[i].Kind == KindOther {
			return groups[i].Name < groups[j].Name
		}
		return groups[i].Size < groups[j].Size
	})
	return groups
}
