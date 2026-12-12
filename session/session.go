// Package session manages reusable authenticated routes to one explicitly trusted
// peer. A route is a source of byte streams; transport addresses never identify peers.
package session

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"faxcaelestis/batch"
	"faxcaelestis/catalog"
	"faxcaelestis/exchange"
	"faxcaelestis/identity"
	"faxcaelestis/peer"
)

var (
	ErrClosed        = errors.New("peer session closed")
	ErrNoRoute       = errors.New("no routes to peer")
	ErrRoutesChanged = errors.New("peer routes changed")
)

// Dial returns a fresh stream and must honor cancellation. Return exchange.ErrLink
// (or a wrapped socket error) for transient adapter failures eligible for failover.
type Route struct {
	Name string
	Dial func(context.Context) (net.Conn, error)
}

// TCP works with reachable IPv4, IPv6 and host:port names on any IP interface.
func TCP(address string) Route {
	d := new(net.Dialer)
	return Route{Name: address, Dial: func(ctx context.Context) (net.Conn, error) { return d.DialContext(ctx, "tcp", address) }}
}

type routeClient struct {
	name      string
	transport *http.Client
	files     *exchange.Client
}

type routeSet struct {
	ctx     context.Context
	cancel  context.CancelCauseFunc
	clients []routeClient
	mu      sync.Mutex
	opening sync.WaitGroup
	streams map[*stream]struct{}
}

// Track raw streams while net/http owns them, including detached dials and
// TLS handshakes that may outlive the request that started them.
type stream struct {
	net.Conn
	set  *routeSet
	once sync.Once
	err  error
}

func (c *stream) Close() error {
	c.once.Do(func() {
		c.err = c.Conn.Close()
		c.set.mu.Lock()
		delete(c.set.streams, c)
		c.set.mu.Unlock()
	})
	return c.err
}

func (r *routeSet) dial(ctx context.Context, route Route) (net.Conn, error) {
	r.mu.Lock()
	if cause := context.Cause(r.ctx); cause != nil {
		r.mu.Unlock()
		return nil, cause
	}
	r.opening.Add(1)
	r.mu.Unlock()
	defer r.opening.Done()
	live, end := linked(ctx, r.ctx)
	defer end()
	raw, err := route.Dial(live)
	if err != nil {
		if raw != nil {
			raw.Close()
		}
		return nil, err
	}
	if raw == nil {
		return nil, errors.New("route returned a nil stream")
	}
	c := &stream{Conn: raw, set: r}
	r.mu.Lock()
	if cause := context.Cause(r.ctx); cause != nil {
		r.mu.Unlock()
		raw.Close()
		return nil, cause
	}
	r.streams[c] = struct{}{}
	r.mu.Unlock()
	return c, nil
}

func (r *routeSet) retire(cause error) {
	r.mu.Lock()
	r.cancel(cause)
	streams := make([]*stream, 0, len(r.streams))
	for c := range r.streams {
		streams = append(streams, c)
	}
	r.mu.Unlock()
	for _, c := range streams {
		c.Close()
	}
	for _, c := range r.clients {
		c.transport.CloseIdleConnections()
	}
	r.opening.Wait()
}

// State describes this local host's observations. LastSuccess is historical;
// only an authenticated operation demonstrates reachability at a point in time.
type State struct {
	Closed        bool
	Active        int
	Routes        []string
	LastSuccess   string
	LastSuccessAt time.Time
	LastFailure   error
	LastFailureAt time.Time
}

type Session struct {
	device    *identity.Device
	pin       string
	mu        sync.Mutex
	routes    *routeSet
	preferred int
	state     State
	wake      chan struct{}
	done      chan struct{}
	retiring  int
	finished  bool
}

// New holds no open sockets until the first operation. Zero routes is valid.
func New(d *identity.Device, pin string, routes ...Route) (*Session, error) {
	if d == nil {
		return nil, errors.New("missing local identity")
	}
	pin = strings.ToLower(pin)
	if len(routes) == 0 {
		if _, err := d.TLSConfig(pin, false, "http/1.1"); err != nil {
			return nil, err
		}
	}
	s := &Session{device: d, pin: pin, done: make(chan struct{})}
	if err := s.SetRoutes(routes...); err != nil {
		return nil, err
	}
	return s, nil
}

