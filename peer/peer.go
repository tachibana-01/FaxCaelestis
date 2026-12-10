// Package peer establishes pinned TLS channels for a single device pair.
package peer

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"sync"
	"time"

	"faxcaelestis/identity"
)

const offerProtocol = "faxcaelestis-offer/1"
const handshakeTimeout = 10 * time.Second

func newServer(handler http.Handler) *http.Server {
	return &http.Server{Handler: handler, ReadHeaderTimeout: handshakeTimeout, IdleTimeout: 90 * time.Second,
		MaxHeaderBytes: 16 << 10, ErrorLog: log.New(io.Discard, "", 0)}
}

// Serve takes ownership of l and closes current requests when ctx is canceled.
func Serve(ctx context.Context, l net.Listener, d *identity.Device, pin string, handler http.Handler) error {
	if l == nil {
		return errors.New("peer listener is required")
	}
	defer l.Close()
	if handler == nil {
		return errors.New("peer handler is required")
	}
	cfg, err := d.TLSConfig(pin, true, "http/1.1")
	if err != nil {
		return err
	}
	limit := &cappedListener{Listener: l, slots: make(chan struct{}, 32), done: make(chan struct{})}
	return serve(ctx, tls.NewListener(limit, cfg), handler)
}

func serve(ctx context.Context, l net.Listener, handler http.Handler) error {
	return serveHTTP(ctx, l, newServer(handler))
}

func serveHTTP(ctx context.Context, l net.Listener, s *http.Server) error {
	live, cancel := context.WithCancel(ctx)
	s.BaseContext = func(net.Listener) context.Context { return live }
	stop := context.AfterFunc(ctx, func() { _ = s.Close() })
	defer func() {
		stop()
		cancel()
		// A transport can disappear while existing requests are still running.
		_ = s.Close()
	}()
	err := s.Serve(l)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

type cappedListener struct {
	net.Listener
	slots chan struct{}
	done  chan struct{}
	once  sync.Once
}

func (l *cappedListener) Accept() (net.Conn, error) {
	select {
	case l.slots <- struct{}{}:
	case <-l.done:
		return nil, net.ErrClosed
	}
	c, err := l.Listener.Accept()
	if err != nil {
		<-l.slots
		return nil, err
	}
	return &trackedConn{Conn: &writeBoundConn{Conn: c}, closed: func() { <-l.slots }}, nil
}
func (l *cappedListener) Close() error {
	l.once.Do(func() { close(l.done) })
	return l.Listener.Close()
}

type trackedConn struct {
	net.Conn
	once   sync.Once
	closed func()
}

func (c *trackedConn) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.closed)
	return err
}

// HTTPClient reuses authenticated HTTP/1.1 connections between operations.
func HTTPClient(d *identity.Device, pin string) (*http.Client, error) {
	cfg, err := d.TLSConfig(pin, false, "http/1.1")
	if err != nil {
		return nil, err
	}
	tr := transport()
	tr.TLSClientConfig = cfg
	return &http.Client{Transport: tr, CheckRedirect: noRedirect}, nil
}

// HTTPClientWithDial uses a selected peer's ordered byte streams instead of TCP.
// The HTTPS origin is a logical identifier and is never resolved. dial must
// honor its bounded context and transfer ownership of each successful net.Conn.
// Every new stream completes the same pinned TLS handshake as HTTPClient.
func HTTPClientWithDial(d *identity.Device, pin string, dial func(context.Context) (net.Conn, error)) (*http.Client, error) {
	if dial == nil {
		return nil, errors.New("peer dialer is required")
	}
	h, err := HTTPClient(d, pin)
	if err != nil {
		return nil, err
	}
	h.Transport.(*http.Transport).DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		attempt, cancel := context.WithTimeout(ctx, handshakeTimeout)
		defer cancel()
		conn, err := dial(attempt)
		if err == nil {
			err = attempt.Err()
		}
		if err != nil && conn != nil {
			_ = conn.Close()
			return nil, err
		}
		return conn, err
	}
	return h, nil
}

type rejectPlaintext struct{}

func (rejectPlaintext) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Body != nil {
		_ = r.Body.Close()
	}
	return nil, errors.New("peer requests require HTTPS")
}

