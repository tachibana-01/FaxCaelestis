// Package discovery locates devices on an explicitly selected IPv4 link.
// UDP results are address hints. A Probe verifies identity and reachability over TLS.
package discovery

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"syscall"
	"time"
)

const (
	// The group is in RFC 2365 IPv4 Local Scope. Both directions use TTL 1.
	groupAddress = "239.255.73.51:47351"
	packetSize   = 39
	queryKind    = 1
	replyKind    = 2
)

var group = net.UDPAddrFromAddrPort(netip.MustParseAddrPort(groupAddress))

type link struct {
	addr netip.Addr
	net  netip.Prefix
}

// IPv4Link is one usable address obtained from the operating system. Mobile
// hosts may obtain the prefix from platform APIs when netlink is unavailable.
type IPv4Link struct {
	net.Interface
	local link
}

func NewIPv4Link(iface net.Interface, prefix netip.Prefix) (IPv4Link, error) {
	if iface.Index <= 0 || iface.Flags&net.FlagUp == 0 || !prefix.Addr().Is4() || prefix.Bits() <= 0 {
		return IPv4Link{}, errors.New("select an active IPv4 interface")
	}
	l := link{prefix.Addr(), prefix.Masked()}
	if !l.host(l.addr) {
		return IPv4Link{}, errors.New("invalid IPv4 interface address")
	}
	return IPv4Link{iface, l}, nil
}

func (v IPv4Link) Address() netip.Addr { return v.local.addr }
func (v IPv4Link) PrefixBits() int     { return v.local.net.Bits() }

func selectLink(iface *net.Interface) (link, error) {
	if iface == nil || iface.Index <= 0 || iface.Flags&net.FlagUp == 0 {
		return link{}, errors.New("select an active IPv4 interface")
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return link{}, err
	}
	for _, addr := range addrs {
		prefix, err := netip.ParsePrefix(addr.String())
		if err == nil {
			if v, e := NewIPv4Link(*iface, prefix); e == nil {
				return v.local, nil
			}
		}
	}
	return link{}, errors.New("selected interface has no usable IPv4 address")
}

// ValidateListener checks a bound TCP4 socket's actual IP before advertising
// it on iface. A wildcard listener can accept connections to any local IPv4.
func ValidateListener(iface *net.Interface, ip net.IP) error {
	l, err := selectLink(iface)
	if err != nil {
		return err
	}
	return l.validateListener(ip)
}
func (l link) validateListener(ip net.IP) error {
	addr, ok := netip.AddrFromSlice(ip)
	addr = addr.Unmap()
	if !ok || !addr.Is4() || (!addr.IsUnspecified() && addr != l.addr) {
		return errors.New("TCP4 listener must bind the discovery interface address or 0.0.0.0")
	}
	return nil
}

func (l link) host(addr netip.Addr) bool {
	addr = addr.Unmap()
	if !addr.Is4() || !l.net.Contains(addr) || addr.IsLoopback() != l.addr.IsLoopback() {
		return false
	}
	raw := addr.As4()
	if raw[0] == 0 || raw[0] >= 224 {
		return false
	}
	// /31 point-to-point links have two usable host addresses.
	if l.net.Bits() < 31 {
		mask := ^uint32(0) >> l.net.Bits()
		host := binary.BigEndian.Uint32(raw[:]) & mask
		return host != 0 && host != mask
	}
	return true
}

func pinBytes(pin string) ([]byte, error) {
	if len(pin) != sha256.Size*2 {
		return nil, errors.New("expected a 64-digit hexadecimal SHA-256 fingerprint")
	}
	return hex.DecodeString(pin)
}

// The tag scopes a lookup to one known public fingerprint without placing a
// constant identifier on the LAN. Anyone knowing the pin can generate tags.
func packet(key []byte, kind byte, nonce [16]byte, port uint16) [packetSize]byte {
	var p [packetSize]byte
	copy(p[:4], "FCd1")
	p[4] = kind
	copy(p[5:21], nonce[:])
	binary.BigEndian.PutUint16(p[21:23], port)
	mac := hmac.New(sha256.New, key)
	mac.Write(p[:23])
	copy(p[23:], mac.Sum(nil))
	return p
}

func localSocket(l link) (*net.UDPConn, error) {
	return net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(l.addr, 0)))
}

func socketOptions(conn *net.UDPConn, addr netip.Addr, multicast bool) error {
	raw, err := conn.SyscallConn()
	if err != nil {
		return err
	}
	var optionErr error
	err = raw.Control(func(fd uintptr) {
		s := socketFD(fd)
		if !multicast {
			optionErr = syscall.SetsockoptInt(s, syscall.IPPROTO_IP, syscall.IP_TTL, 1)
			return
		}
		optionErr = syscall.SetsockoptInet4Addr(s, syscall.IPPROTO_IP, syscall.IP_MULTICAST_IF, addr.As4())
		if optionErr == nil {
			optionErr = syscall.SetsockoptInt(s, syscall.IPPROTO_IP, syscall.IP_MULTICAST_TTL, 1)
		}
		if optionErr == nil {
			optionErr = syscall.SetsockoptInt(s, syscall.IPPROTO_IP, syscall.IP_MULTICAST_LOOP, 1)
		}
	})
	return errors.Join(err, optionErr)
}

