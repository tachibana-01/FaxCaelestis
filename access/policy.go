// Package access maintains one source device's directional admission policy.
// Its decisions apply to the entire RA. Callers must bind the ID to a proven
// TLS peer before using Begin or VerifyPassword.
package access

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

type Decision string

const (
	Allowed           Decision = "allowed"
	NeedPassword      Decision = "password"
	WhitelistRequired Decision = "whitelist-only"
	Blocked           Decision = "denied"
)

type List string

const (
	NoList List = ""
	White  List = "white"
	Black  List = "black"
)

var (
	ErrRevoked     = fmt.Errorf("device access revoked: %w", fs.ErrPermission)
	ErrPassword    = errors.New("password not accepted")
	ErrThrottled   = errors.New("too many password attempts")
	ErrListChanged = errors.New("device list membership changed")
)

type Record struct {
	Name           string `json:"name,omitempty"`     // Last name reported by the authenticated TP.
	Platform       string `json:"platform,omitempty"` // For display only, never an access condition.
	List           List   `json:"list,omitempty"`
	Alias          string `json:"alias,omitempty"`
	PinOrder       uint64 `json:"pinOrder,omitempty"` // Local presentation only. Zero means unpinned.
	PassGeneration uint64 `json:"passGeneration,omitempty"`
}

func (r Record) retained() bool {
	return r.List != NoList || r.Alias != "" || r.PassGeneration != 0 || r.PinOrder != 0
}

// PeerInfo is supplied by a verified identity response, not by a UI request.
type PeerInfo struct{ Name, Platform string }

func (r *Record) observe(info PeerInfo) error {
	name := strings.TrimSpace(info.Name)
	if !validAlias(name) || !validAlias(info.Platform) {
		return fs.ErrInvalid
	}
	if r.retained() {
		if name != "" {
			r.Name = name
		}
		if info.Platform != "" {
			r.Platform = info.Platform
		}
	}
	return nil
}

type state struct {
	Version       int               `json:"version"`
	Generation    uint64            `json:"generation"`
	WhitelistOnly bool              `json:"whitelistOnly"`
	Salt          []byte            `json:"salt,omitempty"`
	Verifier      []byte            `json:"verifier,omitempty"`
	Records       map[string]Record `json:"records"`
}

type lease struct {
	id     string
	cancel context.CancelCauseFunc
}

// Policy is safe for concurrent use. Open a single owner per private directory.
type Policy struct {
	writer      sync.Mutex
	mu          sync.Mutex
	state       state
	active      map[*lease]struct{}
	dir         string
	lock        *os.File
	attempts    [6]time.Time
	nextAttempt int
}

func canonical(id string) (string, bool) {
	if len(id) != 64 {
		return "", false
	}
	if _, err := hex.DecodeString(id); err != nil {
		return "", false
	}
	return strings.ToLower(id), true
}

func (s *state) decide(id string) Decision {
	r := s.Records[id]
	switch {
	case r.List == Black:
		return Blocked
	case r.List == White:
		return Allowed
	case s.WhitelistOnly:
		return WhitelistRequired
	case len(s.Verifier) == 0 || r.PassGeneration == s.Generation:
		return Allowed
	default:
		return NeedPassword
	}
}

func (p *Policy) Evaluate(id string) Decision {
	id, valid := canonical(id)
	p.mu.Lock()
	defer p.mu.Unlock()
	if !valid || p.lock == nil {
		return Blocked
	}
	return p.state.decide(id)
}

// Begin ties a single live operation to current authority. Changes that leave
// another effective qualification intact preserve the lease.
func (p *Policy) Begin(ctx context.Context, id string) (context.Context, func(), Decision) {
	id, valid := canonical(id)
	p.mu.Lock()
	defer p.mu.Unlock()
	if !valid || p.lock == nil {
		return nil, nil, Blocked
	}
	if d := p.state.decide(id); d != Allowed {
		return nil, nil, d
	}
	ctx, cancel := context.WithCancelCause(ctx)
	entry := &lease{id, cancel}
	p.active[entry] = struct{}{}
	return ctx, func() {
		p.mu.Lock()
		delete(p.active, entry)
		p.mu.Unlock()
		cancel(nil)
	}, Allowed
}

func (p *Policy) Records() map[string]Record {
	p.mu.Lock()
	defer p.mu.Unlock()
	return maps.Clone(p.state.Records)
}

