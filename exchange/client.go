package exchange

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"faxcaelestis/catalog"
)

// DefaultMaxFileBytes bounds a pull when no explicit limit is supplied.
const DefaultMaxFileBytes int64 = 64 << 30

type Client struct {
	base      url.URL
	http      *http.Client
	statePeer string
}

// NewClient takes the HTTPS origin and a client configured to authenticate
// the intended peer. It reuses the transport and never follows redirects.
func NewClient(baseURL string, h *http.Client) (*Client, error) {
	u, err := url.Parse(baseURL)
	if err != nil || h == nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return nil, errors.New("a peer HTTPS origin and HTTP client are required")
	}
	client := &http.Client{Transport: h.Transport, Timeout: h.Timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &Client{base: *u, http: client, statePeer: "origin:" + u.Host}, nil
}

// NewPeerClient binds resumable state to the same persistent identity pinned
// by h. This allows reconnecting after an address change. Use this constructor
// for dynamic endpoints, including outbound offers.
func NewPeerClient(baseURL string, h *http.Client, peerID string) (*Client, error) {
	if peerID == "" || len(peerID) > 1024 || strings.ContainsRune(peerID, 0) {
		return nil, errors.New("invalid peer identity")
	}
	c, err := NewClient(baseURL, h)
	if err != nil {
		return nil, err
	}
	c.statePeer = "peer:" + peerID
	return c, nil
}

func (c *Client) request(ctx context.Context, endpoint, path string) (*http.Request, error) {
	if len(path) > 4096 {
		return nil, errors.New("virtual path too long")
	}
	u := c.base
	u.Path = "/v1/" + endpoint
	u.RawPath = ""
	u.RawQuery = url.Values{"path": []string{path}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err == nil {
		req.Header.Set("Accept-Encoding", "identity")
	}
	return req, err
}

// List enumerates immediate children. An empty path enumerates grants.
func (c *Client) List(ctx context.Context, path string) ([]catalog.Entry, error) {
	req, err := c.request(ctx, "list", path)
	if err != nil {
		return nil, err
	}
	resp, err := c.do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &StatusError{StatusCode: resp.StatusCode}
	}
	bounded := &io.LimitedReader{R: resp.Body, N: maxListingsBytes + 1}
	d := json.NewDecoder(bounded)
	t, err := d.Token()
	if err != nil {
		return nil, fmt.Errorf("reading listing: %w", err)
	}
	if t != json.Delim('[') {
		return nil, errors.New("invalid listing")
	}
	entries := make([]catalog.Entry, 0)
	seen := make(map[string]struct{})
	for d.More() {
		if len(entries) >= catalog.MaxEntries {
			return nil, errors.New("listing exceeds entry limit")
		}
		var item struct {
			Name        string
			Dir         *bool
			Size        *int64
			Unavailable bool
		}
		if err = d.Decode(&item); err != nil {
			return nil, fmt.Errorf("reading listing entry: %w", err)
		}
		if !catalog.ValidName(item.Name) || item.Dir == nil || item.Size == nil || *item.Size < 0 {
			return nil, errors.New("invalid listing entry")
		}
		e := catalog.Entry{Name: item.Name, Dir: *item.Dir, Size: *item.Size, Unavailable: item.Unavailable}
		if _, exists := seen[e.Name]; exists {
			return nil, errors.New("duplicate listing entry")
		}
		seen[e.Name] = struct{}{}
		entries = append(entries, e)
	}
	t, err = d.Token()
	if err != nil {
		return nil, fmt.Errorf("reading listing end: %w", err)
	}
	if t != json.Delim(']') || bounded.N == 0 {
		return nil, errors.New("invalid or oversized listing")
	}
	if err = d.Decode(new(json.RawMessage)); err != io.EOF || bounded.N == 0 {
		if err != nil && err != io.EOF {
			return nil, fmt.Errorf("reading listing end: %w", err)
		}
		return nil, errors.New("invalid or oversized listing")
	}
	return entries, nil
}

// Pull saves a verified file under a caller-selected name in a trusted local
// directory. A partial transfer can be resumed by repeating the same call.
func (c *Client) Pull(ctx context.Context, path, dest string, progress func(done, total int64)) error {
	return c.PullLimit(ctx, path, dest, DefaultMaxFileBytes, progress)
}

// PullLimit bounds both admitted partial data and the final size. The callback
// runs synchronously and reports staged bytes. Success is returned after commit.
func (c *Client) PullLimit(ctx context.Context, path, dest string, maxBytes int64, progress func(done, total int64)) error {
	return c.PullWithCandidate(ctx, path, dest, maxBytes, "", progress)
}

