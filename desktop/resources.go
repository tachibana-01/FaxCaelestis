package desktop

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image/png"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"faxcaelestis/catalog"
	"faxcaelestis/exchange"
)

type resource struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Size       int64  `json:"size"`
	Created    int64  `json:"created,omitempty"`
	Modified   int64  `json:"modified,omitempty"`
	Available  bool   `json:"available"`
	Temporary  bool   `json:"temporary"`
	SourcePath string `json:"sourcePath,omitempty"`
}

func resourceID(dir, name string) string {
	if dir == "" {
		return name
	}
	return dir + "/" + name
}

func (a *App) listResources(ctx context.Context, peer, dir string) ([]resource, error) {
	if peer == "local" {
		return a.rows(ctx, dir, true)
	}
	var rows []resource
	if err := a.fetch(ctx, peer, "list", dir, false, &rows); err != nil {
		return nil, err
	}
	// Do not trust a remote host to select local targets or inject absolute paths.
	if len(rows) > catalog.MaxEntries {
		return nil, catalog.ErrLimit
	}
	seen := make(map[string]bool, len(rows))
	for i := range rows {
		r := &rows[i]
		if !catalog.ValidName(r.Name) || r.ID != resourceID(dir, r.Name) || seen[r.Name] || r.Size < 0 {
			return nil, fs.ErrInvalid
		}
		seen[r.Name] = true
		r.SourcePath = ""
		switch r.Kind {
		case "file", "folder", "image", "video", "text", "code", "zip":
		default:
			r.Kind = "file"
		}
	}
	return rows, nil
}

func kind(name string, dir bool) string {
	if dir {
		return "folder"
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".jpg", ".jpeg", ".png", ".gif", ".bmp", ".webp", ".tif", ".tiff", ".heic", ".heif", ".avif":
		return "image"
	case ".mov", ".mkv", ".mp4", ".avi", ".webm", ".m4v", ".wmv", ".asf", ".mpg", ".mpeg", ".m2v", ".mts", ".m2ts", ".3gp", ".3g2", ".flv", ".ogv":
		return "video"
	case ".txt", ".md", ".csv", ".log", ".ini", ".toml", ".yaml", ".yml", ".rst", ".srt":
		return "text"
	case ".js", ".ts", ".jsx", ".tsx", ".json", ".xml", ".css", ".html", ".c", ".h", ".cpp", ".cs", ".py", ".go", ".rs", ".java", ".kt", ".sql", ".ps1", ".sh", ".rb", ".php", ".bat", ".cmd", ".vue", ".scss", ".swift":
		return "code"
	case ".zip", ".rar", ".7z", ".gz", ".tar":
		return "zip"
	}
	return "file"
}

func (a *App) rows(ctx context.Context, path string, local bool) ([]resource, error) {
	if path != "" {
		if doc := a.document(path); doc != nil {
			op, done := doc.operation(ctx)
			defer done()
			entries, err := doc.List(op, path)
			if op.Err() != nil {
				return nil, op.Err()
			}
			return documentRows(path, entries), err
		}
	}
	if path != "" {
		return a.storedRows(ctx, path, local)
	}
	a.areaMu.Lock()
	rows, err := a.storedRows(ctx, path, local)
	roots := make([]*documentRoot, 0, len(a.docs))
	for _, r := range a.docs {
		roots = append(roots, r)
	}
	a.areaMu.Unlock()
	if err != nil {
		return nil, err
	}
	// A cloud document provider may block. Its latency must not delay withdrawal
	// of other grants, policy changes or the publication of temporary resources.
	// Keep the same order across refreshes so a map iteration does not make an
	// unchanged Android directory look different to the Windows renderer.
	slices.SortFunc(roots, func(a, b *documentRoot) int { return strings.Compare(a.Name, b.Name) })
	entries := make([]catalog.Entry, 0, len(roots))
	for _, r := range roots {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		op, done := r.operation(ctx)
		entries = append(entries, r.rootEntry(op))
		done()
	}
	for i, r := range roots {
		if r.ctx.Err() == nil {
			rows = append(rows, documentRows("", entries[i:i+1])...)
		}
	}
	return rows, ctx.Err()
}

