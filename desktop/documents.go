package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"faxcaelestis/catalog"
	"faxcaelestis/exchange"
)

// An Android document grant is identified by its persisted provider URI. Its
// public alias is independent of host paths and survives process restarts.
type documentRoot struct {
	Name    string `json:"name"`
	URI     string `json:"uri"`
	Dir     bool   `json:"dir"`
	ctx     context.Context
	cancel  context.CancelFunc
	handler http.Handler
}
type documentReply struct {
	Entry   catalog.Entry   `json:"entry"`
	Entries []catalog.Entry `json:"entries"`
	Error   string          `json:"error"`
}

var documentBridge func(context.Context, string, string, []string) (documentReply, *os.File, error)

func (a *App) loadDocuments(dir string) error {
	if documentBridge == nil {
		return nil
	}
	a.documentIndex = filepath.Join(dir, "document-grants.json")
	a.docs = make(map[string]*documentRoot)
	data, err := os.ReadFile(a.documentIndex)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var roots []documentRoot
	if err = json.Unmarshal(data, &roots); err != nil {
		return err
	}
	if len(roots) > catalog.MaxGrants {
		return catalog.ErrLimit
	}
	for i := range roots {
		r := &roots[i]
		if !catalog.ValidName(r.Name) || !validDocumentURI(r.URI) || a.docs[r.Name] != nil {
			return fs.ErrInvalid
		}
		a.mountDocument(r)
	}
	return nil
}
func validDocumentURI(value string) bool {
	u, e := url.Parse(value)
	return e == nil && u.Scheme == "content" && u.Host != "" && len(value) <= 8192
}
func (a *App) mountDocument(r *documentRoot) {
	r.ctx, r.cancel = context.WithCancel(a.ctx)
	r.handler = exchange.Handler(r)
	a.docs[r.Name] = r
}
func (a *App) saveDocuments() error {
	roots := make([]*documentRoot, 0, len(a.docs))
	for _, r := range a.docs {
		roots = append(roots, r)
	}
	data, e := json.Marshal(roots)
	if e != nil {
		return e
	}
	tmp := a.documentIndex + ".new"
	if e = os.WriteFile(tmp, data, 0600); e != nil {
		return e
	}
	return os.Rename(tmp, a.documentIndex)
}
func (a *App) registerDocument(name, uri string, dir bool) (string, error) {
	if a.docs == nil || !validDocumentURI(uri) {
		return "", fs.ErrInvalid
	}
	a.areaMu.Lock()
	defer a.areaMu.Unlock()
	for _, r := range a.docs {
		if r.URI == uri {
			return r.Name, nil
		}
	}
	n, e := a.uniqueName(name)
	if e != nil {
		return "", e
	}
	r := &documentRoot{Name: n, URI: uri, Dir: dir}
	a.mountDocument(r)
	if e = a.saveDocuments(); e != nil {
		delete(a.docs, n)
		r.cancel()
		return "", e
	}
	return n, nil
}
func (a *App) document(path string) *documentRoot {
	if a.documentIndex == "" {
		return nil
	}
	root, _, _ := strings.Cut(path, "/")
	a.areaMu.Lock()
	defer a.areaMu.Unlock()
	return a.docs[root]
}
func (r *documentRoot) operation(ctx context.Context) (context.Context, func()) {
	op, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(r.ctx, cancel)
	if r.ctx.Err() != nil {
		cancel()
	}
	return op, func() { stop(); cancel() }
}
func (r *documentRoot) request(ctx context.Context, op, path string) (documentReply, *os.File, error) {
	if ctx.Err() != nil {
		return documentReply{}, nil, ctx.Err()
	}
	if !validTransferPath(path) {
		return documentReply{}, nil, fs.ErrInvalid
	}
	root, rel, _ := strings.Cut(path, "/")
	if root != r.Name || rel != "" && !r.Dir {
		return documentReply{}, nil, fs.ErrNotExist
	}
	parts := []string{}
	if rel != "" {
		parts = strings.Split(rel, "/")
	}
	return documentBridge(ctx, op, r.URI, parts)
}
func (r *documentRoot) Open(ctx context.Context, path string) (*os.File, error) {
	_, f, e := r.request(ctx, "open", path)
	return f, e
}
func (r *documentRoot) List(ctx context.Context, path string) ([]catalog.Entry, error) {
	v, _, e := r.request(ctx, "list", path)
	if e != nil {
		return nil, e
	}
	if len(v.Entries) > catalog.MaxEntries {
		return nil, catalog.ErrLimit
	}
	seen := map[string]bool{}
	valid := v.Entries[:0]
	for i := range v.Entries {
		row := &v.Entries[i]
		if !catalog.ValidName(row.Name) {
			continue
		}
		if seen[row.Name] {
			return nil, fs.ErrInvalid
		}
		seen[row.Name] = true
		if row.Size < 0 {
			row.Size = 0
			if !row.Dir {
				row.Unavailable = true
			}
		}
		valid = append(valid, *row)
	}
	return valid, nil
}
func (r *documentRoot) rootEntry(ctx context.Context) catalog.Entry {
	v, _, e := r.request(ctx, "stat", r.Name)
	if e != nil || v.Entry.Dir != r.Dir {
		return catalog.Entry{Name: r.Name, Dir: r.Dir, Unavailable: true}
	}
	v.Entry.Name = r.Name
	if v.Entry.Size < 0 {
		v.Entry.Size = 0
		v.Entry.Unavailable = !r.Dir
	}
	return v.Entry
}
func documentRows(path string, entries []catalog.Entry) []resource {
	rows := make([]resource, 0, len(entries))
	for _, e := range entries {
		rows = append(rows, resource{ID: resourceID(path, e.Name), Name: e.Name, Kind: kind(e.Name, e.Dir), Modified: e.Modified, Size: e.Size, Available: !e.Unavailable})
	}
	return rows
}