// Announce answers targeted probes until ctx is cancelled. It advertises the
// caller's listening TCP port on the first usable IPv4 subnet of iface.
func Announce(ctx context.Context, iface *net.Interface, port int, fingerprint string) error {
	l, err := selectLink(iface)
	if err != nil {
		return err
	}
	return announce(ctx, iface, l, port, fingerprint, false)
}

func announce(ctx context.Context, iface *net.Interface, l link, port int, fingerprint string, public bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if port < 1 || port > 65535 {
		return errors.New("invalid advertised TCP port")
	}
	key, err := pinBytes(fingerprint)
	if err != nil {
		return err
	}
	listener, err := net.ListenMulticastUDP("udp4", iface, group)
	if err != nil {
		return err
	}
	defer listener.Close()
	if err := socketOptions(listener, l.addr, true); err != nil {
		return err
	}
	sender, err := localSocket(l)
	if err != nil {
		return err
	}
	defer sender.Close()
	if err := socketOptions(sender, l.addr, false); err != nil {
		return err
	}
	stop := context.AfterFunc(ctx, func() { listener.Close(); sender.Close() })
	defer stop()
	var input [65535]byte // also handles oversized UDP messages on Windows
	var nextReply time.Time
	var nextCheck time.Time
	for {
		n, source, err := listener.ReadFromUDPAddrPort(input[:])
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		now := time.Now()
		if n < 21 || source.Port() == 0 || !l.host(source.Addr()) ||
			now.Before(nextReply) || now.Before(nextCheck) || input[4] != queryKind {
			continue
		}
		nonce := [16]byte(input[5:21])
		var response []byte
		switch {
		case n == packetSize && string(input[:4]) == "FCd1":
			nextCheck = now.Add(time.Millisecond)
			want := packet(key, queryKind, nonce, 0)
			if !hmac.Equal(input[:n], want[:]) {
				continue
			}
			p := packet(key, replyKind, nonce, uint16(port))
			response = p[:]
		case public && n == publicPacketSize && string(input[:4]) == "FCp1":
			want := publicPacket(queryKind, nonce, 0, nil)
			if !bytes.Equal(input[:n], want[:]) {
				continue
			}
			p := publicPacket(replyKind, nonce, uint16(port), key)
			response = p[:]
		default:
			continue
		}
		nextReply = now.Add(40 * time.Millisecond)
		// The reply is no larger than the probe and goes only to its source.
		sender.SetWriteDeadline(now.Add(150 * time.Millisecond))
		_, _ = sender.WriteToUDPAddrPort(response, source)
	}
}

// Find sends three probes over 1.2 seconds. It returns numeric host:port
// hints, an empty slice if nothing answered, or a cancellation/transport error.
func Find(ctx context.Context, iface *net.Interface, fingerprint string) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	key, err := pinBytes(fingerprint)
	if err != nil {
		return nil, err
	}
	var nonce [16]byte
	rand.Read(nonce[:])
	probe := packet(key, queryKind, nonce, 0)
	l, err := selectLink(iface)
	if err != nil {
		return nil, err
	}
	found, err := scan(ctx, l, probe[:], 16, func(l link, data []byte, source netip.Addr) (string, bool) {
		return endpoint(l, key, nonce, data, source)
	})
	slices.Sort(found)
	return found, err
}

func scan[T comparable](ctx context.Context, l link, probe []byte, limit int, decode func(link, []byte, netip.Addr) (T, bool)) ([]T, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	conn, err := localSocket(l)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if err := socketOptions(conn, l.addr, true); err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	var input [65535]byte
	found := make([]T, 0)
	reads := 0
	sent := false
	var sendErr error
	for range 3 {
		end := time.Now().Add(400 * time.Millisecond)
		if err := conn.SetDeadline(end); err != nil {
			return nil, ctxError(ctx, err)
		}
		if _, err := conn.WriteToUDP(probe, group); err != nil {
			// A just-enabled interface can briefly lack its multicast route.
			sendErr = err
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Until(end)):
				continue
			}
		}
		sent = true
		for {
			n, source, err := conn.ReadFromUDPAddrPort(input[:])
			if err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				var networkErr net.Error
				if errors.As(err, &networkErr) && networkErr.Timeout() {
					break
				}
				return nil, err
			}
			reads++
			if reads > 128 {
				return nil, errors.New("discovery datagram budget exceeded")
			}
			if hint, ok := decode(l, input[:n], source.Addr()); ok && !slices.Contains(found, hint) {
				found = append(found, hint)
				if len(found) == limit {
					return found, nil
				}
			}
		}
	}
	if !sent {
		return nil, ctxError(ctx, sendErr)
	}
	return found, nil
}

func endpoint(l link, key []byte, nonce [16]byte, data []byte, source netip.Addr) (string, bool) {
	if len(data) != packetSize || !l.host(source) || data[4] != replyKind || !bytes.Equal(nonce[:], data[5:21]) {
		return "", false
	}
	port := binary.BigEndian.Uint16(data[21:23])
	want := packet(key, replyKind, nonce, port)
	if port == 0 || !hmac.Equal(data, want[:]) {
		return "", false
	}
	return net.JoinHostPort(source.Unmap().String(), strconv.Itoa(int(port))), true
}

func ctxError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}