// The caller holds areaMu when reading root-level temporary metadata.
func (a *App) storedRows(ctx context.Context, path string, local bool) ([]resource, error) {
	// The durable provider authorizes the path before local path metadata is joined.
	rows, err := a.local.ListMetadata(ctx, path)
	if err != nil {
		return nil, err
	}
	destinations := map[string]string{}
	if local {
		for _, reg := range a.local.Registrations() {
			destinations[reg.Name] = reg.Path
		}
	}
	result := make([]resource, 0, len(rows))
	for _, row := range rows {
		id := resourceID(path, row.Name)
		v := resource{ID: id, Name: row.Name, Kind: kind(row.Name, row.Dir), Created: row.Created, Modified: row.Modified, Size: row.Size, Available: !row.Unavailable}
		if local {
			root, rel, _ := strings.Cut(id, "/")
			if host := destinations[root]; host != "" {
				v.SourcePath = filepath.Join(host, filepath.FromSlash(rel))
			}
		}
		result = append(result, v)
	}
	if path != "" {
		return result, nil
	}
	tmp, err := a.temps.ListMetadata(ctx, "")
	if err != nil {
		return nil, err
	}
	for _, row := range tmp {
		kt, ok := a.tempNames[row.Name]
		if !ok {
			continue
		}
		result = append(result, resource{ID: row.Name, Name: row.Name, Kind: kt, Created: row.Created, Modified: row.Modified, Size: row.Size, Available: !row.Unavailable, Temporary: true})
	}
	return result, nil
}
func (a *App) provider(path string) *catalog.Positions {
	a.areaMu.Lock()
	defer a.areaMu.Unlock()
	if _, ok := a.tempNames[path]; ok {
		return a.temps
	}
	return a.local
}

// A root listing or search can contain names from any registration. A
// subdirectory listing only depends on its own registration. Keep the lease
// through the last network write without holding areaMu across network I/O.
type metadataRead struct {
	root   string
	cancel context.CancelFunc
}

func (a *App) beginMetadataRead(ctx context.Context, path string) (context.Context, func()) {
	a.areaMu.Lock()
	defer a.areaMu.Unlock()
	op, cancel := context.WithTimeout(ctx, 20*time.Second)
	root, _, _ := strings.Cut(path, "/")
	read := &metadataRead{root, cancel}
	if a.metadataReads == nil {
		a.metadataReads = make(map[*metadataRead]struct{})
	}
	a.metadataReads[read] = struct{}{}
	return op, func() {
		cancel()
		a.areaMu.Lock()
		delete(a.metadataReads, read)
		a.areaMu.Unlock()
	}
}

func (a *App) handler() http.Handler {
	physical, temporary := exchange.PositionHandler(a.local), exchange.PositionHandler(a.temps)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.lifeMu.RLock()
		defer a.lifeMu.RUnlock()
		if a.ctx.Err() != nil {
			http.Error(w, "service stopped", 503)
			return
		}
		query := r.URL.Query()
		path := query.Get("path")
		if len(path) > 4096 || r.Method != http.MethodGet || r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
			http.Error(w, "invalid request", 400)
			return
		}
		if r.URL.Path == resourceSearchEndpoint {
			a.serveSearch(w, r, query.Get("q"))
			return
		}
		if r.URL.Path == "/app/desktop/preview" || r.URL.Path == "/app/desktop/original" {
			a.serveContent(w, r, path, r.URL.Path == "/app/desktop/original")
			return
		}
		if r.URL.Path == "/app/desktop/list" || r.URL.Path == "/v1/list" && path == "" {
			op, done := a.beginMetadataRead(r.Context(), path)
			defer done()
			rows, err := a.rows(op, path, false)
			var v any = rows
			if r.URL.Path == "/v1/list" && err == nil {
				entries := make([]catalog.Entry, 0, len(rows))
				for _, row := range rows {
					entries = append(entries, catalog.Entry{Name: row.Name, Dir: row.Kind == "folder", Size: row.Size, Unavailable: !row.Available})
				}
				v = entries
			}
			if r.Context().Err() != nil {
				http.Error(w, "authorization withdrawn", 403)
				return
			}
			if op.Err() != nil {
				http.Error(w, "resource changed", http.StatusConflict)
				return
			}
			if err != nil {
				code := 404
				if errors.Is(err, errPreviewBusy) {
					code = 429
				} else if errors.Is(err, catalog.ErrLimit) {
					code = 422
				}
				http.Error(w, http.StatusText(code), code)
				return
			}
			if err := writeAuthorizedJSON(op, w, v); err != nil {
				http.Error(w, "resource changed", http.StatusConflict)
			}
			return
		}
		if doc := a.document(path); doc != nil {
			ctx, done := doc.operation(r.Context())
			defer done()
			doc.handler.ServeHTTP(w, r.WithContext(ctx))
		} else if a.provider(path) == a.temps {
			temporary.ServeHTTP(w, r)
		} else {
			physical.ServeHTTP(w, r)
		}
	})
}

