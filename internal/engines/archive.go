package engines

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	maxEntries  = 20000
	maxUnpacked = 16 << 30
)

// unpack writes the files of a .tar.gz into dir, without the directory they
// are all in. Nothing is written outside dir: names that lead out are
// refused, and os.Root does not follow a link that does.
func unpack(archive io.Reader, dir string) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	gz, err := gzip.NewReader(archive)
	if err != nil {
		return err
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	left := int64(maxUnpacked)
	for n := 0; ; n++ {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if n >= maxEntries {
			return fmt.Errorf("the archive has more than %d entries", maxEntries)
		}
		name := path.Clean(strings.TrimPrefix(h.Name, "./"))
		if !filepath.IsLocal(name) {
			return fmt.Errorf("the archive has an entry outside its directory: %q", h.Name)
		}
		_, rest, inside := strings.Cut(name, "/")
		if h.Typeflag == tar.TypeDir && !inside {
			continue
		}
		if inside {
			name = rest
		}
		if err := root.MkdirAll(path.Dir(name), 0o755); err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeDir:
			err = root.MkdirAll(name, 0o755)
		case tar.TypeReg:
			if left -= h.Size; left < 0 {
				return fmt.Errorf("the archive unpacks to more than %d GiB", maxUnpacked>>30)
			}
			err = writeEntry(root, name, h, tr)
		case tar.TypeSymlink:
			if path.IsAbs(h.Linkname) || !filepath.IsLocal(path.Join(path.Dir(name), h.Linkname)) {
				return fmt.Errorf("the archive has a link out of its directory: %q to %q", h.Name, h.Linkname)
			}
			_ = root.Remove(name)
			err = root.Symlink(h.Linkname, name)
		default:
			return fmt.Errorf("the archive has an entry that is not a file: %q", h.Name)
		}
		if err != nil {
			return err
		}
	}
}

func writeEntry(root *os.Root, name string, h *tar.Header, from io.Reader) error {
	mode := os.FileMode(0o644)
	if h.Mode&0o111 != 0 {
		mode = 0o755
	}
	_ = root.Remove(name) // the second archive may bring a file of the first
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, from)
	return errors.Join(err, f.Close())
}
