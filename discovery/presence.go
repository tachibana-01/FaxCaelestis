package discovery

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"faxcaelestis/identity"
	"faxcaelestis/peer"
)

// PresenceLifetime allows a missed periodic check without keeping old routes
// online indefinitely. Hosts can check sooner when the user opens a device.
const PresenceLifetime = 20 * time.Second

type Route struct {
	Interface int // OS interface index; identical subnets can be on different links
	Address   string
}

type OnlineDevice struct {
	Fingerprint string
	Name        string // authenticated source's name; an alias belongs to the local host
	Routes      []Route
}

// Probe proves that a particular TP responds on a particular LAN endpoint.
// Reuse it for periodic checks to reuse the TLS connection. Close it when the
// interface/address changes or the device goes offline.
type Probe struct {
	candidate Candidate
	route     Route
	client    *http.Client
}

func NewProbe(device *identity.Device, iface *net.Interface, candidate Candidate) (*Probe, error) {
	l, err := selectLink(iface)
	if err != nil {
		return nil, err
	}
	addr, err := netip.ParseAddrPort(candidate.Address)
	if err != nil || addr.Port() == 0 || !l.host(addr.Addr()) {
		return nil, errors.New("discovery probe requires a numeric endpoint on the selected link")
	}
	candidate.Address = netip.AddrPortFrom(addr.Addr().Unmap(), addr.Port()).String()
	candidate.Fingerprint = strings.ToLower(candidate.Fingerprint)
	dialer := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.IP(l.addr.AsSlice())}}
	client, err := peer.HTTPClientWithDial(device, candidate.Fingerprint, func(ctx context.Context) (net.Conn, error) {
		return dialer.DialContext(ctx, "tcp4", candidate.Address)
	})
	if err != nil {
		return nil, err
	}
	return &Probe{candidate, Route{iface.Index, candidate.Address}, client}, nil
}

func (p *Probe) Close() { p.client.CloseIdleConnections() }

// Check updates the volatile table only after a pinned HTTPS identity
// response. An access denial elsewhere on this connection does not mean
// Offline. An unsuccessful check leaves the previous short lease to expire.
func (p *Probe) Check(ctx context.Context, table *Presence) error {
	if table == nil {
		return errors.New("presence table is required")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://peer/v1/identity", nil)
	if err != nil {
		return err
	}
	response, err := p.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("peer identity check returned HTTP %d", response.StatusCode)
	}
	const maxResponse = 2048
	data, err := io.ReadAll(io.LimitReader(response.Body, maxResponse+1))
	if err != nil {
		return err
	}
	if len(data) > maxResponse {
		return errors.New("oversized peer identity response")
	}
	var info struct{ ID, Name string }
	if err = json.Unmarshal(data, &info); err != nil {
		return err
	}
	name := strings.TrimSpace(info.Name)
	if info.ID != p.candidate.Fingerprint || name == "" || len(name) > 255 || strings.ContainsFunc(name, unicode.IsControl) {
		return errors.New("invalid authenticated peer identity response")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	table.confirm(info.ID, name, p.route, time.Now())
	return nil
}

type reachable struct {
	name   string
	routes map[Route]time.Time
}

// Presence is an in-memory table of verified Online devices. Its zero value
// is ready to use. A host computes Offline for a remembered ID absent from
// Online; discovery never writes records or changes authorization.
type Presence struct {
	mu      sync.Mutex
	devices map[string]*reachable
}

func (p *Presence) confirm(id, name string, route Route, now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.expire(now)
	if p.devices == nil {
		p.devices = make(map[string]*reachable)
	}
	d := p.devices[id]
	if d == nil {
		d = &reachable{routes: make(map[Route]time.Time)}
		p.devices[id] = d
	}
	d.name = name
	d.routes[route] = now.Add(PresenceLifetime)
}

// ForgetRoute removes a definitively closed route. Other routes to the same
// TP continue independently. Do not call this just because RA access failed.
func (p *Presence) ForgetRoute(id string, route Route) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if d := p.devices[id]; d != nil {
		delete(d.routes, route)
		if len(d.routes) == 0 {
			delete(p.devices, id)
		}
	}
}

// Online returns a detached, stably ordered snapshot with all expired
// confirmations removed, including devices whose last route has expired.
func (p *Presence) Online() []OnlineDevice { return p.snapshot(time.Now()) }

func (p *Presence) snapshot(now time.Time) []OnlineDevice {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.expire(now)
	result := make([]OnlineDevice, 0, len(p.devices))
	for id, d := range p.devices {
		device := OnlineDevice{Fingerprint: id, Name: d.name, Routes: make([]Route, 0, len(d.routes))}
		for r := range d.routes {
			device.Routes = append(device.Routes, r)
		}
		slices.SortFunc(device.Routes, func(a, b Route) int {
			return cmp.Or(cmp.Compare(a.Interface, b.Interface), cmp.Compare(a.Address, b.Address))
		})
		result = append(result, device)
	}
	slices.SortFunc(result, func(a, b OnlineDevice) int { return cmp.Compare(a.Fingerprint, b.Fingerprint) })
	return result
}

func (p *Presence) expire(now time.Time) {
	for id, d := range p.devices {
		for route, deadline := range d.routes {
			if !now.Before(deadline) {
				delete(d.routes, route)
			}
		}
		if len(d.routes) == 0 {
			delete(p.devices, id)
		}
	}
}
