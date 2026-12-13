package modeldl

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// maxFailures is how many tries in a row may make no progress before a
// download fails. A try that wrote anything resets the count, so a flaky
// connection still finishes a large file.
const maxFailures = 5

// permanentError is a failure another try would not fix.
type permanentError struct{ err error }

func (e *permanentError) Error() string { return e.err.Error() }
func (e *permanentError) Unwrap() error { return e.err }

func permanent(format string, args ...any) error {
	return &permanentError{fmt.Errorf(format, args...)}
}

// errRestart means the bytes on disk cannot be continued from: the server
// ignored the range, or answered for a different one.
var errRestart = errors.New("resume refused by the server")

// checksum is the hash the hub published for a file, and how to compute it.
type checksum struct {
	want string
	hash hash.Hash
	// prefix is written before the content: git hashes a blob with a header.
	prefix []byte
}

func checksumFor(f RepoFile) *checksum {
	switch {
	case f.SHA256 != "":
		return &checksum{want: f.SHA256, hash: sha256.New()}
	case f.BlobID != "":
		return &checksum{want: f.BlobID, hash: sha1.New(), prefix: []byte("blob " + strconv.FormatInt(f.Size, 10) + "\x00")}
	}
	return nil
}

func (c *checksum) reset() {
	if c == nil {
		return
	}
	c.hash.Reset()
	c.hash.Write(c.prefix)
}

func (c *checksum) write(p []byte) {
	if c != nil {
		c.hash.Write(p)
	}
}

func (c *checksum) ok() bool {
	return c == nil || strings.EqualFold(hex.EncodeToString(c.hash.Sum(nil)), c.want)
}

// fetch downloads one file to "<dest>.part", continuing from what is there,
// and renames it once the size and checksum match.
func (m *Manager) fetch(ctx context.Context, j *job, f *jobFile) error {
	dest := filepath.Join(m.dir, f.dest)
	part := dest + partSuffix
	size := f.repoFile.Size

	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return fmt.Errorf("failed to create the folder for %s: %w", f.dest, err)
	}
	out, err := os.OpenFile(part, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return fmt.Errorf("failed to open %s: %w", f.dest+partSuffix, err)
	}
	defer out.Close()

	sum := checksumFor(f.repoFile)
	sum.reset()

	offset := int64(0)
	if info, err := out.Stat(); err == nil {
		offset = info.Size()
	}
	if offset > size {
		offset = 0
	}
	if offset > 0 {
		// The checksum covers the whole file, so the part already on disk
		// is hashed before the download continues after it.
		m.setState(j, StateVerifying)
		if err := m.hashPrefix(ctx, j, f, out, sum, offset); err != nil {
			return err
		}
		m.setState(j, StateDownloading)
	}
	if err := out.Truncate(offset); err != nil {
		return fmt.Errorf("failed to prepare %s: %w", f.dest+partSuffix, err)
	}
	m.progress(j, f, offset)

	failures := 0
	for offset < size {
		written, err := m.attempt(ctx, j, f, out, sum, offset)
		offset += written
		if err == nil {
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var perm *permanentError
		if errors.As(err, &perm) {
			return err
		}
		if errors.Is(err, errRestart) {
			offset = 0
			sum.reset()
			if terr := out.Truncate(0); terr != nil {
				return fmt.Errorf("failed to restart %s: %w", f.dest, terr)
			}
			m.progress(j, f, 0)
		}
		if written > 0 {
			failures = 0
		}
		failures++
		if failures >= maxFailures {
			return fmt.Errorf("%s: gave up after %d tries without progress: %w", f.dest, failures, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(m.retryWait * time.Duration(failures)):
		}
	}

	if !sum.ok() {
		out.Close()
		os.Remove(part)
		return fmt.Errorf("%s: the checksum does not match what Hugging Face published; the partial file was deleted", f.dest)
	}
	if err := out.Sync(); err != nil {
		return fmt.Errorf("failed to write %s: %w", f.dest, err)
	}
	if err := out.Close(); err != nil {
		return fmt.Errorf("failed to write %s: %w", f.dest, err)
	}
	if err := os.Rename(part, dest); err != nil {
		return fmt.Errorf("failed to finish %s: %w", f.dest, err)
	}
	return nil
}

func (m *Manager) hashPrefix(ctx context.Context, j *job, f *jobFile, out *os.File, sum *checksum, n int64) error {
	if sum == nil {
		return nil
	}
	buf := make([]byte, 1<<20)
	reader := io.NewSectionReader(out, 0, n)
	var done int64
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		read, err := reader.Read(buf)
		sum.write(buf[:read])
		done += int64(read)
		m.progress(j, f, done)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("failed to read %s: %w", f.dest+partSuffix, err)
		}
	}
}

