package peer

import (
	"net"
	"sync"
	"time"
)

// Each blocked write eventually releases its socket. TLS and HTTP can impose
// tighter absolute deadlines (e.g. during their handshakes).
type writeBoundConn struct {
	net.Conn
	mu       sync.Mutex
	deadline time.Time
}

func (c *writeBoundConn) SetWriteDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deadline = t
	return c.Conn.SetWriteDeadline(t)
}
func (c *writeBoundConn) SetDeadline(t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deadline = t
	return c.Conn.SetDeadline(t)
}
func (c *writeBoundConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	deadline := time.Now().Add(45 * time.Second)
	if !c.deadline.IsZero() && c.deadline.Before(deadline) {
		deadline = c.deadline
	}
	err := c.Conn.SetWriteDeadline(deadline)
	c.mu.Unlock()
	if err != nil {
		return 0, err
	}
	return c.Conn.Write(p)
}
