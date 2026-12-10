// Package catalog presents a peer's read-only grants as one virtual namespace.
package catalog

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"
)

const (
	MaxGrants = 256
	// MaxEntries bounds the work of listing a single directory, including
	// entries that will be hidden. Larger listings fail without partial results.
	MaxEntries = 4096
)

var (
	ErrLimit        = errors.New("catalog limit exceeded")
	ErrNotDirectory = errors.New("not a directory")
	ErrNotRegular   = errors.New("not a regular file")
	ErrUnavailable  = errors.New("filesystem operation failed")
)

type Entry struct {
	Name string `json:"name"`
	Dir  bool   `json:"dir"`
	Size int64  `json:"size"`
	// Unavailable entries are visible, but the provider cannot offer the
	// stable, seekable representation required by the file protocol.
	Unavailable bool  `json:"unavailable,omitempty"`
	Created     int64 `json:"created,omitempty"`
	Modified    int64 `json:"modified,omitempty"`
}

// A directory grant owns the directory handle. A single-file grant also pins
// the file identity so replacing the original name cannot change the grant.
type grant struct {
	root *os.Root
	file *os.File
	name string
	id   os.FileInfo
}

func (g *grant) close() error {
	var err error
	if g.file != nil {
		err = g.file.Close()
	}
	return errors.Join(err, g.root.Close())
}

type Catalog struct {
	mu      sync.RWMutex
	grants  map[string]*grant
	private []*grant
	closed  bool
}

func New() *Catalog { return &Catalog{grants: make(map[string]*grant)} }

// ValidName checks a single portable component of the virtual namespace.
func ValidName(name string) bool {
	if name == "" || len(name) > 255 || !utf8.ValidString(name) ||
		strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") ||
		strings.ContainsAny(name, "/\\:*\"?<>|") || reserved(name) {
		return false
	}
	for _, c := range name {
		if c < 32 || c == 127 {
			return false
		}
	}
	base, _, _ := strings.Cut(name, ".")
	base = strings.ToUpper(strings.TrimRight(base, " "))
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return false
	}
	if strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT") {
		switch base[3:] {
		case "0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "¹", "²", "³":
			return false
		}
	}
	return true
}

func reserved(name string) bool {
	stem, _, ok := strings.Cut(name, "-")
	return ok && strings.EqualFold(stem, ".faxcaelestis")
}

func reservedPath(path string) bool {
	for _, name := range strings.Split(filepath.ToSlash(path), "/") {
		if reserved(name) {
			return true
		}
	}
	return false
}

// Grant registers an explicit local path. The selected item itself must
// already exist and must be a directory or regular file.
func (c *Catalog) Grant(alias, path string) error {
	if !ValidName(alias) || path == "" {
		return fs.ErrInvalid
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if reservedPath(path) {
		return fs.ErrPermission
	}
	g, err := pinGrant(path)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.closed:
		err = fs.ErrClosed
	case g.id != nil && isPrivate(c.private, g.id):
		err = fs.ErrPermission
	case c.grants[alias] != nil:
		err = fs.ErrExist
	case len(c.grants) >= MaxGrants:
		err = ErrLimit
	default:
		c.grants[alias] = g
		return nil
	}
	g.close()
	return err
}

// Protect pins a local regular-file identity and excludes it from every grant
// of this catalog, including directory grants and other names of a hard link.
// A caller that rotates its secret must also protect the replacement.
func (c *Catalog) Protect(path string) error {
	if path == "" {
		return fs.ErrInvalid
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	g, err := pinGrant(path)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.closed:
		err = fs.ErrClosed
	case g.id == nil:
		err = ErrNotRegular
	case isPrivate(c.private, g.id):
		// Already protected under this or another name.
	case len(c.private) >= MaxGrants:
		err = ErrLimit
	default:
		c.private = append(c.private, g)
		return nil
	}
	g.close()
	return err
}

func isPrivate(private []*grant, fi os.FileInfo) bool {
	for _, p := range private {
		if os.SameFile(p.id, fi) {
			return true
		}
	}
	return false
}