// Record reads one authenticated peer's durable state without cloning the whole table.
func (p *Policy) Record(id string) (Record, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	r, ok := p.state.Records[id]
	return r, ok
}

// Modes returns only public configuration, never the password verifier.
func (p *Policy) Modes() (hasPassword, whitelistOnly bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.state.Verifier) != 0, p.state.WhitelistOnly
}

func (p *Policy) change(edit func(*state) (bool, error)) error {
	p.writer.Lock()
	defer p.writer.Unlock()
	p.mu.Lock()
	if p.lock == nil {
		p.mu.Unlock()
		return fs.ErrClosed
	}
	next := p.state
	p.mu.Unlock()
	// Published maps and byte slices are immutable. Disk I/O and password
	// derivation do not block existing request admission.
	next.Records = maps.Clone(next.Records)
	changed, err := edit(&next)
	if err != nil || !changed {
		return err
	}
	if err = save(p.dir, next); err != nil {
		return err
	}
	p.mu.Lock()
	p.state = next
	for req := range p.active {
		if next.decide(req.id) != Allowed {
			req.cancel(ErrRevoked)
			delete(p.active, req)
		}
	}
	p.mu.Unlock()
	return nil
}

func storeRecord(s *state, id string, r Record) {
	if !r.retained() {
		delete(s.Records, id)
	} else {
		s.Records[id] = r
	}
}

func (p *Policy) editRecord(id string, edit func(*Record) error) error {
	id, valid := canonical(id)
	if !valid {
		return fs.ErrInvalid
	}
	return p.change(func(s *state) (bool, error) {
		before := s.Records[id]
		after := before
		if err := edit(&after); err != nil {
			return false, err
		}
		if before == after {
			return false, nil
		}
		storeRecord(s, id, after)
		return true, nil
	})
}

func (p *Policy) SetList(id string, list List) error {
	return p.SetListIfCurrent(id, list, nil)
}

// SetListIfCurrent checks the observed membership within the same policy edit.
// A nil expected value applies the requested list unconditionally.
func (p *Policy) SetListIfCurrent(id string, list List, expected *List) error {
	return p.SetListsIfCurrent(map[string]PeerInfo{id: {}}, list, expected)
}

// SetListsIfCurrent commits one selection and its authenticated display names
// together. A stale menu or a failed save must not leave a partial selection.
func (p *Policy) SetListsIfCurrent(peers map[string]PeerInfo, list List, expected *List) error {
	if list != NoList && list != White && list != Black {
		return fs.ErrInvalid
	}
	return p.change(func(s *state) (bool, error) {
		changed := false
		for key, info := range peers {
			id, valid := canonical(key)
			if !valid {
				return false, fs.ErrInvalid
			}
			r := s.Records[id]
			if expected != nil && r.List != *expected {
				return false, ErrListChanged
			}
			if r.List != list {
				r.List = list
				r.PassGeneration = 0
			}
			if err := r.observe(info); err != nil {
				return false, err
			}
			if r != s.Records[id] {
				storeRecord(s, id, r)
				changed = true
			}
		}
		return changed, nil
	})
}

func validAlias(alias string) bool {
	if len(alias) > 512 || !utf8.ValidString(alias) {
		return false
	}
	for _, c := range alias {
		if c < 32 || c == 127 {
			return false
		}
	}
	return true
}
func (p *Policy) SetAlias(id, alias string) error {
	return p.SetPeerAlias(id, alias, PeerInfo{})
}

func (p *Policy) SetPeerAlias(id, alias string, info PeerInfo) error {
	alias = strings.TrimSpace(alias)
	if !validAlias(alias) {
		return fs.ErrInvalid
	}
	return p.editRecord(id, func(r *Record) error {
		r.Alias = alias
		return r.observe(info)
	})
}

// SetPinned remembers the most recently pinned peer first, independently of admission.
func (p *Policy) SetPinned(id string, pinned bool, name string) error {
	return p.SetPeerPinned(id, pinned, PeerInfo{Name: name})
}

func (p *Policy) SetPeerPinned(id string, pinned bool, info PeerInfo) error {
	id, valid := canonical(id)
	if !valid {
		return fs.ErrInvalid
	}
	return p.change(func(s *state) (bool, error) {
		r := s.Records[id]
		if (r.PinOrder != 0) == pinned {
			return false, nil
		}
		r.PinOrder = 0
		if pinned {
			for _, other := range s.Records {
				r.PinOrder = max(r.PinOrder, other.PinOrder)
			}
			r.PinOrder++
		}
		if err := r.observe(info); err != nil {
			return false, err
		}
		storeRecord(s, id, r)
		return true, nil
	})
}

