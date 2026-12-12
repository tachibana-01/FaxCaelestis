package exchange

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"faxcaelestis/catalog"
	"faxcaelestis/internal/publish"
)

const internalPrefix = ".faxcaelestis-"
const stateFile = "owner-v1"
const dataFile = "data"

var errNoStage = errors.New("no retained partial")

// Local parents are chosen by the caller and must be trusted. Each state
// directory is private and deterministic so a different process can resume.
type fileStage struct {
	dir, dest  string
	lock, part *os.File
	committed  bool
}

func openStage(dest, peer, path string) (*fileStage, error) {
	return obtainStage(dest, peer, path, true, "")
}

func obtainStage(dest, peer, path string, create bool, resumeName string) (*fileStage, error) {
	if dest == "" {
		return nil, fs.ErrInvalid
	}
	dest, err := filepath.Abs(dest)
	if err != nil {
		return nil, err
	}
	name := filepath.Base(dest)
	if !catalog.ValidName(name) {
		return nil, errors.New("invalid or reserved destination name")
	}
	// Keep both: the final name changes, but the original authenticated
	// resume slot stays in the same directory under its existing lock.
	if resumeName != "" {
		if !catalog.ValidName(resumeName) {
			return nil, fs.ErrInvalid
		}
		name = resumeName
	}
	if create {
		if err = absent(dest); err != nil {
			return nil, err
		}
	}
	sum := sha256.Sum256([]byte(peer + "\x00" + path + "\x00" + name))
	key := hex.EncodeToString(sum[:])
	parent := filepath.Dir(dest)
	dir := filepath.Join(parent, internalPrefix+key+".resume")
	st, err := os.Lstat(dir)
	if !create && errors.Is(err, fs.ErrNotExist) {
		return nil, errNoStage
	}
	if create && errors.Is(err, fs.ErrNotExist) {
		if err = initializeStage(parent, dir, key); err != nil {
			return nil, err
		}
		st, err = os.Lstat(dir)
	}
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return nil, errors.New("invalid resume directory")
	}
	s := &fileStage{dir: dir, dest: dest}
	s.lock, err = openRegular(filepath.Join(dir, stateFile))
	if err != nil {
		return nil, err
	}
	if err = lockState(s.lock); err != nil {
		s.lock.Close()
		return nil, fmt.Errorf("resume state in use or unable to lock: %w", err)
	}
	owner, err := io.ReadAll(io.LimitReader(s.lock, int64(len(key))+1))
	if err != nil || string(owner) != key {
		s.close()
		return nil, errors.New("unrecognized resume state")
	}
	if create {
		if err = absent(dest); err != nil {
			s.close()
			return nil, err
		}
	}
	s.part, err = openRegular(filepath.Join(dir, dataFile))
	if err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

func absent(path string) error {
	_, err := os.Lstat(path)
	if err == nil {
		return fmt.Errorf("destination already exists: %w", fs.ErrExist)
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func openRegular(path string) (*os.File, error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, errors.New("unexpected resume file type")
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	after, err := f.Stat()
	if err != nil || !os.SameFile(before, after) || !singleLink(f, after) {
		f.Close()
		return nil, errors.New("unexpected resume file identity or link count")
	}
	return f, nil
}

func initializeStage(parent, dir, key string) error {
	tmp, err := os.MkdirTemp(parent, internalPrefix+"init-")
	if err != nil {
		return err
	}
	// Only remove known names in the directory created by this operation.
	defer func() {
		_ = os.Remove(filepath.Join(tmp, stateFile))
		_ = os.Remove(filepath.Join(tmp, dataFile))
		_ = os.Remove(tmp)
	}()
	if err = os.WriteFile(filepath.Join(tmp, stateFile), []byte(key), 0600); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(tmp, dataFile), nil, 0600); err != nil {
		return err
	}
	if err = publish.Rename(tmp, dir); err != nil {
		if _, e := os.Lstat(dir); e == nil {
			// A concurrent creator installed the directory. openStage validates it.
			return nil
		}
		if !errors.Is(err, syscall.ENOSYS) && !errors.Is(err, syscall.EINVAL) && !errors.Is(err, syscall.EOPNOTSUPP) {
			return err
		}
		// Some filesystems only support no-clobber publication for regular
		// files. Mkdir reserves this private path without replacing anything.
		if err = os.Mkdir(dir, 0700); errors.Is(err, fs.ErrExist) {
			return nil
		} else if err != nil {
			return err
		}
		var installed []string
		for _, name := range []string{dataFile, stateFile} {
			if err = publish.Rename(filepath.Join(tmp, name), filepath.Join(dir, name)); err != nil {
				for _, path := range installed {
					_ = os.Remove(path)
				}
				_ = os.Remove(dir)
				return err
			}
			installed = append(installed, filepath.Join(dir, name))
		}
	}
	return nil
}

func (s *fileStage) commit() error {
	err := s.part.Close()
	s.part = nil
	if err != nil {
		return err
	}
	if err = publish.Rename(filepath.Join(s.dir, dataFile), s.dest); err != nil {
		return fmt.Errorf("publish verified file without replacing a destination: %w", err)
	}
	s.committed = true
	return nil
}

func (s *fileStage) close() {
	clean := s.committed
	if s.part != nil {
		if info, err := s.part.Stat(); err == nil && info.Size() == 0 {
			clean = true
		}
		s.part.Close()
	}
	if clean {
		_ = os.Remove(filepath.Join(s.dir, dataFile))
	}
	if s.lock != nil {
		s.lock.Close()
	}
	if clean {
		_ = os.Remove(filepath.Join(s.dir, stateFile))
		_ = os.Remove(s.dir)
	}
}
