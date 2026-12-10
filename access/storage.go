package access

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

const maxStateBytes = 8 << 20

// Open owns the reserved .faxcaelestis-access directory under privateParent.
// Use an OS user-private application directory, kept outside public shares.
// Existing missing or corrupt policy fails closed; a new install starts FreePass.
func Open(privateParent string) (*Policy, error) {
	if privateParent == "" {
		return nil, fs.ErrInvalid
	}
	if err := os.MkdirAll(privateParent, 0700); err != nil {
		return nil, err
	}
	dir := filepath.Join(privateParent, ".faxcaelestis-access")
	lock, err := os.OpenFile(filepath.Join(privateParent, ".faxcaelestis-access.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			lock.Close()
		}
	}()
	if err = lockExclusive(lock); err != nil {
		return nil, fmt.Errorf("lock local policy: %w", err)
	}
	lockInfo, err := lock.Stat()
	if err != nil {
		return nil, err
	}
	initialized := lockInfo.Size() != 0
	state := state{Version: 1, Generation: 1, Records: map[string]Record{}}
	st, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) && !initialized {
		if err = os.Mkdir(dir, 0700); err != nil {
			return nil, err
		}
		if err = save(dir, state); err != nil {
			return nil, err
		}
	} else if err == nil {
		if !st.IsDir() {
			return nil, fs.ErrInvalid
		}
		if err = load(dir, &state); err != nil {
			return nil, fmt.Errorf("load existing device policy: %w", err)
		}
	} else {
		return nil, err
	}
	if !initialized {
		// Leave a receipt outside the data directory. Losing the whole policy
		// directory of a configured installation must not reopen it as FreePass.
		if _, err := lock.WriteAt([]byte{1}, 0); err != nil {
			return nil, err
		}
		if err := lock.Sync(); err != nil {
			return nil, err
		}
	}
	ok = true
	return &Policy{state: state, dir: dir, lock: lock, active: make(map[*lease]struct{})}, nil
}

func load(dir string, s *state) error {
	path := filepath.Join(dir, "policy.json")
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() > maxStateBytes {
		return fs.ErrInvalid
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxStateBytes+1))
	if err != nil {
		return err
	}
	if len(b) > maxStateBytes {
		return fs.ErrInvalid
	}
	var saved state
	if err = json.Unmarshal(b, &saved); err != nil {
		return err
	}
	if saved.Version != 1 || saved.Generation == 0 || saved.Records == nil {
		return fs.ErrInvalid
	}
	if !((len(saved.Salt) == 16 && len(saved.Verifier) == 32) || (len(saved.Salt) == 0 && len(saved.Verifier) == 0)) {
		return fs.ErrInvalid
	}
	for id, r := range saved.Records {
		key, valid := canonical(id)
		if !valid || key != id || !validAlias(r.Alias) || !validAlias(r.Name) || !r.retained() {
			return fs.ErrInvalid
		}
		if r.List != NoList && r.List != Black && r.List != White {
			return fs.ErrInvalid
		}
		if r.PassGeneration != 0 && (len(saved.Verifier) == 0 || r.PassGeneration != saved.Generation) {
			return fs.ErrInvalid
		}
	}
	*s = saved
	return nil
}

func save(dir string, s state) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if len(b) > maxStateBytes {
		return errors.New("policy exceeds storage limit")
	}
	f, err := os.CreateTemp(dir, ".faxcaelestis-policy-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, "policy.json"))
}