func pinGrant(path string) (*grant, error) {
	parent, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	if filepath.Dir(path) == path { // explicitly selected a filesystem root
		return &grant{root: parent}, nil
	}
	name := filepath.Base(path)
	selected, err := parent.Lstat(name)
	if err != nil {
		parent.Close()
		return nil, err
	}
	g := &grant{}
	var opened os.FileInfo
	if selected.IsDir() {
		g.root, err = parent.OpenRoot(name)
		parent.Close()
		if err == nil {
			opened, err = g.root.Stat(".")
		}
	} else {
		g.root = parent
		g.name = name
		g.file, opened, err = openRegular(parent, name)
		g.id = opened
	}
	if err == nil && !os.SameFile(selected, opened) {
		err = fs.ErrNotExist
	}
	if err != nil {
		if g.root != nil {
			g.close()
		}
		return nil, err
	}
	return g, nil
}

// Revoke prevents new requests from opening this alias. An already-opened
// reader keeps its handle until the owner closes it.
func (c *Catalog) Revoke(alias string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if g := c.grants[alias]; g != nil {
		delete(c.grants, alias)
		g.close()
	}
}

func (c *Catalog) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	var err error
	for alias, g := range c.grants {
		err = errors.Join(err, g.close())
		delete(c.grants, alias)
	}
	for _, p := range c.private {
		err = errors.Join(err, p.close())
	}
	c.private = nil
	c.closed = true
	return err
}

// lookup requires a held read lock.
func (c *Catalog) lookup(path string) (*grant, []string, error) {
	if c.closed {
		return nil, nil, fs.ErrClosed
	}
	if len(path) > 4096 || strings.Count(path, "/") > 64 {
		return nil, nil, fs.ErrInvalid
	}
	parts := strings.Split(path, "/")
	for _, part := range parts {
		if !ValidName(part) {
			return nil, nil, fs.ErrInvalid
		}
	}
	g := c.grants[parts[0]]
	if g == nil || (g.file != nil && len(parts) > 1) {
		return nil, nil, fs.ErrNotExist
	}
	return g, parts[1:], nil
}

// descend returns an owned handle. Each step stays beneath its parent, even
// when a local process renames an entry between Lstat and OpenRoot.
func descend(ctx context.Context, base *os.Root, parts []string) (*os.Root, error) {
	dir, err := base.OpenRoot(".")
	if err != nil {
		return nil, remoteError(err)
	}
	for _, name := range parts {
		if err = ctx.Err(); err != nil {
			break
		}
		fi, statErr := dir.Lstat(name)
		if statErr != nil {
			err = remoteError(statErr)
			break
		}
		if !fi.IsDir() {
			err = ErrNotDirectory
			break
		}
		next, openErr := openSelectedDirectory(dir, name, fi)
		if openErr != nil {
			err = remoteError(openErr)
			break
		}
		dir.Close()
		dir = next
	}
	if err != nil {
		dir.Close()
		return nil, err
	}
	return dir, nil
}

// Verify the handle against the selected directory entry. A rename between
// metadata lookup and open must not change which subtree we enter.
func openSelectedDirectory(parent *os.Root, name string, selected os.FileInfo) (*os.Root, error) {
	dir, err := parent.OpenRoot(name)
	if err != nil {
		return nil, remoteError(err)
	}
	actual, err := dir.Stat(".")
	if err != nil {
		dir.Close()
		return nil, remoteError(err)
	}
	if !os.SameFile(selected, actual) {
		dir.Close()
		return nil, fs.ErrNotExist
	}
	return dir, nil
}

// The precheck avoids opening special files in a stable namespace. On Linux
// the open is also nonblocking if a FIFO replaces the entry during the call.
// The type check on the actual handle is authoritative.
func openRegular(dir *os.Root, name string) (*os.File, os.FileInfo, error) {
	fi, err := dir.Lstat(name)
	if err != nil {
		return nil, nil, remoteError(err)
	}
	if !fi.Mode().IsRegular() {
		return nil, nil, ErrNotRegular
	}
	return openSelectedFile(dir, name, fi)
}

func openSelectedFile(dir *os.Root, name string, selected os.FileInfo) (*os.File, os.FileInfo, error) {
	f, err := dir.OpenFile(name, os.O_RDONLY|readFlags, 0)
	if err != nil {
		return nil, nil, remoteError(err)
	}
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		f.Close()
		if err != nil {
			return nil, nil, remoteError(err)
		}
		return nil, nil, ErrNotRegular
	}
	if !os.SameFile(selected, fi) {
		f.Close()
		return nil, nil, fs.ErrNotExist
	}
	return f, fi, nil
}

