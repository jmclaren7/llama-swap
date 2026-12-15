package engines

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	maxEntries  = 20000
	maxUnpacked = 16 << 30
)

// archiveExt is the extension a downloaded archive is saved with.
func archiveExt(name string) string {
	if strings.HasSuffix(name, ".zip") {
		return ".zip"
	}
	return ".tar.gz"
}

// unpackFile unpacks a .zip or .tar.gz into dir. With strip, the directory
// that holds everything in the archive is left out: llama.cpp's archives
// have one, the others put their files at the top.
func unpackFile(file, dir string, strip bool) error {
	if strings.HasSuffix(file, ".zip") {
		return unpackZip(file, dir, strip)
	}
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	return unpack(f, dir, strip)
}

// entryName is where an archive entry goes in dir, or "" for an entry to
// skip. Names that lead out of dir are refused.
func entryName(name string, isDir, strip bool) (string, error) {
	clean := path.Clean(strings.TrimPrefix(name, "./"))
	if clean == "." {
		return "", nil
	}
	if !filepath.IsLocal(clean) {
		return "", fmt.Errorf("the archive has an entry outside its directory: %q", name)
	}
	if !strip {
		return clean, nil
	}
	_, rest, inside := strings.Cut(clean, "/")
	switch {
	case inside:
		return rest, nil
	case isDir:
		return "", nil
	}
	return clean, nil
}

// unpack writes the files of a .tar.gz into dir. Nothing is written outside
// dir: names that lead out are refused, and os.Root does not follow a link
// that does.
func unpack(archive io.Reader, dir string, strip bool) error {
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
		name, err := entryName(h.Name, h.Typeflag == tar.TypeDir, strip)
		if err != nil {
			return err
		}
		if name == "" {
			continue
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
			err = writeEntry(root, name, h.FileInfo().Mode(), tr)
		case tar.TypeSymlink:
			err = writeLink(root, name, h.Name, h.Linkname)
		default:
			return fmt.Errorf("the archive has an entry that is not a file: %q", h.Name)
		}
		if err != nil {
			return err
		}
	}
}

func writeLink(root *os.Root, name, entry, target string) error {
	if path.IsAbs(target) || !filepath.IsLocal(path.Join(path.Dir(name), target)) {
		return fmt.Errorf("the archive has a link out of its directory: %q to %q", entry, target)
	}
	_ = root.Remove(name)
	return root.Symlink(target, name)
}

// unpackZip is unpack for a .zip, which is read from the end, so it needs
// the whole file.
func unpackZip(file, dir string, strip bool) error {
	zr, err := zip.OpenReader(file)
	if err != nil {
		return err
	}
	defer zr.Close()
	if len(zr.File) > maxEntries {
		return fmt.Errorf("the archive has more than %d entries", maxEntries)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	left := int64(maxUnpacked)
	for _, f := range zr.File {
		mode := f.Mode()
		name, err := entryName(f.Name, mode.IsDir(), strip)
		if err != nil {
			return err
		}
		if name == "" {
			continue
		}
		if err := root.MkdirAll(path.Dir(name), 0o755); err != nil {
			return err
		}
		switch {
		case mode.IsDir():
			err = root.MkdirAll(name, 0o755)
		case mode.IsRegular():
			if left -= int64(f.UncompressedSize64); left < 0 || f.UncompressedSize64 > maxUnpacked {
				return fmt.Errorf("the archive unpacks to more than %d GiB", maxUnpacked>>30)
			}
			err = writeZipEntry(root, name, f)
		case mode&fs.ModeSymlink != 0:
			var target []byte
			target, err = readZipEntry(f, 4096)
			if err == nil {
				err = writeLink(root, name, f.Name, string(target))
			}
		default:
			return fmt.Errorf("the archive has an entry that is not a file: %q", f.Name)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func readZipEntry(f *zip.File, limit int64) ([]byte, error) {
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(io.LimitReader(r, limit))
}

func writeZipEntry(root *os.Root, name string, f *zip.File) error {
	r, err := f.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	// A zip says how large a file is, but the data is what counts.
	return writeEntry(root, name, f.Mode(), io.LimitReader(r, int64(f.UncompressedSize64)))
}

func writeEntry(root *os.Root, name string, perm fs.FileMode, from io.Reader) error {
	mode := os.FileMode(0o644)
	if perm&0o111 != 0 {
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