// linked preserves the operation's deadline and values and cancels when either
// it or the route set ends (including a dial detached by net/http for pooling).
func linked(parent, life context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(parent)
	stop := context.AfterFunc(life, func() { cancel(context.Cause(life)) })
	if err := context.Cause(life); err != nil {
		cancel(err)
	}
	return ctx, func() { stop(); cancel(context.Canceled) }
}

// SetRoutes atomically replaces the candidate streams, canceling operations on
// the old set. A rejected replacement leaves all existing routes intact.
func (s *Session) SetRoutes(routes ...Route) error {
	const maxRoutes = 16
	if len(routes) > maxRoutes {
		return fmt.Errorf("at most %d routes per peer", maxRoutes)
	}
	seen := make(map[string]bool, len(routes))
	for _, r := range routes {
		if r.Dial == nil || strings.TrimSpace(r.Name) == "" || len(r.Name) > 256 || seen[r.Name] {
			return errors.New("missing or duplicate route")
		}
		seen[r.Name] = true
	}
	ctx, stop := context.WithCancelCause(context.Background())
	next := &routeSet{ctx: ctx, cancel: stop, streams: make(map[*stream]struct{})}
	for _, r := range routes {
		h, err := peer.HTTPClientWithDial(s.device, s.pin, func(dialCtx context.Context) (net.Conn, error) {
			return next.dial(dialCtx, r)
		})
		if err != nil {
			next.retire(err)
			return err
		}
		c, err := exchange.NewPeerClient("https://peer.invalid", h, s.pin)
		if err != nil {
			next.retire(err)
			return err
		}
		next.clients = append(next.clients, routeClient{r.Name, h, c})
	}
	s.mu.Lock()
	if s.state.Closed {
		s.mu.Unlock()
		next.retire(ErrClosed)
		return ErrClosed
	}
	old := s.routes
	if old != nil {
		s.retiring++
	}
	s.routes = next
	s.preferred = 0
	s.signal()
	s.mu.Unlock()
	if old != nil {
		s.retire(old, ErrRoutesChanged)
	}
	return nil
}

// Observe atomically returns a snapshot and a coalesced change notification.
// Read another snapshot after notification. The channel is nil after shutdown.
func (s *Session) Observe() (State, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.state
	for _, c := range s.routes.clients {
		state.Routes = append(state.Routes, c.name)
	}
	if s.wake == nil && !s.finished {
		s.wake = make(chan struct{})
	}
	return state, s.wake
}

func (s *Session) signal() {
	if !s.finished && s.state.Closed && s.state.Active == 0 && s.retiring == 0 {
		s.finished = true
		close(s.done)
	}
	if s.wake != nil {
		close(s.wake)
		s.wake = nil
	}
}

// Close starts cancellation without blocking the caller. Done closes when
// accepted operations, outstanding adapter dials and stream teardown finish.
func (s *Session) Close() {
	s.mu.Lock()
	if s.state.Closed {
		s.mu.Unlock()
		return
	}
	s.state.Closed = true
	s.retiring++
	plan := s.routes
	s.signal()
	s.mu.Unlock()
	s.retire(plan, ErrClosed)
}

func (s *Session) retire(plan *routeSet, cause error) {
	// A caller can change routes from inside an adapter or progress callback.
	// Waiting here for that same callback to unwind would deadlock.
	plan.cancel(cause)
	go func() {
		plan.retire(cause)
		s.mu.Lock()
		s.retiring--
		s.signal()
		s.mu.Unlock()
	}()
}
func (s *Session) Done() <-chan struct{} { return s.done }

