package exchange

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync"

	"faxcaelestis/catalog"
)

// Collection exposes selected roots from independent Sources through one
// handler. It holds up to catalog.MaxGrants mounts. Mount and Unmount do
// not take ownership of the Sources.
type Collection struct {
	mu     sync.RWMutex
	mounts map[string]*mount
}

type mount struct {
	name   string
	source Source
	ctx    context.Context
	cancel context.CancelFunc
}

func NewCollection() *Collection { return &Collection{} }

// Mount selects the source's identically named top-level grant. Other names
// in the source remain inaccessible. Case-equivalent names cannot coexist.
func (c *Collection) Mount(name string, source Source) error {
	if !catalog.ValidName(name) || source == nil || source == c {
		return fs.ErrInvalid
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for key := range c.mounts {
		if strings.EqualFold(key, name) {
			return fs.ErrExist
		}
	}
	if len(c.mounts) >= catalog.MaxGrants {
		return catalog.ErrLimit
	}
	if c.mounts == nil {
		c.mounts = make(map[string]*mount)
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.mounts[name] = &mount{name, source, ctx, cancel}
	return nil
}

// Unmount blocks new admission and cancels pending provider calls. Handles
// already returned to a reader stay valid until that reader closes them.
func (c *Collection) Unmount(name string) {
	c.mu.Lock()
	m := c.mounts[name]
	delete(c.mounts, name)
	c.mu.Unlock()
	if m != nil {
		m.cancel()
	}
}

func (c *Collection) lookup(path string) (*mount, error) {
	if len(path) > 4096 || strings.Count(path, "/") > 64 {
		return nil, fs.ErrInvalid
	}
	name, _, _ := strings.Cut(path, "/")
	for part := range strings.SplitSeq(path, "/") {
		if !catalog.ValidName(part) {
			return nil, fs.ErrInvalid
		}
	}
	c.mu.RLock()
	m := c.mounts[name]
	c.mu.RUnlock()
	if m == nil {
		return nil, fs.ErrNotExist
	}
	return m, nil
}

func (c *Collection) current(m *mount) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.mounts[m.name] == m
}

type collectionKey struct{ c *Collection }

// A context records visited collections so composed sources can be nested
// safely. The provider call observes both caller cancellation and unmount.
func (c *Collection) enter(ctx context.Context) (context.Context, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	key := collectionKey{c}
	if ctx.Value(key) != nil {
		return nil, errors.New("source collection cycle")
	}
	return context.WithValue(ctx, key, true), nil
}

func (m *mount) operation(ctx context.Context) (context.Context, func()) {
	op, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(m.ctx, cancel)
	return op, func() { stop(); cancel() }
}

func (c *Collection) Open(ctx context.Context, path string) (*os.File, error) {
	ctx, err := c.enter(ctx)
	if err != nil {
		return nil, err
	}
	m, err := c.lookup(path)
	if err != nil {
		return nil, err
	}
	op, done := m.operation(ctx)
	defer done()
	f, err := m.source.Open(op, path)
	switch {
	case ctx.Err() != nil:
		err = ctx.Err()
	case !c.current(m):
		err = fs.ErrNotExist
	case f == nil && err == nil:
		err = fs.ErrInvalid
	}
	if err != nil {
		if f != nil {
			f.Close()
		}
		return nil, err
	}
	return f, nil
}

func (c *Collection) List(ctx context.Context, path string) ([]catalog.Entry, error) {
	ctx, err := c.enter(ctx)
	if err != nil {
		return nil, err
	}
	if path != "" {
		m, err := c.lookup(path)
		if err != nil {
			return nil, err
		}
		return c.listMount(ctx, m, path)
	}
	c.mu.RLock()
	mounts := make([]*mount, 0, len(c.mounts))
	for _, m := range c.mounts {
		mounts = append(mounts, m)
	}
	c.mu.RUnlock()

	found := make(map[*mount]catalog.Entry, len(mounts))
	for _, m := range mounts {
		entries, err := c.listMount(ctx, m, "")
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) || errors.Is(err, fs.ErrClosed) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if e.Name == m.name {
				if _, duplicate := found[m]; duplicate || e.Size < 0 {
					return nil, fs.ErrInvalid
				}
				found[m] = e
			}
		}
	}
	// A mount may have been withdrawn while a different provider was busy.
	c.mu.RLock()
	entries := make([]catalog.Entry, 0, len(found))
	for m, e := range found {
		if c.mounts[m.name] == m {
			entries = append(entries, e)
		}
	}
	c.mu.RUnlock()
	slices.SortFunc(entries, func(a, b catalog.Entry) int { return strings.Compare(a.Name, b.Name) })
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return entries, nil
}

func (c *Collection) listMount(ctx context.Context, m *mount, path string) ([]catalog.Entry, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !c.current(m) {
		return nil, fs.ErrNotExist
	}
	op, done := m.operation(ctx)
	defer done()
	entries, err := m.source.List(op, path)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if !c.current(m) {
		return nil, fs.ErrNotExist
	}
	if len(entries) > catalog.MaxEntries {
		return nil, catalog.ErrLimit
	}
	return entries, err
}
