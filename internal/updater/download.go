package updater

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// A server error is retried this often without any progress.
	maxTries = 4
	// From this share of the file on, fetching only the changed blocks is
	// not worth it.
	maxDeltaShare = 0.8
)

// Download fetches rel's package and returns its path. Only a file that
// matches the release's SHA-256 is ever returned. An AppImage is put together
// from the running one and the blocks that changed; if that does not work,
// the whole file is downloaded.
func (c *Client) Download(ctx context.Context, rel Release, progress func(done, total int64)) (string, error) {
	if rel.File.Name == "" || rel.File.URL == "" || rel.Sums.URL == "" {
		return "", ErrNoPackage
	}
	if rel.File.Size <= 0 || rel.File.Size > maxDownloadBytes {
		return "", fmt.Errorf("%w: size %d", ErrNoPackage, rel.File.Size)
	}
	if progress == nil {
		progress = func(int64, int64) {}
	}
	sums, err := c.checksums(ctx, rel)
	if err != nil {
		return "", err
	}
	want := sums[rel.File.Name]
	if want == "" {
		return "", fmt.Errorf("%w: %s is not listed", ErrChecksum, rel.File.Name)
	}
	if err := os.MkdirAll(c.Dir, 0o700); err != nil {
		return "", fmt.Errorf("updater: %w", err)
	}
	dest := filepath.Join(c.Dir, filepath.Base(rel.File.Name))
	if checkFile(dest, want) == nil {
		c.sum = want
		return dest, nil // downloaded earlier, not installed yet
	}
	c.clean()

	tmp, err := os.CreateTemp(c.Dir, "part-*")
	if err != nil {
		return "", fmt.Errorf("updater: %w", err)
	}
	defer os.Remove(tmp.Name()) // gone already after the rename
	defer tmp.Close()
	err = c.changedBlocks(ctx, rel, sums, tmp, want, progress)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		// Without a connection the whole file would not arrive either.
		if lost, ok := errors.AsType[lostError](err); ok {
			return "", lost.error
		}
		c.logf("updater: downloading the whole file: %v", err)
		if err := tmp.Truncate(0); err != nil {
			return "", fmt.Errorf("updater: %w", err)
		}
		f := &fetcher{c: c, url: rel.File.URL, total: rel.File.Size, progress: progress}
		if err := f.get(ctx, span{0, rel.File.Size}, tmp); err != nil {
			return "", err
		}
		if err := checkSum(tmp, want); err != nil {
			return "", err
		}
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("updater: %w", err)
	}
	if err := os.Rename(tmp.Name(), dest); err != nil {
		return "", fmt.Errorf("updater: %w", err)
	}
	c.sum = want
	return dest, nil
}

// checksums returns the SHA-256 (hex) of each file of rel.
func (c *Client) checksums(ctx context.Context, rel Release) (map[string]string, error) {
	raw, err := c.small(ctx, rel.Sums.URL, maxSumsBytes)
	if err != nil {
		return nil, err
	}
	if c.key != nil {
		if rel.Signature.URL == "" {
			return nil, fmt.Errorf("%w: no signature", ErrSignature)
		}
		sig, err := c.small(ctx, rel.Signature.URL, maxSumsBytes)
		if err != nil {
			return nil, err
		}
		if err := verify(c.key, rel, raw, sig); err != nil {
			return nil, err
		}
	}
	sums := map[string]string{}
	for sc := bufio.NewScanner(bytes.NewReader(raw)); sc.Scan(); {
		sum, name, ok := strings.Cut(sc.Text(), " ")
		if name = strings.TrimLeft(name, " *"); ok && name != "" && len(sum) == 2*sha256.Size {
			sums[name] = strings.ToLower(sum)
		}
	}
	return sums, nil
}

