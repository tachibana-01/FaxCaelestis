package desktop

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"

	"faxcaelestis/catalog"
	"faxcaelestis/exchange"
	"faxcaelestis/internal/publish"
	"faxcaelestis/session"
)

func validTransferPath(p string) bool {
	if len(p) > 4096 || strings.Count(p, "/") > 64 {
		return false
	}
	for _, n := range strings.Split(p, "/") {
		if !catalog.ValidName(n) || n == "." || n == ".." {
			return false
		}
	}
	return true
}

func validTransferDestination(p string) bool {
	p = filepath.FromSlash(p)
	if !filepath.IsAbs(p) || strings.HasPrefix(p, `\\?\`) || strings.HasPrefix(p, `\\.\`) {
		return false
	}
	volume := filepath.VolumeName(p)
	for _, part := range strings.Split(filepath.ToSlash(p[len(volume):]), "/") {
		if part != "" && (!catalog.ValidName(part) || part == "." || part == "..") {
			return false
		}
	}
	return true
}

// The receiver only writes below the selected directory. Refuse reparse and
// application-private ancestors, including aliases for the state directory.
func (q *Transfers) checkFolder(folder string, create bool) error {
	if !validTransferDestination(folder) {
		return fs.ErrInvalid
	}
	folder = filepath.Clean(folder)
	private, err := os.Stat(q.dir)
	if err != nil {
		return err
	}
	root := filepath.VolumeName(folder) + string(filepath.Separator)
	current := root
	for _, part := range strings.Split(strings.TrimPrefix(filepath.Clean(folder), root), string(filepath.Separator)) {
		if part != "" {
			current = filepath.Join(current, part)
		}
		fi, err := os.Lstat(current)
		if create && errors.Is(err, fs.ErrNotExist) {
			if err = os.Mkdir(current, 0700); err != nil && !errors.Is(err, fs.ErrExist) {
				return err
			}
			fi, err = os.Lstat(current)
		}
		if err != nil {
			return err
		}
		if !fi.IsDir() || transferLink(fi) || os.SameFile(fi, private) {
			return errors.New("接收位置位于应用数据、链接或不可用目录内")
		}
	}
	return nil
}

func transferCopyName(dest string, folder bool, claims map[string]bool) (string, error) {
	parent, name := filepath.Dir(dest), filepath.Base(dest)
	ext := ""
	if !folder && strings.LastIndex(name, ".") > 0 {
		ext = filepath.Ext(name)
	}
	base := strings.TrimSuffix(name, ext)
	for variant := 2; variant <= 1_000_000; variant++ {
		name := fmt.Sprintf("%s (%d)%s", base, variant, ext)
		if !catalog.ValidName(name) {
			return "", errors.New("添加副本序号后文件名过长")
		}
		p := filepath.Join(parent, name)
		if claims[strings.ToUpper(p)] {
			continue
		}
		_, err := os.Lstat(p)
		if errors.Is(err, fs.ErrNotExist) {
			return p, nil
		}
		if err != nil {
			return "", err
		}
	}
	return "", errors.New("同名副本过多")
}

func transferWork(t *Task) string {
	return filepath.Join(filepath.Dir(t.Destination), ".faxcaelestis-task-"+t.ID)
}

func verifyWork(t *Task, create bool) (string, error) {
	work := transferWork(t)
	if create {
		err := os.Mkdir(work, 0700)
		if err == nil {
			if err = os.WriteFile(filepath.Join(work, "owner"), []byte(t.ID), 0600); err != nil {
				_ = os.Remove(work)
				return "", err
			}
		} else if !errors.Is(err, fs.ErrExist) {
			return "", err
		}
	}
	fi, err := os.Lstat(work)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() || transferLink(fi) {
		return "", errors.New("传输暂存位置无效")
	}
	marker := filepath.Join(work, "owner")
	meta, err := os.Lstat(marker)
	if err != nil || !meta.Mode().IsRegular() || transferLink(meta) || meta.Size() != int64(len(t.ID)) {
		return "", errors.New("传输暂存标记无效")
	}
	b, err := os.ReadFile(marker)
	if err != nil || string(b) != t.ID {
		return "", errors.New("传输暂存标记不匹配")
	}
	return work, nil
}

func (q *Transfers) cleanTask(t *Task) error {
	if err := q.checkFolder(filepath.Dir(t.Destination), false); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			// The user may already have deleted the receive directory.
			return nil
		}
		return err
	}
	if t.Kind != "folder" && t.Replace == nil {
		dest := t.Destination
		if t.ResumeName != "" {
			dest = filepath.Join(filepath.Dir(dest), t.ResumeName)
		}
		return exchange.DiscardPeerPartial(t.Peer, t.Path, dest)
	}
	work, err := verifyWork(t, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return os.RemoveAll(work)
}

// Recheck an explicit Replace decision before spending bandwidth and again
// before the atomic rename. An intervening edit requires a new decision.
func replacementExists(t *Task) (bool, error) {
	current, err := transferFileStamp(t.Destination)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if current.Identity != t.Replace.Identity || current.Size != t.Replace.Size || !current.Modified.Equal(t.Replace.Modified) {
		return true, errDestinationChanged
	}
	return true, nil
}

func (q *Transfers) receive(ctx context.Context, t *Task, progress func(int64, int64)) error {
	if q.resolve == nil {
		return errors.New("无法连接来源设备")
	}
	sess, err := q.resolve(t.Peer)
	if err != nil {
		return fmt.Errorf("%w: %v", session.ErrNoRoute, err)
	}
	if sess == nil {
		return errors.New("来源设备尚未连接")
	}
	if err = q.checkFolder(filepath.Dir(t.Destination), false); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return errReceiveFolder
		}
		return err
	}
	var candidate string
	if q.candidate != nil && t.Kind != "folder" {
		candidate = q.candidate(t.Peer, t.Path)
	}
	// For an ordinary file the engine already owns a resumable, no-replace
	// transaction on the actual destination. Avoid a second staging layer.
	if t.Kind != "folder" && t.Replace == nil {
		return sess.PullAs(ctx, t.Path, t.Destination, math.MaxInt64, candidate, t.ResumeName, progress)
	}
	// Switching to a new name always cancels the old replacement decision,
	// but continues using the task's original, private working directory.
	replace := t.Replace != nil && t.ResumeName == ""
	if replace {
		if _, err := replacementExists(t); err != nil {
			return err
		}
	} else if _, err := os.Lstat(t.Destination); err == nil {
		return fs.ErrExist
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	work, err := verifyWork(t, true)
	if err != nil {
		return err
	}
	payload := filepath.Join(work, "verified")
	info, err := os.Lstat(payload)
	if err == nil {
		// A previous publish failed. Neither equal sizes nor old verified bytes
		// prove that the source or our retained copy is still unchanged.
		// Preserve the last payload until a fresh authenticated attempt succeeds.
		if transferLink(info) || !(info.Mode().IsRegular() || info.IsDir()) || info.IsDir() != (t.Kind == "folder") {
			return fs.ErrInvalid
		}
		prior := filepath.Join(work, "prior")
		if err := os.RemoveAll(prior); err != nil {
			return err
		}
		if err := publish.Rename(payload, prior); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if t.Kind == "folder" {
		// Three tasks, each with two folder readers, leave room for listing
		// and previews within the source's eight file-operation slots.
		err = sess.PullTreeProgress(ctx, t.Path, payload, math.MaxInt64, 2, progress)
	} else {
		// A verified file whose final rename failed can seed the next
		// authenticated request just like an existing clipboard copy.
		prior := filepath.Join(work, "prior")
		if old, e := os.Lstat(prior); e == nil && !transferLink(old) && old.Mode().IsRegular() {
			candidate = prior
		}
		err = sess.PullWithCandidate(ctx, t.Path, payload, math.MaxInt64, candidate, progress)
	}
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = q.checkFolder(filepath.Dir(t.Destination), false); err != nil {
		return err
	}
	if !replace {
		err = publish.Rename(payload, t.Destination)
	} else {
		exists, statErr := replacementExists(t)
		switch {
		case statErr != nil:
			return statErr
		case !exists:
			err = publish.Rename(payload, t.Destination)
		default:
			// A single same-volume operation replaces the old regular file only
			// after verification. A locked/open destination remains untouched.
			err = os.Rename(payload, t.Destination)
		}
	}
	if err != nil {
		return err
	}
	// Input and any previous folder attempts are all within our own marked dir.
	_ = q.cleanTask(t)
	return nil
}
