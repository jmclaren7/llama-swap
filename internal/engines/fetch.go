package engines

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

// maxFailures is how many tries in a row may bring nothing before a
// download fails.
const maxFailures = 5

// retryWait is a variable so that tests do not wait.
var retryWait = 3 * time.Second

// stallTimeout ends a try whose connection has gone quiet.
const stallTimeout = 60 * time.Second

// fetch downloads an asset to path and checks it. A connection that breaks
// is picked up where it stopped. progress gets the bytes as they come, and a
// negative number when the download starts over.
func fetch(ctx context.Context, client *http.Client, a Asset, path string, progress func(int64)) error {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()

	have := int64(0)
	for failures := 0; have < a.Size; {
		n, err := fetchSome(ctx, client, a, f, have, progress)
		if n < 0 {
			progress(-have)
			have = 0
		} else {
			have += n
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if n > 0 {
			failures = 0
		} else if failures++; failures >= maxFailures {
			if err == nil {
				err = io.ErrUnexpectedEOF
			}
			return fmt.Errorf("the download failed: %w", err)
		}
		if err != nil {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(retryWait):
			}
		}
	}

	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return err
	}
	if got := hex.EncodeToString(hash.Sum(nil)); got != a.SHA256 {
		return fmt.Errorf("the checksum does not match the one GitHub lists, so the file was not used (got %s, want %s)", got, a.SHA256)
	}
	return nil
}

// fetchSome appends what one connection brings and returns how much that
// was, or -1 when the server does not continue and f was emptied.
func fetchSome(ctx context.Context, client *http.Client, a Asset, f *os.File, have int64, progress func(int64)) (int64, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.URL, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", "llama-swap")
	if have > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
	}
	quiet := time.AfterFunc(stallTimeout, cancel)
	defer quiet.Stop()
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	switch {
	case have > 0 && resp.StatusCode == http.StatusOK:
		if err := f.Truncate(0); err != nil {
			return 0, err
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return 0, err
		}
		return -1, errors.New("the server does not continue a download")
	case have > 0 && resp.StatusCode != http.StatusPartialContent, have == 0 && resp.StatusCode != http.StatusOK:
		return 0, fmt.Errorf("the server answered %s", resp.Status)
	}

	var n int64
	buf := make([]byte, 256<<10)
	// One byte more than promised is enough to notice a file that is too long.
	body := io.LimitReader(resp.Body, a.Size-have+1)
	for {
		read, err := body.Read(buf)
		if read > 0 {
			quiet.Reset(stallTimeout)
			if have+n+int64(read) > a.Size {
				return n, fmt.Errorf("the file is larger than the %d bytes GitHub lists", a.Size)
			}
			if _, err := f.Write(buf[:read]); err != nil {
				return n, err
			}
			n += int64(read)
			progress(int64(read))
		}
		if errors.Is(err, io.EOF) {
			return n, nil
		}
		if err != nil {
			return n, err
		}
	}
}
