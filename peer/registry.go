package peer

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"

	"faxcaelestis/identity"
)

// Registry binds a verified peer key to its own handler on a shared listener.
// Registrations are in memory. Removing and registering a pin again creates a
// new registration, even if the same handler is supplied.
type Registry struct {
	device *identity.Device
	mu     sync.Mutex
	peers  map[string]*registration
}

type registration struct {
	pin     string
	handler http.Handler
	streams map[*registeredConn]struct{}
}

func NewRegistry(device *identity.Device) (*Registry, error) {
	if device == nil || device.Fingerprint() == "" {
		return nil, errors.New("registry requires a device identity")
	}
	return &Registry{device: device, peers: make(map[string]*registration)}, nil
}

// Register authorizes one out-of-band pin. Revoke an existing registration
// before replacing its handler. A registry accepts at most 32 peers.
func (r *Registry) Register(pin string, h http.Handler) error {
	if h == nil {
		return errors.New("peer handler is required")
	}
	if _, err := r.device.TLSConfig(pin, true, "http/1.1"); err != nil {
		return err
	}
	pin = strings.ToLower(pin)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.peers[pin] != nil {
		return errors.New("peer already registered")
	}
	if len(r.peers) >= 32 {
		return errors.New("peer registration limit reached")
	}
	r.peers[pin] = &registration{pin: pin, handler: h, streams: make(map[*registeredConn]struct{})}
	return nil
}

// Revoke invalidates the registration before closing its authenticated streams.
// Other devices and their existing requests are unaffected.
func (r *Registry) Revoke(pin string) {
	r.mu.Lock()
	entry := r.peers[strings.ToLower(pin)]
	var streams []*registeredConn
	if entry != nil {
		delete(r.peers, entry.pin)
		for c := range entry.streams {
			streams = append(streams, c)
		}
	}
	r.mu.Unlock()
	for _, c := range streams {
		_ = c.Close()
	}
}

type registeredConn struct {
	net.Conn
	registry *Registry
	// Both fields are guarded by registry.mu.
	entry  *registration
	closed bool
}

func (c *registeredConn) Close() error {
	r := c.registry
	r.mu.Lock()
	c.closed = true
	if c.entry != nil {
		delete(c.entry.streams, c)
	}
	r.mu.Unlock()
	return c.Conn.Close()
}

// Take an immutable snapshot at ClientHello. Pin + ALPN verification runs
// first. A registration change during the handshake cannot bind an old stream
// to a newly registered handler for the same key.
func (c *registeredConn) config(*tls.ClientHelloInfo) (*tls.Config, error) {
	r := c.registry
	r.mu.Lock()
	pins := make([]string, 0, len(r.peers))
	entries := make(map[string]*registration, len(r.peers))
	for pin, entry := range r.peers {
		pins = append(pins, pin)
		entries[pin] = entry
	}
	r.mu.Unlock()
	cfg, err := r.device.TLSConfigForPeers(pins, true, "http/1.1")
	if err != nil {
		return nil, err
	}
	verify := cfg.VerifyConnection
	cfg.VerifyConnection = func(state tls.ConnectionState) error {
		if err := verify(state); err != nil {
			return err
		}
		sum := sha256.Sum256(state.PeerCertificates[0].RawSubjectPublicKeyInfo)
		pin := hex.EncodeToString(sum[:])
		entry := entries[pin]
		r.mu.Lock()
		defer r.mu.Unlock()
		if c.closed || entry == nil || r.peers[pin] != entry {
			return errors.New("peer registration expired")
		}
		c.entry = entry
		entry.streams[c] = struct{}{}
		return nil
	}
	return cfg, nil
}

type registryListener struct {
	net.Listener
	registry *Registry
}

func (l registryListener) Accept() (net.Conn, error) {
	raw, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	c := &registeredConn{Conn: raw, registry: l.registry}
	return tls.Server(c, &tls.Config{MinVersion: tls.VersionTLS13, GetConfigForClient: c.config}), nil
}

type registryConnKey struct{}

// ServeRegistry owns l. Each HTTP request is dispatched by the registration
// bound to its TLS connection. This uses the same wire protocol as Serve.
func ServeRegistry(ctx context.Context, l net.Listener, r *Registry) error {
	if l == nil {
		return errors.New("peer listener is required")
	}
	defer l.Close()
	if r == nil || r.device == nil {
		return errors.New("registry is required")
	}
	s := newServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		c := req.Context().Value(registryConnKey{}).(*registeredConn)
		r.mu.Lock()
		entry := c.entry
		authorized := !c.closed && entry != nil && r.peers[entry.pin] == entry
		r.mu.Unlock()
		if !authorized {
			http.Error(w, "peer registration expired", http.StatusForbidden)
			return
		}
		entry.handler.ServeHTTP(w, req)
	}))
	s.ConnContext = func(ctx context.Context, conn net.Conn) context.Context {
		c := conn.(*tls.Conn).NetConn().(*registeredConn)
		return context.WithValue(ctx, registryConnKey{}, c)
	}
	limited := &cappedListener{Listener: l, slots: make(chan struct{}, 32), done: make(chan struct{})}
	return serveHTTP(ctx, registryListener{limited, r}, s)
}