func (s *Session) run(ctx context.Context, op func(context.Context, *exchange.Client) error) (result error) {
	var successful *routeSet
	var index int
	s.mu.Lock()
	if s.state.Closed {
		s.mu.Unlock()
		return ErrClosed
	}
	s.state.Active++
	s.signal()
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if successful != nil {
			s.state.LastSuccess = successful.clients[index].name
			s.state.LastSuccessAt = time.Now()
			if s.routes == successful {
				s.preferred = index
			}
		} else if result != nil {
			s.state.LastFailure = result
			s.state.LastFailureAt = time.Now()
		}
		s.state.Active--
		s.signal()
		s.mu.Unlock()
	}()
	// Bound work even if the host continually reports different interfaces.
	for reload := 0; reload < 4; reload++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		s.mu.Lock()
		routes, start, closed := s.routes, s.preferred, s.state.Closed
		s.mu.Unlock()
		if closed {
			return ErrClosed
		}
		if len(routes.clients) == 0 {
			return ErrNoRoute
		}
		live, stop := linked(ctx, routes.ctx)
		var last error
		for i := range routes.clients {
			index = (start + i) % len(routes.clients)
			c := routes.clients[index]
			err := op(live, c.files)
			if err == nil {
				stop()
				successful = routes
				return nil
			}
			var partial *batch.PartialTreeError
			if errors.As(err, &partial) {
				stop()
				return err // preserve the retained path, including on host cancellation.
			}
			if ctx.Err() != nil {
				stop()
				return ctx.Err()
			}
			if routes.ctx.Err() != nil && (errors.Is(err, context.Canceled) || errors.Is(err, exchange.ErrLink) || errors.Is(err, ErrClosed) || errors.Is(err, ErrRoutesChanged)) {
				break
			}
			last = fmt.Errorf("route %q: %w", c.name, err)
			if !errors.Is(err, exchange.ErrLink) {
				stop()
				return last
			}
		}
		stop()
		if routes.ctx.Err() == nil {
			return last
		}
	}
	return ErrRoutesChanged
}

func (s *Session) List(ctx context.Context, path string) (entries []catalog.Entry, err error) {
	err = s.run(ctx, func(live context.Context, c *exchange.Client) error {
		var e error
		entries, e = c.List(live, path)
		return e
	})
	return
}
func (s *Session) Info(ctx context.Context) (info exchange.Info, err error) {
	err = s.run(ctx, func(live context.Context, c *exchange.Client) error {
		var e error
		info, e = c.Info(live)
		return e
	})
	return
}

// Pull resumes a verified prefix across routes using the trusted peer's stable
// fingerprint. maxBytes applies to the entire file, including any saved prefix.
func (s *Session) Pull(ctx context.Context, path, dest string, maxBytes int64, progress func(int64, int64)) error {
	return s.PullWithCandidate(ctx, path, dest, maxBytes, "", progress)
}

// PullWithCandidate revalidates a possible local copy against this same
// authenticated source. A missing or stale copy uses the usual transfer.
func (s *Session) PullWithCandidate(ctx context.Context, path, dest string, maxBytes int64, candidate string, progress func(int64, int64)) error {
	return s.PullAs(ctx, path, dest, maxBytes, candidate, "", progress)
}

// PullAs changes only the publication name after a local conflict. Prefix
// verification, authorization and fallback routes are identical to Pull.
func (s *Session) PullAs(ctx context.Context, path, dest string, maxBytes int64, candidate, resumeName string, progress func(int64, int64)) error {
	return s.run(ctx, func(live context.Context, c *exchange.Client) error {
		return c.PullAs(live, path, dest, maxBytes, candidate, resumeName, progress)
	})
}

// PullTree can change routes before receiving file data. Once a directory
// has retained bytes it returns a PartialTreeError for the caller to manage.
func (s *Session) PullTree(ctx context.Context, path, dest string, maxBytes int64, workers int) error {
	return s.PullTreeProgress(ctx, path, dest, maxBytes, workers, nil)
}

func (s *Session) PullTreeProgress(ctx context.Context, path, dest string, maxBytes int64, workers int, progress func(int64, int64)) error {
	return s.run(ctx, func(live context.Context, c *exchange.Client) error {
		return batch.PullTreeProgress(live, c, path, dest, maxBytes, workers, progress)
	})
}