// attempt makes one request for the bytes from offset on and writes what
// arrives. It returns how much it wrote even when it fails, so the caller
// can continue from there.
func (m *Manager) attempt(ctx context.Context, j *job, f *jobFile, out *os.File, sum *checksum, offset int64) (int64, error) {
	size := f.repoFile.Size
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	req, err := m.hub.request(ctx, m.hub.fileURL(j.repo, j.commit, f.repoFile.Path))
	if err != nil {
		return 0, permanent("%s: %v", f.dest, err)
	}
	// Bytes on disk must be the file's bytes, so no transport compression.
	req.Header.Set("Accept-Encoding", "identity")
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	resp, err := m.hub.Client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
		if offset > 0 {
			return 0, errRestart
		}
		if resp.ContentLength >= 0 && resp.ContentLength != size {
			return 0, permanent("%s: Hugging Face serves %d bytes where it listed %d", f.dest, resp.ContentLength, size)
		}
	case http.StatusPartialContent:
		start, total, ok := parseContentRange(resp.Header.Get("Content-Range"))
		if !ok || start != offset {
			return 0, errRestart
		}
		if total >= 0 && total != size {
			return 0, permanent("%s: Hugging Face serves %d bytes where it listed %d", f.dest, total, size)
		}
	case http.StatusRequestedRangeNotSatisfiable:
		return 0, errRestart
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		return 0, &permanentError{m.hub.statusError(resp.StatusCode, j.repo+"/"+f.repoFile.Path)}
	default:
		return 0, fmt.Errorf("the server answered HTTP %d", resp.StatusCode)
	}

	// A connection that goes quiet would otherwise hang the download for as
	// long as the TCP stack takes to notice.
	var stalled atomic.Bool
	watchdog := time.AfterFunc(m.stallTimeout, func() {
		stalled.Store(true)
		cancel()
	})
	defer watchdog.Stop()

	buf := make([]byte, 1<<20)
	var written int64
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			watchdog.Reset(m.stallTimeout)
			if offset+written+int64(n) > size {
				return written, permanent("%s: Hugging Face sent more than the %d bytes it listed", f.dest, size)
			}
			if _, werr := out.WriteAt(buf[:n], offset+written); werr != nil {
				return written, permanent("failed to write %s: %v", f.dest+partSuffix, werr)
			}
			sum.write(buf[:n])
			written += int64(n)
			m.progress(j, f, offset+written)
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			if stalled.Load() {
				return written, fmt.Errorf("no data for %s", m.stallTimeout)
			}
			return written, rerr
		}
	}
	if offset+written < size {
		return written, errors.New("the connection closed early")
	}
	return written, nil
}

// parseContentRange reads "bytes start-end/total"; total is -1 for "*".
func parseContentRange(v string) (start, total int64, ok bool) {
	rest, found := strings.CutPrefix(v, "bytes ")
	if !found {
		return 0, 0, false
	}
	span, totalText, found := strings.Cut(rest, "/")
	if !found {
		return 0, 0, false
	}
	startText, _, found := strings.Cut(span, "-")
	if !found {
		return 0, 0, false
	}
	start, err := strconv.ParseInt(strings.TrimSpace(startText), 10, 64)
	if err != nil {
		return 0, 0, false
	}
	total = -1
	if t := strings.TrimSpace(totalText); t != "*" {
		if total, err = strconv.ParseInt(t, 10, 64); err != nil {
			return 0, 0, false
		}
	}
	return start, total, true
}
