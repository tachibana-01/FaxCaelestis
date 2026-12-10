package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// Position is a local-only registration. Paths are never sent to peers.
type Position struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	Directory bool   `json:"directory"`
}

// Positions owns the durable, location-based RA for one running application.
// The state directory must be trusted, private application storage. Additional
// private roots (e.g. a separate identity directory) are excluded from all reads.
type Positions struct {
	mu       sync.Mutex
	state    string
	private  []privatePosition
	root     *privatePosition
	entries  map[string]Position
	reads    map[*os.File]*positionRead
	lock     *os.File
	revision uint64
}

type privatePosition struct {
	path string
	id   os.FileInfo
}

type positionRead struct {
	path   string
	id     os.FileInfo
	cancel context.CancelCauseFunc
}

const positionIndex = "ra-positions-v1.json"

var errPrivateFile = fmt.Errorf("ineligible shared file: %w", fs.ErrPermission)

// OpenRootedPositions restricts registrations to one trusted application-owned
// directory. The catalog checks its identity on every resolution. This avoids
// requiring read access to the directory's ancestors on sandboxed platforms.
func OpenRootedPositions(privateDir, root string) (*Positions, error) {
	if !validPosition(root) {
		return nil, fs.ErrInvalid
	}
	info, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || positionLink(info) {
		return nil, fs.ErrInvalid
	}
	p, err := OpenPositions(privateDir)
	if err != nil {
		return nil, err
	}
	p.root = &privatePosition{root, info}
	return p, nil
}