// PullWithCandidate can seed an empty receive stage from a previous local
// copy. The peer still authorizes the request and proves the staged bytes
// using the normal resume protocol before anything becomes visible.
func (c *Client) PullWithCandidate(ctx context.Context, path, dest string, maxBytes int64, candidate string, progress func(done, total int64)) error {
	return c.PullAs(ctx, path, dest, maxBytes, candidate, "", progress)
}

// PullAs optionally reuses the same peer's checkpoint under a previous local
// basename. It never opens that final file, nor replaces the new destination.
func (c *Client) PullAs(ctx context.Context, path, dest string, maxBytes int64, candidate, resumeName string, progress func(done, total int64)) error {
	if maxBytes < 0 {
		return errors.New("negative file size limit")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	stage, err := obtainStage(dest, c.statePeer, path, true, resumeName)
	if err != nil {
		return err
	}
	defer stage.close()
	st, err := stage.part.Stat()
	if err != nil {
		return err
	}
	offset := st.Size()
	if offset > maxBytes {
		return errors.New("partial exceeds file size limit")
	}
	prefix := ""
	if offset > 0 {
		prefix, err = fileDigest(ctx, stage.part, offset, make([]byte, min(int64(blockSize), offset)))
	} else if candidate != "" {
		offset, prefix, err = seedPrefix(ctx, stage.part, candidate, maxBytes)
	}
	if err != nil {
		return err
	}
	err = c.download(ctx, stage.part, path, offset, prefix, maxBytes, progress)
	if offset > 0 && errors.Is(err, errPrefixChanged) {
		err = c.download(ctx, stage.part, path, offset, "", maxBytes, progress)
	}
	if err != nil {
		return err
	}
	return stage.commit()
}

func seedPrefix(ctx context.Context, dest *os.File, candidate string, maxBytes int64) (int64, string, error) {
	before, err := os.Lstat(candidate)
	if err != nil || !before.Mode().IsRegular() || before.Size() == 0 || before.Size() > maxBytes {
		return 0, "", nil
	}
	f, err := os.Open(candidate)
	if err != nil {
		return 0, "", nil
	}
	defer f.Close()
	after, err := f.Stat()
	if err != nil || !os.SameFile(before, after) || !singleLink(f, after) {
		return 0, "", nil
	}
	h := sha256.New()
	n, err := io.CopyN(io.MultiWriter(dest, h), contextReader{ctx, f}, before.Size())
	if err != nil {
		if ctx.Err() != nil {
			return 0, "", ctx.Err()
		}
		// A transient or changing cached file is never required for a pull.
		return 0, "", dest.Truncate(0)
	}
	return n, hex.EncodeToString(h.Sum(nil)), nil
}

var errPrefixChanged = errors.New("source prefix changed")

// DiscardPartial releases the bytes retained for this exact source, virtual
// path and destination. It never touches the final destination. Leave the
// small owner marker and empty backing file in place to avoid an unlink race
// with another process opening the same stage immediately after unlocking.
func (c *Client) DiscardPartial(path, dest string) error {
	return discardPartial(c.statePeer, path, dest)
}

// DiscardPeerPartial releases saved data for the same key used by
// NewPeerClient. This local operation also works while the source is offline.
func DiscardPeerPartial(peerID, path, dest string) error {
	if peerID == "" || len(peerID) > 1024 || strings.ContainsRune(peerID, 0) {
		return errors.New("invalid peer identity")
	}
	return discardPartial("peer:"+peerID, path, dest)
}

func discardPartial(peer, path, dest string) error {
	stage, err := obtainStage(dest, peer, path, false, "")
	if errors.Is(err, errNoStage) {
		return nil
	}
	if err != nil {
		return err
	}
	defer stage.lock.Close()
	defer stage.part.Close()
	return stage.part.Truncate(0)
}

// ReceiveInto writes to an exclusively owned, empty, read/write regular file.
// The caller controls its lifetime and may publish it only after success.
// On error it can contain incomplete data. Pull is the resumable path API.
func (c *Client) ReceiveInto(ctx context.Context, path string, file *os.File, maxBytes int64) error {
	if file == nil || maxBytes < 0 {
		return errors.New("invalid staging file or size limit")
	}
	st, err := file.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() != 0 {
		return errors.New("staging file must be regular and empty")
	}
	return c.download(ctx, file, path, 0, "", maxBytes, nil)
}

func (c *Client) download(ctx context.Context, file *os.File, path string, stagedSize int64, prefix string, maxBytes int64, progress func(int64, int64)) error {
	var offset int64
	if prefix != "" {
		offset = stagedSize
	}
	resp, err := c.file(ctx, path, offset, prefix)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusConflict && offset > 0 {
		return errPrefixChanged
	}
	if resp.StatusCode != http.StatusOK {
		return &StatusError{StatusCode: resp.StatusCode}
	}
	total, err := strconv.ParseInt(resp.Header.Get(sizeHeader), 10, 64)
	if err != nil || total < offset || total > maxBytes || len(resp.Header.Values(sizeHeader)) != 1 ||
		len(resp.Header.Values(offsetHeader)) != 1 || resp.Header.Get(offsetHeader) != strconv.FormatInt(offset, 10) {
		return errors.New("peer returned invalid file size or offset")
	}
	if resp.Header.Get("Content-Encoding") != "" && !strings.EqualFold(resp.Header.Get("Content-Encoding"), "identity") {
		return errors.New("unexpected transfer encoding")
	}
	if stagedSize > 0 && offset == 0 {
		// Only discard an obsolete partial after the fresh response is admitted.
		if err = file.Truncate(0); err != nil {
			return err
		}
	}
	if _, err = file.Seek(offset, io.SeekStart); err != nil {
		return err
	}
	if progress != nil {
		progress(offset, total)
	}
	w := &progressWriter{file, offset, total, progress}
	remaining := total - offset
	buf := make([]byte, min(int64(blockSize), total))
	if remaining > 0 {
		n, err := io.CopyBuffer(w, io.LimitReader(contextReader{ctx, resp.Body}, remaining), buf)
		if err != nil {
			return err
		}
		if n != remaining {
			if result := resp.Trailer.Values(resultTrailer); len(result) == 1 && result[0] == "revoked" {
				return ErrRevoked
			}
			if n == 0 && offset > 0 && resp.Trailer.Get(resultTrailer) == "prefix-changed" {
				return errPrefixChanged
			}
			return io.ErrUnexpectedEOF
		}
	}
	// Reading to EOF also makes the final HTTP trailer available.
	var extra [1]byte
	if n, err := io.ReadFull(resp.Body, extra[:]); err != nil && err != io.EOF {
		return fmt.Errorf("reading file stream end: %w", err)
	} else if n != 0 || err != io.EOF {
		return errors.New("invalid end of file stream")
	}
	if results := resp.Trailer.Values(resultTrailer); len(results) != 0 {
		if len(results) == 1 && results[0] == "revoked" {
			return ErrRevoked
		}
		if len(results) == 1 && results[0] == "prefix-changed" && offset > 0 && remaining == 0 {
			return errPrefixChanged
		}
		return errors.New("invalid file result trailer")
	}
	expected := resp.Trailer.Get(digestTrailer)
	if len(resp.Trailer.Values(digestTrailer)) != 1 || len(expected) != sha256.Size*2 {
		return errors.New("missing source digest; retry to resume")
	}
	if err = file.Sync(); err != nil {
		return err
	}
	actual, err := fileDigest(ctx, file, total, buf)
	if err != nil {
		return err
	}
	if expected != actual {
		return errors.New("file digest mismatch; retry to resume")
	}
	fi, err := file.Stat()
	if err != nil {
		return err
	}
	if fi.Size() != total {
		return errors.New("staged size differs from source size")
	}
	return ctx.Err()
}

func (c *Client) file(ctx context.Context, path string, offset int64, prefix string) (*http.Response, error) {
	req, err := c.request(ctx, "file", path)
	if err != nil {
		return nil, err
	}
	req.Header.Set(offsetHeader, strconv.FormatInt(offset, 10))
	if prefix != "" {
		req.Header.Set(prefixHeader, prefix)
	}
	return c.do(req)
}

func fileDigest(ctx context.Context, f *os.File, size int64, buf []byte) (string, error) {
	h := sha256.New()
	if size > 0 {
		n, err := io.CopyBuffer(h, contextReader{ctx, io.NewSectionReader(f, 0, size)}, buf)
		if err != nil {
			return "", err
		}
		if n != size {
			return "", io.ErrUnexpectedEOF
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type progressWriter struct {
	w           io.Writer
	done, total int64
	update      func(int64, int64)
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	p.done += int64(n)
	if p.update != nil && n != 0 {
		p.update(p.done, p.total)
	}
	return n, err
}