func (a *App) uniqueName(name string) (string, error) {
	if !catalog.ValidName(name) {
		return "", fmt.Errorf("名称不适合开放区：%s", name)
	}
	exists := make(map[string]bool)
	for _, x := range a.local.Registrations() {
		exists[strings.ToLower(x.Name)] = true
	}
	for n := range a.tempNames {
		exists[strings.ToLower(n)] = true
	}
	for n := range a.docs {
		exists[strings.ToLower(n)] = true
	}
	if len(exists) >= catalog.MaxGrants {
		return "", catalog.ErrLimit
	}
	if !exists[strings.ToLower(name)] {
		return name, nil
	}
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for n := 2; n <= catalog.MaxGrants+1; n++ {
		candidate := base + " (" + strconv.Itoa(n) + ")" + ext
		if !exists[strings.ToLower(candidate)] && catalog.ValidName(candidate) {
			return candidate, nil
		}
	}
	return "", catalog.ErrLimit
}
func (a *App) register(paths []string) error {
	if len(paths) == 0 {
		return fs.ErrInvalid
	}
	a.areaMu.Lock()
	defer a.areaMu.Unlock()
	registered := a.local.Registrations()
	for _, p := range paths {
		if !filepath.IsAbs(p) {
			return fs.ErrInvalid
		}
		p = filepath.Clean(p)
		if slices.ContainsFunc(registered, func(row catalog.Position) bool { return strings.EqualFold(row.Path, p) }) {
			continue
		}
		base := filepath.Base(p)
		if p == filepath.VolumeName(p)+string(filepath.Separator) {
			base = strings.TrimRight(filepath.VolumeName(p), ":")
			if base == "" {
				base = "根目录"
			}
		}
		name, err := a.uniqueName(base)
		if err != nil {
			return err
		}
		if err = a.local.Register(name, p); err != nil {
			return fmt.Errorf("登记 %s：%w", base, err)
		}
		registered = append(registered, catalog.Position{Name: name, Path: p})
	}
	return nil
}
func (a *App) remove(ids []string) error {
	a.areaMu.Lock()
	defer a.areaMu.Unlock()
	for _, id := range ids {
		if !catalog.ValidName(id) {
			return errors.New("只能移除直接登记的资源")
		}
		for read := range a.metadataReads {
			if read.root == "" || read.root == id {
				read.cancel()
			}
		}
		if doc := a.docs[id]; doc != nil {
			delete(a.docs, id)
			if err := a.saveDocuments(); err != nil {
				a.docs[id] = doc
				return err
			}
			doc.cancel()
		} else if _, ok := a.tempNames[id]; ok {
			var path string
			for _, reg := range a.temps.Registrations() {
				if reg.Name == id {
					path = reg.Path
					break
				}
			}
			if err := a.temps.Remove(id); err != nil {
				return err
			}
			delete(a.tempNames, id)
			if filepath.Dir(path) == a.tempDir {
				if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
					return err
				}
			}
		} else if err := a.local.Remove(id); err != nil {
			return err
		}
	}
	return nil
}
func (a *App) clearTemporary() error {
	a.areaMu.Lock()
	defer a.areaMu.Unlock()
	for _, row := range a.temps.Registrations() {
		if err := a.temps.Remove(row.Name); err != nil {
			return err
		}
	}
	clear(a.tempNames)
	// Restrict cleanup to the application's private, flat spool and owned names.
	st, err := os.Lstat(a.tempDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return fs.ErrInvalid
	}
	root, err := os.OpenRoot(a.tempDir)
	if err != nil {
		return err
	}
	defer root.Close()
	files, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	for _, v := range files {
		name := v.Name()
		if v.Type().IsRegular() && strings.HasPrefix(name, "clip-") && strings.HasSuffix(name, ".fcdata") {
			if err := root.Remove(name); err != nil {
				return err
			}
		}
	}
	return nil
}