func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
func transport() *http.Transport {
	tr := &http.Transport{DialContext: (&net.Dialer{Timeout: handshakeTimeout, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout: handshakeTimeout, IdleConnTimeout: 60 * time.Second, MaxConnsPerHost: 8,
		MaxIdleConnsPerHost: 4, ResponseHeaderTimeout: 30 * time.Second, MaxResponseHeaderBytes: 16 << 10, DisableCompression: true}
	tr.RegisterProtocol("http", rejectPlaintext{})
	return tr
}

// Offer dials a receiver and serves the same read-only catalog on the authenticated
// connection. Completion means the receiver disconnected; no deletion is implied.
func Offer(ctx context.Context, addr string, d *identity.Device, pin string, h http.Handler) error {
	raw, err := (&net.Dialer{Timeout: handshakeTimeout}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	return OfferOn(ctx, raw, d, pin, h)
}

// OfferOn takes ownership of an ordered stream (direct or relayed). The peer
// must prove its pinned key inside the stream before receiving any catalog data.
func OfferOn(ctx context.Context, raw net.Conn, d *identity.Device, pin string, h http.Handler) error {
	if raw == nil {
		return errors.New("peer stream is required")
	}
	defer raw.Close()
	if h == nil {
		return errors.New("peer handler is required")
	}
	cfg, err := d.TLSConfig(pin, false, offerProtocol)
	if err != nil {
		return err
	}
	conn := tls.Client(raw, cfg)
	hs, cancel := context.WithTimeout(ctx, handshakeTimeout)
	err = conn.HandshakeContext(hs)
	cancel()
	if err != nil {
		return err
	}
	done := make(chan struct{})
	c := &trackedConn{Conn: &writeBoundConn{Conn: conn}, closed: func() { close(done) }}
	l := &oneListener{c: c, done: done, addr: c.LocalAddr()}
	defer c.Close()
	err = serve(ctx, l, h)
	if errors.Is(err, net.ErrClosed) && ctx.Err() == nil {
		return nil
	}
	return err
}

type oneListener struct {
	c         net.Conn
	done      <-chan struct{}
	addr      net.Addr
	delivered bool
}

func (l *oneListener) Accept() (net.Conn, error) {
	if !l.delivered {
		l.delivered = true
		return l.c, nil
	}
	<-l.done
	return nil, net.ErrClosed
}
func (l *oneListener) Close() error   { return l.c.Close() }
func (l *oneListener) Addr() net.Addr { return l.addr }

// Receive accepts an outbound offer. The returned client's URL hostname is an
// application identifier only. Its dialer can use precisely the accepted socket.
// closeSession must be called, including when the receiver cancels mid-transfer.
func Receive(ctx context.Context, l net.Listener, d *identity.Device, pin string) (client *http.Client, closeSession func(), err error) {
	if l == nil {
		return nil, nil, errors.New("offer listener is required")
	}
	cfg, err := d.TLSConfig(pin, true, offerProtocol)
	if err != nil {
		return nil, nil, err
	}
	stop := context.AfterFunc(ctx, func() { _ = l.Close() })
	defer stop()
	for {
		raw, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil, nil, ctx.Err()
			}
			return nil, nil, err
		}
		client, closeSession, err := receiveOn(ctx, raw, cfg)
		if err != nil {
			if ctx.Err() != nil {
				return nil, nil, ctx.Err()
			}
			continue
		}
		return client, closeSession, nil
	}
}

// ReceiveOn authenticates an incoming offer over an already established stream.
// It closes raw on failure. On success the caller owns the returned close function.
func ReceiveOn(ctx context.Context, raw net.Conn, d *identity.Device, pin string) (*http.Client, func(), error) {
	if raw == nil {
		return nil, nil, errors.New("offer stream is required")
	}
	cfg, err := d.TLSConfig(pin, true, offerProtocol)
	if err != nil {
		raw.Close()
		return nil, nil, err
	}
	return receiveOn(ctx, raw, cfg)
}

func receiveOn(ctx context.Context, raw net.Conn, cfg *tls.Config) (*http.Client, func(), error) {
	conn := tls.Server(raw, cfg)
	hs, cancel := context.WithTimeout(ctx, handshakeTimeout)
	err := conn.HandshakeContext(hs)
	cancel()
	if err != nil {
		raw.Close()
		return nil, nil, err
	}
	tr := transport()
	tr.MaxConnsPerHost = 1
	var mu sync.Mutex
	used := false
	tr.DialTLSContext = func(context.Context, string, string) (net.Conn, error) {
		mu.Lock()
		defer mu.Unlock()
		if used {
			return nil, errors.New("offer disconnected; start a new offer")
		}
		used = true
		return conn, nil
	}
	return &http.Client{Transport: tr, CheckRedirect: noRedirect}, func() { _ = raw.Close(); tr.CloseIdleConnections() }, nil
}