func OpenPositions(privateDir string, extraPrivateDirs ...string) (*Positions, error) {
	if privateDir == "" {
		return nil, fs.ErrInvalid
	}
	dir, err := filepath.Abs(privateDir)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	p := &Positions{state: filepath.Join(dir, positionIndex), entries: make(map[string]Position), reads: make(map[*os.File]*positionRead)}
	for _, path := range append([]string{dir}, extraPrivateDirs...) {
		fi, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		if !fi.IsDir() || positionLink(fi) {
			return nil, fs.ErrInvalid
		}
		absolute, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		p.private = append(p.private, privatePosition{absolute, fi})
	}
	lock, err := os.OpenFile(filepath.Join(dir, "ra-positions.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = lockPositions(lock); err != nil {
		lock.Close()
		return nil, err
	}
	p.lock = lock
	state, err := os.Open(p.state)
	if errors.Is(err, fs.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		p.Close()
		return nil, err
	}
	defer state.Close()
	const limit = 2 << 20
	data, err := io.ReadAll(io.LimitReader(state, limit+1))
	var rows []Position
	if err != nil || len(data) > limit || json.Unmarshal(data, &rows) != nil || rows == nil || len(rows) > MaxGrants {
		p.Close()
		return nil, fs.ErrInvalid
	}
	for _, row := range rows {
		if !ValidName(row.Name) || !validPosition(row.Path) || p.hasName(row.Name) {
			p.Close()
			return nil, fs.ErrInvalid
		}
		p.entries[row.Name] = row
	}
	return p, nil
}

func validPosition(path string) bool {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || reservedPath(path) {
		return false
	}
	volume := filepath.VolumeName(path)
	// Only normal drive/UNC paths are eligible on Windows. Disallow device
	// namespaces and alternate data streams in the local selection as well.
	return !strings.HasPrefix(volume, `\\?\`) && !strings.HasPrefix(volume, `\\.\`) && (volume == "" || !strings.Contains(path[len(volume):], ":"))
}

func (p *Positions) hasName(name string) bool {
	for entry := range p.entries {
		if strings.EqualFold(entry, name) {
			return true
		}
	}
	return false
}

func (p *Positions) snapshot() []Position {
	rows := make([]Position, 0, len(p.entries))
	for _, row := range p.entries {
		rows = append(rows, row)
	}
	slices.SortFunc(rows, func(a, b Position) int { return strings.Compare(a.Name, b.Name) })
	return rows
}

// Registrations is local administration data; do not send its paths to peers.
func (p *Positions) Registrations() []Position {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.snapshot()
}

func (p *Positions) save() error {
	tmp, err := os.CreateTemp(filepath.Dir(p.state), ".faxcaelestis-ra-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	err = json.NewEncoder(tmp).Encode(p.snapshot())
	if err == nil {
		err = tmp.Sync()
	}
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p.state)
}

// Register checks the selected location now, but does not keep its file handle.
func (p *Positions) Register(name, path string) error {
	if !ValidName(name) || path == "" {
		return fs.ErrInvalid
	}
	path, err := filepath.Abs(path)
	if err != nil || !validPosition(path) {
		return fs.ErrInvalid
	}
	path, err = positionSpelling(path)
	if err != nil {
		return remoteError(err)
	}
	if !validPosition(path) {
		return fs.ErrInvalid
	}
	item, err := p.resolve(context.Background(), path)
	if err != nil {
		return err
	}
	defer item.close()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.lock == nil {
		return fs.ErrClosed
	}
	if p.hasName(name) {
		return fs.ErrExist
	}
	if len(p.entries) >= MaxGrants {
		return ErrLimit
	}
	p.entries[name] = Position{Name: name, Path: path, Directory: item.dir != nil}
	if err = p.save(); err != nil {
		delete(p.entries, name)
	} else {
		p.revision++
	}
	return err
}

// Remove commits the registration change before canceling reads which have
// actually lost their last cover. The disk operation never touches the source.
func (p *Positions) Remove(name string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.lock == nil {
		return fs.ErrClosed
	}
	row, ok := p.entries[name]
	if !ok {
		return fs.ErrNotExist
	}
	delete(p.entries, name)
	if err := p.save(); err != nil {
		p.entries[name] = row
		return err
	}
	p.revision++
	for _, read := range p.reads {
		if !covers(row, read.path) {
			continue
		}
		if !p.stillCovered(read) {
			read.cancel(fs.ErrPermission)
		}
	}
	return nil
}

func covers(row Position, path string) bool {
	rel, err := filepath.Rel(row.Path, path)
	return err == nil && (rel == "." || row.Directory && filepath.IsLocal(rel))
}

// On a membership change, verify the remaining registration actually resolves
// to the already-open file. A same-name replacement cannot authorize old bytes.
func (p *Positions) stillCovered(read *positionRead) bool {
	for _, row := range p.entries {
		if !covers(row, read.path) {
			continue
		}
		rel, _ := filepath.Rel(row.Path, read.path)
		if rel == "." && row.Directory {
			continue
		}
		item, err := p.resolve(context.Background(), filepath.Join(row.Path, rel))
		if err != nil {
			continue
		}
		same := item.file != nil && os.SameFile(read.id, item.id)
		item.close()
		if same {
			return true
		}
	}
	return false
}

func (p *Positions) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.lock == nil {
		return nil
	}
	for _, r := range p.reads {
		r.cancel(fs.ErrClosed)
	}
	err := p.lock.Close()
	p.lock = nil
	return err
}

type positionItem struct {
	dir  *os.Root
	file *os.File
	id   os.FileInfo
}

func (i positionItem) close() {
	if i.dir != nil {
		i.dir.Close()
	} else {
		i.file.Close()
	}
}

func (p *Positions) privateDir(path string, info os.FileInfo) bool {
	for _, secret := range p.private {
		rel, err := filepath.Rel(secret.path, path)
		if err == nil && rel == "." || os.SameFile(secret.id, info) {
			return true
		}
	}
	return false
}

// Walk from the volume root. Opening an absolute parent directly would follow
// a parent that has become a junction or a symlink since registration.
func (p *Positions) resolve(ctx context.Context, path string) (positionItem, error) {
	volume := filepath.VolumeName(path)
	base := volume + string(filepath.Separator)
	rest := strings.TrimLeft(path[len(volume):], string(filepath.Separator))
	if p.root != nil {
		base = p.root.path
		rel, err := filepath.Rel(base, path)
		if err != nil || !filepath.IsLocal(rel) {
			return positionItem{}, fs.ErrPermission
		}
		rest = rel
		if rest == "." {
			rest = ""
		}
	}
	dir, err := os.OpenRoot(base)
	if err != nil {
		return positionItem{}, remoteError(err)
	}
	keep := false
	defer func() {
		if !keep {
			dir.Close()
		}
	}()
	info, err := dir.Stat(".")
	if err != nil {
		return positionItem{}, remoteError(err)
	}
	if p.privateDir(base, info) || (p.root != nil && !os.SameFile(p.root.id, info)) {
		return positionItem{}, fs.ErrPermission
	}
	walked := base
	if rest != "" {
		parts := strings.Split(rest, string(filepath.Separator))
		for index, name := range parts {
			if err := ctx.Err(); err != nil {
				return positionItem{}, err
			}
			if reserved(name) {
				return positionItem{}, fs.ErrPermission
			}
			walked = filepath.Join(walked, name)
			info, err = dir.Lstat(name)
			if err != nil {
				return positionItem{}, remoteError(err)
			}
			if positionLink(info) {
				return positionItem{}, fs.ErrPermission
			}
			if info.IsDir() {
				if p.privateDir(walked, info) {
					return positionItem{}, fs.ErrPermission
				}
				next, err := openSelectedDirectory(dir, name, info)
				if err != nil {
					return positionItem{}, err
				}
				dir.Close()
				dir = next
			} else {
				if index != len(parts)-1 || !info.Mode().IsRegular() {
					return positionItem{}, fs.ErrNotExist
				}
				f, fi, err := positionFile(dir, name, info)
				if err != nil {
					return positionItem{}, err
				}
				return positionItem{file: f, id: fi}, nil
			}
		}
	}
	f, err := dir.Open(".")
	if err != nil {
		return positionItem{}, remoteError(err)
	}
	err = visibleHandle(f)
	f.Close()
	if err != nil {
		return positionItem{}, err
	}
	keep = true
	return positionItem{dir: dir, id: info}, nil
}

func positionFile(parent *os.Root, name string, selected os.FileInfo) (*os.File, os.FileInfo, error) {
	f, fi, err := openSelectedFile(parent, name, selected)
	if err != nil {
		return nil, nil, err
	}
	// An arbitrary link can reference a private file or a resume store outside
	// this registration. Fail closed for multiply-linked files in this source.
	if !positionSingleLink(f, fi) {
		f.Close()
		return nil, nil, errPrivateFile
	}
	if err = visibleHandle(f); err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, fi, nil
}

func (p *Positions) lookup(path string) (Position, string, error) {
	if len(path) > 4096 || strings.Count(path, "/") > 64 {
		return Position{}, "", fs.ErrInvalid
	}
	parts := strings.Split(path, "/")
	for _, part := range parts {
		if !ValidName(part) {
			return Position{}, "", fs.ErrInvalid
		}
	}
	row, ok := p.entries[parts[0]]
	if !ok || len(parts) > 1 && !row.Directory {
		return Position{}, "", fs.ErrNotExist
	}
	return row, filepath.Join(append([]string{row.Path}, parts[1:]...)...), nil
}

// OpenRead gives the caller an owned file and a revocable operation context.
// Release closes the file and retires the read. Check the context at the point
// of sending the final integrity proof, including for empty files.
func (p *Positions) OpenRead(ctx context.Context, path string) (*os.File, context.Context, func(), error) {
	p.mu.Lock()
	if p.lock == nil {
		p.mu.Unlock()
		return nil, nil, nil, fs.ErrClosed
	}
	row, local, err := p.lookup(path)
	version := p.revision
	p.mu.Unlock()
	if err != nil {
		return nil, nil, nil, err
	}
	if row.Directory && local == row.Path {
		return nil, nil, nil, ErrNotRegular
	}
	local, err = positionSpelling(local)
	if err != nil {
		return nil, nil, nil, remoteError(err)
	}
	item, err := p.resolve(ctx, local)
	if err != nil {
		return nil, nil, nil, err
	}
	if item.file == nil {
		item.close()
		return nil, nil, nil, ErrNotRegular
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.lock == nil || p.entries[row.Name] != row {
		item.close()
		return nil, nil, nil, fs.ErrNotExist
	}
	op, cancel := context.WithCancelCause(ctx)
	read := &positionRead{local, item.id, cancel}
	if version != p.revision && !p.stillCovered(read) {
		cancel(fs.ErrPermission)
		item.close()
		return nil, nil, nil, fs.ErrNotExist
	}
	p.reads[item.file] = read
	release := func() {
		p.mu.Lock()
		delete(p.reads, item.file)
		p.mu.Unlock()
		cancel(nil)
		item.close()
	}
	return item.file, op, release, nil
}

// ConfirmRead revalidates the selected position once before publishing the
// digest. This detects moves/replacements made by applications other than
// FaxCaelestis, without watching the filesystem or polling on every block.
func (p *Positions) ConfirmRead(file *os.File) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	read := p.reads[file]
	if read == nil || p.lock == nil {
		return fs.ErrClosed
	}
	if !p.stillCovered(read) {
		read.cancel(fs.ErrPermission)
		return fs.ErrPermission
	}
	return nil
}

func (p *Positions) List(ctx context.Context, path string) ([]Entry, error) {
	return p.list(ctx, path, false, nil)
}

// ListMetadata uses the same authorized handles as List. Times are Unix milliseconds.
func (p *Positions) ListMetadata(ctx context.Context, path string) ([]Entry, error) {
	return p.list(ctx, path, true, nil)
}

// ListMatching returns child directories for traversal and files matching the
// name predicate. Only matching files need to be opened for visibility checks.
func (p *Positions) ListMatching(ctx context.Context, path string, match func(string) bool) ([]Entry, error) {
	return p.list(ctx, path, false, match)
}

func stamp(e Entry, info os.FileInfo, metadata bool) Entry {
	if metadata && info != nil {
		e.Modified = info.ModTime().UnixMilli()
		e.Created = creationTime(info)
	}
	return e
}

func (p *Positions) list(ctx context.Context, path string, metadata bool, match func(string) bool) ([]Entry, error) {
	p.mu.Lock()
	if p.lock == nil {
		p.mu.Unlock()
		return nil, fs.ErrClosed
	}
	if path == "" {
		registered := p.snapshot()
		p.mu.Unlock()
		rows := make([]Entry, 0, len(registered))
		for _, row := range registered {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			entry := Entry{Name: row.Name, Dir: row.Directory, Unavailable: true}
			item, err := p.resolve(ctx, row.Path)
			if err == nil {
				if (item.dir != nil) == row.Directory {
					entry.Unavailable = false
					entry = stamp(entry, item.id, metadata)
					if item.file != nil {
						entry.Size = item.id.Size()
					}
				}
				item.close()
			}
			rows = append(rows, entry)
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.lock == nil {
			return nil, fs.ErrClosed
		}
		visible := rows[:0]
		for i, entry := range rows {
			if p.entries[entry.Name] == registered[i] && (match == nil || entry.Dir || match(entry.Name)) {
				visible = append(visible, entry)
			}
		}
		return visible, ctx.Err()
	}
	row, local, err := p.lookup(path)
	if err != nil {
		p.mu.Unlock()
		return nil, err
	}
	if !row.Directory {
		p.mu.Unlock()
		return nil, ErrNotDirectory
	}
	p.mu.Unlock()
	item, err := p.resolve(ctx, local)
	if err != nil {
		return nil, err
	}
	defer item.close()
	if item.dir == nil {
		return nil, ErrNotDirectory
	}
	rows, err := p.listDir(ctx, item.dir, local, metadata, match)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.lock == nil || p.entries[row.Name] != row {
		return nil, fs.ErrNotExist
	}
	return rows, ctx.Err()
}

func (p *Positions) listDir(ctx context.Context, dir *os.Root, local string, metadata bool, match func(string) bool) ([]Entry, error) {
	f, err := dir.Open(".")
	if err != nil {
		return nil, remoteError(err)
	}
	defer f.Close()
	rows := make([]Entry, 0)
	for count := 0; ; {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		names, readErr := f.Readdirnames(128)
		count += len(names)
		if count > MaxEntries {
			return nil, ErrLimit
		}
		for _, name := range names {
			if !ValidName(name) {
				continue
			}
			fi, err := dir.Lstat(name)
			if err != nil {
				if !errors.Is(err, fs.ErrNotExist) {
					rows = append(rows, Entry{Name: name, Unavailable: true})
				}
				continue
			}
			if positionLink(fi) {
				continue
			}
			if fi.IsDir() && !p.privateDir(filepath.Join(local, name), fi) {
				rows = append(rows, stamp(Entry{Name: name, Dir: true}, fi, metadata))
			} else if fi.Mode().IsRegular() && (match == nil || match(name)) {
				file, actual, err := positionFile(dir, name, fi)
				if err == nil {
					rows = append(rows, stamp(Entry{Name: name, Size: actual.Size()}, actual, metadata))
					file.Close()
				} else if !errors.Is(err, errPrivateFile) && !errors.Is(err, fs.ErrNotExist) {
					rows = append(rows, Entry{Name: name, Unavailable: true})
				}
			}
		}
		if readErr == io.EOF {
			return sorted(rows), nil
		}
		if readErr != nil {
			return nil, remoteError(readErr)
		}
	}
}