// Android has already streamed the selected original into the private spool.
// Adopt the bytes without passing large files through the JSON channel.
func (a *App) registerStaged(name, spoolName string, shared bool) (any, error) {
	prefix, category := "clip-photo-", "image"
	if shared {
		prefix, category = "clip-share-", kind(name, false)
	}
	if !catalog.ValidName(spoolName) || !strings.HasPrefix(spoolName, prefix) || !strings.HasSuffix(spoolName, ".fcdata") {
		return nil, fs.ErrInvalid
	}
	path := filepath.Join(a.tempDir, spoolName)
	a.areaMu.Lock()
	defer a.areaMu.Unlock()
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fs.ErrInvalid
	}
	if !shared && (st.Size() == 0 || st.Size() > 16<<20) {
		return nil, errors.New("临时图片须为非空文件且不超过 16 MiB，可使用「选择图片」登记原图")
	}
	for _, row := range a.temps.Registrations() {
		if row.Path == path {
			return map[string]string{"id": row.Name, "name": row.Name}, nil
		}
	}
	alias, err := a.uniqueName(name)
	if err != nil {
		return nil, err
	}
	if err = a.temps.Register(alias, path); err != nil {
		return nil, err
	}
	a.tempNames[alias] = category
	return map[string]string{"id": alias, "name": alias}, nil
}

func (a *App) addTemporary(q arguments) (any, error) {
	var data []byte
	n := q.Name
	switch q.Kind {
	case "text":
		if q.Text == "" || len(q.Text) > 4<<20 {
			return nil, errors.New("临时文字须为非空内容，最多 4 MiB")
		}
		data = []byte(q.Text)
		if n == "" {
			n = "临时文字 " + time.Now().Format("150405") + ".txt"
		}
	case "image":
		s := strings.TrimPrefix(q.Data, "data:image/png;base64,")
		if len(s) > base64.StdEncoding.EncodedLen(16<<20) {
			return nil, errors.New("临时图片超过 16 MiB")
		}
		var err error
		data, err = base64.StdEncoding.DecodeString(s)
		if err != nil {
			return nil, err
		}
		if _, err = png.DecodeConfig(bytes.NewReader(data)); err != nil {
			return nil, errors.New("临时图片需要 PNG 格式")
		}
		if n == "" {
			n = "临时图片 " + time.Now().Format("150405") + ".png"
		} else if !strings.EqualFold(filepath.Ext(n), ".png") {
			n = strings.TrimSuffix(n, filepath.Ext(n)) + ".png"
		}
	default:
		return nil, fs.ErrInvalid
	}
	a.areaMu.Lock()
	defer a.areaMu.Unlock()
	n, err := a.uniqueName(n)
	if err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(a.tempDir, "clip-*.fcdata")
	if err != nil {
		return nil, err
	}
	_, err = f.Write(data)
	err = errors.Join(err, f.Close())
	if err == nil {
		err = a.temps.Register(n, f.Name())
	}
	if err != nil {
		os.Remove(f.Name())
		return nil, err
	}
	a.tempNames[n] = q.Kind
	return map[string]string{"id": n, "name": n}, nil
}