// changedBlocks builds rel's AppImage in tmp from the running one and the
// blocks it lacks.
func (c *Client) changedBlocks(ctx context.Context, rel Release, sums map[string]string, tmp *os.File, want string, progress func(done, total int64)) error {
	if c.Target.Method != AppImage || rel.Index.URL == "" {
		return errors.New("the release has no block list")
	}
	raw, err := c.small(ctx, rel.Index.URL, maxIndexBytes)
	if err != nil {
		return err
	}
	if sum := sha256.Sum256(raw); sums[rel.Index.Name] != hex.EncodeToString(sum[:]) {
		return fmt.Errorf("%w: %s", ErrChecksum, rel.Index.Name)
	}
	idx, err := parseIndex(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	if idx.length != rel.File.Size {
		return fmt.Errorf("%w: it describes another file", errBadIndex)
	}
	seed, err := os.Open(c.Target.Path)
	if err != nil {
		return err
	}
	defer seed.Close()
	fi, err := seed.Stat()
	if err != nil {
		return err
	}
	at, err := idx.matchSeed(ctx, seed, fi.Size())
	if err != nil {
		return err
	}
	parts := idx.missing(at)
	need := spanBytes(parts)
	c.logf("updater: %d of %d bytes changed, in %d parts", need, idx.length, len(parts))
	if float64(need) > maxDeltaShare*float64(idx.length) {
		return errors.New("almost everything changed")
	}
	if err := idx.copyKnown(tmp, seed, at); err != nil {
		return err
	}
	f := &fetcher{c: c, url: rel.File.URL, total: need, progress: progress}
	for _, p := range parts {
		if err := f.get(ctx, p, tmp); err != nil {
			if _, ok := errors.AsType[permanentError](err); !ok {
				return lostError{err}
			}
			return err
		}
	}
	return checkSum(tmp, want)
}

// copyKnown writes the blocks found in the seed to their places in dst.
func (x *blockIndex) copyKnown(dst *os.File, seed io.ReaderAt, at []int64) error {
	if err := dst.Truncate(x.length); err != nil {
		return err
	}
	bs := int64(x.blockSize)
	for i := 0; i < len(at); {
		if at[i] < 0 {
			i++
			continue
		}
		n := 1
		for i+n < len(at) && at[i+n] == at[i]+int64(n)*bs {
			n++
		}
		from := int64(i) * bs
		size := min(int64(n)*bs, x.length-from)
		// The seed's last block may be shorter: the rest is zeros, which
		// Truncate wrote already.
		if _, err := io.Copy(io.NewOffsetWriter(dst, from), io.NewSectionReader(seed, at[i], size)); err != nil {
			return err
		}
		i += n
	}
	return nil
}

// clean removes earlier downloads. The process that started this version may
// still need its startedPrefix file.
func (c *Client) clean() {
	old, _ := os.ReadDir(c.Dir)
	for _, e := range old {
		if !e.IsDir() && !strings.HasPrefix(e.Name(), startedPrefix) {
			_ = os.Remove(filepath.Join(c.Dir, e.Name()))
		}
	}
}

func sumOf(f io.ReadSeeker) (string, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// checkFile is checkSum for a path.
func checkFile(path, want string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("updater: %w", err)
	}
	defer f.Close()
	return checkSum(f, want)
}

func checkSum(f io.ReadSeeker, want string) error {
	got, err := sumOf(f)
	if err != nil {
		return fmt.Errorf("updater: %w", err)
	}
	if got != want {
		return fmt.Errorf("%w: got %s, want %s", ErrChecksum, got, want)
	}
	return nil
}

// fetcher downloads parts of one file and counts their bytes together.
type fetcher struct {
	c           *Client
	url         string
	direct      string // where url led to: saves a redirect per part
	done, total int64
	progress    func(done, total int64)
}

// permanentError is an answer that another try will not change.
type permanentError struct{ error }

func (e permanentError) Unwrap() error { return e.error }

// lostError is a connection that broke while the changed blocks arrived.
type lostError struct{ error }

func (e lostError) Unwrap() error { return e.error }

// get writes part s of the file to w. A broken connection continues where it
// stopped.
func (f *fetcher) get(ctx context.Context, s span, w io.WriterAt) error {
	whole := s.from == 0 && s.to == f.total
	for tries := 1; ; tries++ {
		n, err := f.try(ctx, s, whole, w)
		if s.from += n; s.from == s.to {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if _, ok := errors.AsType[permanentError](err); ok {
			return err
		}
		if n > 0 {
			tries = 1
		}
		if tries >= maxTries {
			return err
		}
		f.direct = "" // its address may have expired
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second << (tries - 1)):
		}
	}
}

// try makes one request for s and returns how many bytes of it arrived.
func (f *fetcher) try(ctx context.Context, s span, whole bool, w io.WriterAt) (n int64, err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// The server must answer and keep sending.
	watch := time.AfterFunc(f.c.idle, cancel)
	defer func() {
		if !watch.Stop() && err != nil {
			err = ErrStalled
		}
	}()

	url := f.url
	if f.direct != "" {
		url = f.direct
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, permanentError{fmt.Errorf("updater: %w", err)}
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", s.from, s.to-1))
	resp, err := f.c.http.Do(req)
	if err != nil {
		return 0, fmt.Errorf("updater: %w", err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusPartialContent:
		if !strings.HasPrefix(resp.Header.Get("Content-Range"), fmt.Sprintf("bytes %d-", s.from)) {
			return 0, permanentError{errors.New("updater: the server sent another part")}
		}
	case resp.StatusCode == http.StatusOK && whole && s.from == 0:
	case resp.StatusCode == http.StatusOK:
		return 0, permanentError{errors.New("updater: the server sends whole files only")}
	case resp.StatusCode < 500 && f.direct == "" && resp.StatusCode != http.StatusTooManyRequests:
		return 0, permanentError{fmt.Errorf("updater: the server answered %s", resp.Status)}
	default:
		return 0, fmt.Errorf("updater: the server answered %s", resp.Status)
	}
	f.direct = resp.Request.URL.String()

	body, buf := io.LimitReader(resp.Body, s.to-s.from), make([]byte, 64<<10)
	for {
		m, rerr := body.Read(buf)
		if m > 0 {
			watch.Reset(f.c.idle)
			if _, err := w.WriteAt(buf[:m], s.from+n); err != nil {
				return n, permanentError{fmt.Errorf("updater: %w", err)}
			}
			n += int64(m)
			f.done += int64(m)
			f.progress(f.done, f.total)
		}
		if rerr == io.EOF && s.from+n == s.to {
			return n, nil
		}
		if rerr != nil {
			return n, fmt.Errorf("updater: %w", rerr)
		}
	}
}