// NoteName refreshes the fallback display name of an already remembered
// peer. Simply observing a FreePass visitor never creates a stored record.
func (p *Policy) NoteName(id, name string) error {
	return p.NotePeer(id, PeerInfo{Name: name})
}

func (p *Policy) NotePeer(id string, info PeerInfo) error {
	if strings.TrimSpace(info.Name) == "" {
		return fs.ErrInvalid
	}
	return p.editRecord(id, func(r *Record) error {
		return r.observe(info)
	})
}

func (p *Policy) Forget(ids ...string) error {
	keys := make([]string, len(ids))
	for i, id := range ids {
		key, valid := canonical(id)
		if !valid {
			return fs.ErrInvalid
		}
		keys[i] = key
	}
	return p.change(func(s *state) (bool, error) {
		before := len(s.Records)
		for _, key := range keys {
			delete(s.Records, key)
		}
		return len(s.Records) != before, nil
	})
}

func (p *Policy) SetWhitelistOnly(on bool) error {
	return p.change(func(s *state) (bool, error) {
		changed := s.WhitelistOnly != on
		s.WhitelistOnly = on
		return changed, nil
	})
}

// Version 1 state fixes its password derivation parameters.
func derive(password string, salt []byte) ([]byte, error) {
	return pbkdf2.Key(sha256.New, password, salt, 600000, 32)
}

func (p *Policy) SetPassword(password string) error {
	if len(password) > 1024 {
		return fs.ErrInvalid
	}
	return p.change(func(s *state) (bool, error) {
		if password != "" && len(s.Verifier) != 0 {
			old, err := derive(password, s.Salt)
			if err != nil {
				return false, err
			}
			if subtle.ConstantTimeCompare(s.Verifier, old) == 1 {
				return false, nil
			}
		}
		if password == "" && len(s.Verifier) == 0 && !s.WhitelistOnly {
			return false, nil
		}
		s.Salt = nil
		s.Verifier = nil
		if password == "" {
			s.WhitelistOnly = false
		} else {
			s.Salt = make([]byte, 16)
			if _, err := rand.Read(s.Salt); err != nil {
				return false, err
			}
			hash, err := derive(password, s.Salt)
			if err != nil {
				return false, err
			}
			s.Verifier = hash
		}
		s.Generation++
		if s.Generation == 0 {
			return false, errors.New("password generation exhausted")
		}
		for id, r := range s.Records {
			r.PassGeneration = 0
			storeRecord(s, id, r)
		}
		return true, nil
	})
}

// VerifyPassword persists a PASS only for the authenticated caller's key. A
// source-wide budget bounds expensive guesses even across newly generated IDs.
func (p *Policy) VerifyPassword(id, password string) error {
	id, valid := canonical(id)
	if !valid || len(password) == 0 || len(password) > 1024 {
		return ErrPassword
	}
	p.mu.Lock()
	if p.lock == nil {
		p.mu.Unlock()
		return fs.ErrClosed
	}
	s := p.state
	decision := s.decide(id)
	if decision != NeedPassword {
		p.mu.Unlock()
		if decision == Allowed {
			return nil
		}
		return fs.ErrPermission
	}
	now := time.Now()
	if now.Sub(p.attempts[p.nextAttempt]) < 5*time.Second {
		p.mu.Unlock()
		return ErrThrottled
	}
	p.attempts[p.nextAttempt] = now
	p.nextAttempt = (p.nextAttempt + 1) % len(p.attempts)
	p.mu.Unlock()
	hash, err := derive(password, s.Salt)
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare(hash, s.Verifier) != 1 {
		return ErrPassword
	}
	return p.change(func(current *state) (bool, error) {
		if current.Generation != s.Generation {
			return false, ErrPassword
		}
		switch current.decide(id) {
		case Allowed:
			return false, nil
		case NeedPassword:
			r := current.Records[id]
			r.PassGeneration = current.Generation
			current.Records[id] = r
			return true, nil
		default:
			return false, fs.ErrPermission
		}
	})
}

func (p *Policy) Close() error {
	p.writer.Lock()
	defer p.writer.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.lock == nil {
		return nil
	}
	for req := range p.active {
		req.cancel(ErrRevoked)
	}
	clear(p.active)
	err := p.lock.Close()
	p.lock = nil
	return err
}