// Open returns an independent read handle at offset zero. Callers must close it.
func (c *Catalog) Open(ctx context.Context, path string) (*os.File, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	g, parts, err := c.lookup(path)
	if err != nil {
		return nil, err
	}
	if g.file != nil {
		f, fi, err := openRegular(g.root, g.name)
		if err != nil {
			return nil, err
		}
		if !os.SameFile(g.id, fi) {
			f.Close()
			return nil, fs.ErrNotExist
		}
		return c.admit(f, fi)
	}
	if len(parts) == 0 {
		return nil, ErrNotRegular
	}
	dir := g.root // the read lock pins it until the file handle has been admitted
	if len(parts) > 1 {
		dir, err = descend(ctx, g.root, parts[:len(parts)-1])
		if err != nil {
			return nil, err
		}
		defer dir.Close()
	}
	f, fi, err := openRegular(dir, parts[len(parts)-1])
	if err != nil {
		return nil, err
	}
	return c.admit(f, fi)
}

// admit requires the read lock, making a concurrent protection decision and
// admission of the already-opened regular-file handle atomic.
func (c *Catalog) admit(f *os.File, fi os.FileInfo) (*os.File, error) {
	if isPrivate(c.private, fi) {
		f.Close()
		return nil, fs.ErrNotExist
	}
	if err := visibleHandle(f); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// List returns sorted, immediate children. An empty path lists the grant
// aliases. Directory contents are live; the result is not a filesystem snapshot.
func (c *Catalog) List(ctx context.Context, path string) ([]Entry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.RLock()
	if path == "" {
		defer c.mu.RUnlock()
		if c.closed {
			return nil, fs.ErrClosed
		}
		entries := make([]Entry, 0, len(c.grants))
		for alias, g := range c.grants {
			if g.file == nil {
				entries = append(entries, Entry{Name: alias, Dir: true})
				continue
			}
			if isPrivate(c.private, g.id) {
				continue
			}
			fi, err := g.file.Stat()
			if err != nil {
				return nil, remoteError(err)
			}
			entries = append(entries, Entry{Name: alias, Size: fi.Size()})
		}
		return sorted(entries), nil
	}
	dir, err := c.directory(ctx, path)
	// Existing entries are immutable. Protect/Close cannot invalidate the
	// captured file identity metadata, even after the pin handle is closed.
	private := c.private
	c.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	f, err := dir.Open(".")
	if err != nil {
		return nil, remoteError(err)
	}
	defer f.Close()
	if err := visibleHandle(f); err != nil {
		return nil, err
	}
	entries := make([]Entry, 0)
	scanned := 0
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		names, err := f.Readdirnames(128)
		scanned += len(names)
		if scanned > MaxEntries {
			return nil, ErrLimit
		}
		for _, name := range names {
			if !ValidName(name) {
				continue
			}
			fi, statErr := dir.Lstat(name)
			if errors.Is(statErr, fs.ErrNotExist) {
				continue // deleted during enumeration
			}
			if statErr != nil {
				return nil, remoteError(statErr)
			}
			if fi.IsDir() {
				entries = append(entries, Entry{Name: name, Dir: true})
			} else if fi.Mode().IsRegular() && !isPrivate(private, fi) {
				entries = append(entries, Entry{Name: name, Size: fi.Size()})
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, remoteError(err)
		}
	}
	return sorted(entries), nil
}

func (c *Catalog) directory(ctx context.Context, path string) (*os.Root, error) {
	g, parts, err := c.lookup(path)
	if err != nil {
		return nil, err
	}
	if g.file != nil {
		return nil, ErrNotDirectory
	}
	return descend(ctx, g.root, parts)
}

func sorted(entries []Entry) []Entry {
	slices.SortFunc(entries, func(a, b Entry) int { return strings.Compare(a.Name, b.Name) })
	return entries
}

// Raw filesystem errors may contain absolute local paths.
func remoteError(err error) error {
	for _, code := range []error{fs.ErrNotExist, fs.ErrPermission, fs.ErrInvalid, fs.ErrClosed} {
		if errors.Is(err, code) {
			return code
		}
	}
	return ErrUnavailable
}
