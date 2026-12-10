// Package batch copies a remote directory as a group of individually verified files.
package batch

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"

	"faxcaelestis/catalog"
	"faxcaelestis/exchange"
	"faxcaelestis/internal/publish"
)

const MaxEntries = 16384

type item struct {
	remote, local string
	size          int64
}

// PartialTreeError identifies a private directory containing an interrupted
// download. Its contents are not a verified folder and must not be published.
type PartialTreeError struct {
	Directory string
	Cause     error
}

func (e *PartialTreeError) Error() string {
	return fmt.Sprintf("incomplete folder retained at %q: %v", e.Directory, e.Cause)
}

func (e *PartialTreeError) Unwrap() error { return e.Cause }

// PullTree stages a fresh tree next to dest and publishes the whole directory
// without replacement. On interruption received bytes are retained in a
// PartialTreeError. Folder-level retries start fresh. dest's parent is trusted.
func PullTree(ctx context.Context, c *exchange.Client, remote, dest string, maxBytes int64, workers int) (result error) {
	return PullTreeProgress(ctx, c, remote, dest, maxBytes, workers, nil)
}

// PullTreeProgress reports verified bytes after enumeration and after each
// completed file. The callback is never called concurrently within an attempt.
func PullTreeProgress(ctx context.Context, c *exchange.Client, remote, dest string, maxBytes int64, workers int, progress func(int64, int64)) (result error) {
	if remote == "" || dest == "" || maxBytes < 0 || workers < 1 || workers > 8 {
		return fs.ErrInvalid
	}
	dest, err := filepath.Abs(dest)
	if err != nil {
		return err
	}
	if !catalog.ValidName(filepath.Base(dest)) {
		return errors.New("invalid or reserved destination name")
	}
	if _, err = os.Lstat(dest); err == nil {
		return fs.ErrExist
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	stage, err := os.MkdirTemp(filepath.Dir(dest), ".faxcaelestis-tree-")
	if err != nil {
		return err
	}
	var jobs []item
	defer func() {
		if result == nil {
			return // publish.Rename consumed the staging directory.
		}
		for _, job := range jobs {
			if info, err := os.Lstat(job.local); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
				result = &PartialTreeError{Directory: stage, Cause: result}
				return
			}
		}
		_ = os.RemoveAll(stage)
	}()
	count := 0
	remaining := maxBytes
	var collect func(string, string, int) error
	collect = func(path, dir string, depth int) error {
		if depth > 64 {
			return errors.New("directory depth exceeds 64")
		}
		entries, err := c.List(ctx, path)
		if err != nil {
			return err
		}
		if len(entries) > MaxEntries-count {
			return fmt.Errorf("tree exceeds %d entries", MaxEntries)
		}
		count += len(entries)
		folded := make(map[string]bool, len(entries))
		for _, e := range entries {
			if e.Unavailable {
				return fmt.Errorf("cannot copy %q in %q: %w", e.Name, path, catalog.ErrUnavailable)
			}
			keyName := strings.Map(foldRune, e.Name)
			if !catalog.ValidName(e.Name) || folded[keyName] {
				return errors.New("unsafe or conflicting name in listing")
			}
			folded[keyName] = true
			child := filepath.Join(dir, e.Name)
			key := path + "/" + e.Name
			if e.Dir {
				if err = os.Mkdir(child, 0700); err != nil {
					return err
				}
				if err = collect(key, child, depth+1); err != nil {
					return err
				}
			} else {
				if e.Size < 0 || e.Size > remaining {
					return errors.New("tree byte limit exceeded")
				}
				remaining -= e.Size
				jobs = append(jobs, item{key, child, e.Size})
			}
		}
		return nil
	}
	if err = collect(remote, stage, 0); err != nil {
		return err
	}
	total := maxBytes - remaining
	var mu sync.Mutex
	var done int64
	var completed func(int64)
	if progress != nil {
		progress(0, total)
		completed = func(bytes int64) {
			mu.Lock()
			defer mu.Unlock()
			done += bytes
			progress(done, total)
		}
	}
	if err = copyFiles(ctx, c, jobs, workers, completed); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return publish.Rename(stage, dest)
}

// SimpleFold visits each Unicode case class in ascending order, then wraps.
// Its smallest rune gives strings.EqualFold-equivalent names the same key.
func foldRune(r rune) rune {
	for {
		next := unicode.SimpleFold(r)
		if next <= r {
			return next
		}
		r = next
	}
}

func copyFiles(ctx context.Context, c *exchange.Client, jobs []item, workers int, completed func(int64)) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	q := make(chan item)
	var group sync.WaitGroup
	for range min(workers, len(jobs)) {
		group.Go(func() {
			for j := range q {
				err := receiveItem(ctx, c, j)
				if err != nil {
					cancel(fmt.Errorf("%s: %w", j.remote, err))
					return
				}
				if completed != nil {
					completed(j.size)
				}
			}
		})
	}
send:
	for _, j := range jobs {
		select {
		case q <- j:
		case <-ctx.Done():
			break send
		}
	}
	close(q)
	group.Wait()
	return context.Cause(ctx)
}

func receiveItem(ctx context.Context, c *exchange.Client, j item) error {
	f, err := os.OpenFile(j.local, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	err = c.ReceiveInto(ctx, j.remote, f, j.size)
	if err == nil {
		var fi fs.FileInfo
		fi, err = f.Stat()
		if err == nil && fi.Size() != j.size {
			err = errors.New("source size changed since listing")
		}
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}
