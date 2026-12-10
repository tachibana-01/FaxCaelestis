package discovery

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"net"
	"net/netip"
	"slices"
)

// A public query is padded to the size of one response, so responding never
// amplifies a datagram. Neither message contains a name or resource metadata.
const publicPacketSize = 23 + sha256.Size

// Candidate is an untrusted LAN hint. It grants neither presence nor access.
type Candidate struct {
	Fingerprint string
	Address     string // numeric IPv4 host:port from the responding packet
}

// Advertise replies to public and known-pin queries for a TCP4 endpoint on
// iface until cancelled. Pass the bound listener's actual TCPAddr.
func Advertise(ctx context.Context, iface *net.Interface, listener *net.TCPAddr, fingerprint string) error {
	l, err := selectLink(iface)
	if err != nil {
		return err
	}
	return (IPv4Link{*iface, l}).Advertise(ctx, listener, fingerprint)
}

func (v IPv4Link) Advertise(ctx context.Context, listener *net.TCPAddr, fingerprint string) error {
	if listener == nil {
		return errors.New("a bound TCP4 endpoint is required")
	}
	if err := v.local.validateListener(listener.IP); err != nil {
		return err
	}
	return announce(ctx, &v.Interface, v.local, listener.Port, fingerprint, true)
}

// Browse collects candidates on one interface without needing their IDs in
// advance. Multiple routes can claim the same ID. Verify each before use.
func Browse(ctx context.Context, iface *net.Interface) ([]Candidate, error) {
	l, err := selectLink(iface)
	if err != nil {
		return nil, err
	}
	return browse(ctx, l)
}
func (v IPv4Link) Browse(ctx context.Context) ([]Candidate, error) {
	return browse(ctx, v.local)
}
func browse(ctx context.Context, l link) ([]Candidate, error) {
	var nonce [16]byte
	rand.Read(nonce[:])
	p := publicPacket(queryKind, nonce, 0, nil)
	found, err := scan(ctx, l, p[:], 32, func(l link, b []byte, src netip.Addr) (Candidate, bool) {
		return publicEndpoint(l, nonce, b, src)
	})
	slices.SortFunc(found, func(a, b Candidate) int {
		return cmp.Or(cmp.Compare(a.Fingerprint, b.Fingerprint), cmp.Compare(a.Address, b.Address))
	})
	return found, err
}

func publicPacket(kind byte, nonce [16]byte, port uint16, fingerprint []byte) [publicPacketSize]byte {
	var b [publicPacketSize]byte
	copy(b[:4], "FCp1")
	b[4] = kind
	copy(b[5:21], nonce[:])
	binary.BigEndian.PutUint16(b[21:23], port)
	copy(b[23:], fingerprint)
	return b
}

func publicEndpoint(l link, nonce [16]byte, b []byte, src netip.Addr) (Candidate, bool) {
	if len(b) != publicPacketSize || string(b[:4]) != "FCp1" || b[4] != replyKind ||
		!bytes.Equal(nonce[:], b[5:21]) || !l.host(src) {
		return Candidate{}, false
	}
	port := binary.BigEndian.Uint16(b[21:23])
	if port == 0 {
		return Candidate{}, false
	}
	return Candidate{hex.EncodeToString(b[23:]), netip.AddrPortFrom(src.Unmap(), port).String()}, true
}
