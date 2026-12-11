package desktop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"faxcaelestis/batch"
	"faxcaelestis/catalog"
	"faxcaelestis/session"
)

type clipboardResult struct {
	Paths     []string `json:"paths"`
	Text      *string  `json:"text,omitempty"`
	ImagePath string   `json:"imagePath,omitempty"`
}

func clipboardID(s string) (string, bool) {
	if len(s) == 36 && s[8] == '-' && s[13] == '-' && s[18] == '-' && s[23] == '-' {
		s = s[:8] + s[9:13] + s[14:18] + s[19:23] + s[24:]
	}
	return strings.ToLower(s), validTransferToken(s, 16)
}

func (a *App) clipboardCandidate(peer, id string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if peer == a.clipboardPeer {
		return a.clipboardFiles[id]
	}
	return ""
}

// Resource descriptors from the renderer can be stale. Resolve selected IDs
// against fresh, authorized listings, once per parent, retaining selection order.
func (a *App) clipboardRows(ctx context.Context, peer string, items []TransferItem) ([]resource, error) {
	if len(items) == 0 || len(items) > catalog.MaxEntries {
		return nil, fs.ErrInvalid
	}
	result := make([]resource, len(items))
	groups := make(map[string]map[string]int)
	for i, item := range items {
		if !validTransferPath(item.ID) {
			return nil, fs.ErrInvalid
		}
		dir := path.Dir(item.ID)
		if dir == "." {
			dir = ""
		}
		if groups[dir] == nil {
			groups[dir] = make(map[string]int)
		}
		if _, duplicate := groups[dir][item.ID]; duplicate {
			return nil, fs.ErrInvalid
		}
		groups[dir][item.ID] = i
	}
	for dir, wanted := range groups {
		rows, err := a.listResources(ctx, peer, dir)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if i, ok := wanted[r.ID]; ok && r.Available {
				result[i] = r
				delete(wanted, r.ID)
			}
		}
		for id := range wanted {
			return nil, fmt.Errorf("资源已失效或已移出开放区：%s", path.Base(id))
		}
	}
	return result, nil
}

func (a *App) prepareClipboard(ctx context.Context, peer, requestID string, items []TransferItem) (_ *clipboardResult, resultErr error) {
	id, valid := clipboardID(requestID)
	if !valid || (peer != "local" && !validTransferToken(peer, 32)) {
		return nil, fs.ErrInvalid
	}
	rows, err := a.clipboardRows(ctx, peer, items)
	if err != nil {
		return nil, err
	}
	var remote *session.Session
	if peer != "local" {
		if remote, err = a.Session(peer); err != nil {
			return nil, err
		}
	}
	base := filepath.Join(filepath.Dir(a.tempDir), "clipboard-cache")
	stage := filepath.Join(base, id)
	created := false
	defer func() {
		if created && resultErr != nil {
			_ = os.RemoveAll(stage)
		}
	}()
	result := &clipboardResult{Paths: make([]string, 0, len(rows))}
	for i, r := range rows {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		dst := r.SourcePath
		if remote != nil || r.Temporary || r.Kind == "folder" || dst == "" || filepath.Base(dst) != r.Name {
			if !created {
				if err = os.MkdirAll(base, 0700); err != nil {
					return nil, err
				}
				if st, e := os.Lstat(base); e != nil || !st.IsDir() || transferLink(st) {
					return nil, errors.New("剪贴板暂存目录不可用")
				}
				if err = os.Mkdir(stage, 0700); err != nil {
					return nil, err
				}
				created = true
			}
			// Distinct RA directories may contain the same base name.
			slot := filepath.Join(stage, strconv.Itoa(i))
			if err = os.Mkdir(slot, 0700); err != nil {
				return nil, err
			}
			dst = filepath.Join(slot, r.Name)
			switch {
			case remote != nil && r.Kind == "folder":
				err = remote.PullTree(ctx, r.ID, dst, math.MaxInt64, 2)
			case remote != nil:
				err = remote.PullWithCandidate(ctx, r.ID, dst, math.MaxInt64, a.clipboardCandidate(peer, r.ID), nil)
			case r.Kind == "folder":
				// Passing through a raw host directory can expose items excluded
				// from the RA, including the private profile and reparse points.
				remaining := batch.MaxEntries
				err = a.copyClipboardFolder(ctx, r.ID, dst, &remaining)
			default:
				err = copyClipboardFile(ctx, a.provider(r.ID), r.ID, dst)
			}
			if err != nil {
				return nil, fmt.Errorf("无法复制 %s：%w", r.Name, err)
			}
		}
		result.Paths = append(result.Paths, dst)
		if len(rows) == 1 {
			switch {
			case r.Kind == "image":
				result.ImagePath = dst
			case r.Temporary && r.Kind == "text":
				result.Text, err = clipboardText(dst)
				if err != nil {
					return nil, err
				}
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var files map[string]string
	if remote != nil {
		files = make(map[string]string, len(rows))
		for i, row := range rows {
			if row.Kind != "folder" {
				files[row.ID] = result.Paths[i]
			}
		}
	}
	a.mu.Lock()
	a.clipboardPeer, a.clipboardFiles = peer, files
	a.mu.Unlock()
	return result, nil
}

func clipboardText(file string) (*string, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	const limit = 4 << 20 // maximum supported temporary text
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if len(b) > limit || !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
		return nil, nil // still publish the intact file
	}
	s := string(b)
	return &s, nil
}

func (a *App) copyClipboardFolder(ctx context.Context, id, dst string, remaining *int) error {
	rows, err := a.local.List(ctx, id)
	if err != nil {
		return err
	}
	if len(rows) > *remaining {
		return catalog.ErrLimit
	}
	*remaining -= len(rows)
	if err := os.Mkdir(dst, 0700); err != nil {
		return err
	}
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		if row.Unavailable {
			return catalog.ErrUnavailable
		}
		child, file := resourceID(id, row.Name), filepath.Join(dst, row.Name)
		if row.Dir {
			err = a.copyClipboardFolder(ctx, child, file, remaining)
		} else {
			err = copyClipboardFile(ctx, a.local, child, file)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type clipboardReader struct {
	ctx context.Context
	io.Reader
}

func (r clipboardReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

func copyClipboardFile(ctx context.Context, source *catalog.Positions, id, dest string) error {
	f, live, release, err := source.OpenRead(ctx, id)
	if err != nil {
		return err
	}
	defer release()
	before, err := f.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, copyErr := io.CopyN(out, clipboardReader{live, f}, before.Size())
	if err := errors.Join(copyErr, out.Close(), live.Err()); err != nil {
		return err
	}
	after, err := f.Stat()
	if err != nil {
		return err
	}
	if after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		return errors.New("源文件在复制期间发生变化")
	}
	return source.ConfirmRead(f)
}
