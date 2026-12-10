package exchange

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"syscall"
)

// StatusError is an HTTP response received from the authenticated peer.
type StatusError struct{ StatusCode int }

func (e *StatusError) Error() string { return fmt.Sprintf("peer returned HTTP %d", e.StatusCode) }

// ErrLink identifies a socket failure or an interrupted HTTP response frame.
// Local storage, authentication, malformed payloads and checksum failures have
// separate error paths. An operation's own cancellation takes precedence.
var ErrLink = errors.New("peer connection interrupted")

// ErrRevoked means the authenticated source actively withdrew permission for
// this read. A caller can keep its partial and retry after access is restored.
var ErrRevoked = errors.New("source authorization revoked")

func (c *Client) do(req *http.Request) (*http.Response, error) {
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, classifyLink(req.Context(), err)
	}
	resp.Body = &linkBody{resp.Body, req.Context()}
	return resp, nil
}

type linkBody struct {
	io.ReadCloser
	ctx context.Context
}

func (b *linkBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	// A clean HTTP message ends in EOF. Its business payload may still be
	// short or malformed. Only surface transport failures from this layer.
	if err != nil && err != io.EOF {
		err = classifyLink(b.ctx, err)
	}
	return n, err
}

func classifyLink(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, context.Canceled) {
		return err
	}
	var timer net.Error
	// EOF from Do means no HTTP response was obtained. Actual certificate
	// validation and TLS alert errors propagate separately.
	if errors.As(err, &timer) && timer.Timeout() || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: %w", ErrLink, err)
	}
	var op *net.OpError
	var errno syscall.Errno
	var dns *net.DNSError
	if errors.As(err, &op) && (op.Op == "dial" || op.Op == "read" || op.Op == "write") &&
		(errors.As(op.Err, &errno) || errors.As(op.Err, &dns) || errors.Is(op.Err, net.ErrClosed)) {
		return fmt.Errorf("%w: %w", ErrLink, err)
	}
	return err
}
