package desktop

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"faxcaelestis/access"
	"faxcaelestis/catalog"
	"faxcaelestis/discovery"
	"faxcaelestis/peer"
)

const presenceTTL = 25 * time.Second

func (r *endpoint) dial(ctx context.Context) (net.Conn, error) {
	d := net.Dialer{Timeout: 3 * time.Second}
	if r.local != "" {
		d.LocalAddr = &net.TCPAddr{IP: net.ParseIP(r.local)}
	}
	return d.DialContext(ctx, "tcp4", r.address)
}
func (a *App) connect(ctx context.Context, address, id string) (any, error) {
	addr, err := netip.ParseAddrPort(strings.TrimSpace(address))
	if err != nil || !addr.Addr().Is4() || addr.Addr().IsMulticast() || addr.Addr().IsUnspecified() || addr.Port() == 0 {
		return nil, errors.New("请输入设备显示的 IPv4 地址和端口")
	}
	address = addr.String()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if id == "" {
		dial := tls.Dialer{NetDialer: &net.Dialer{}, Config: a.device.DiscoveryTLS()}
		c, err := dial.DialContext(ctx, "tcp4", address)
		if err != nil {
			return nil, err
		}
		state := c.(*tls.Conn).ConnectionState()
		c.Close()
		sum := sha256.Sum256(state.PeerCertificates[0].RawSubjectPublicKeyInfo)
		id = hex.EncodeToString(sum[:])
	}
	r := &endpoint{id: strings.ToLower(id), address: address, medium: "手动地址", manual: true}
	name, err := a.check(ctx, r)
	if err != nil {
		return nil, err
	}
	return map[string]any{"id": r.id, "name": name, "address": address}, nil
}

func (a *App) check(ctx context.Context, hint *endpoint) (string, error) {
	key := hint.medium + " " + hint.address
	a.mu.Lock()
	r := hint
	var initial *endpoint
	if p := a.peers[r.id]; p != nil {
		initial = p.routes[key]
		if initial != nil && (r.local == "" || initial.local == r.local) {
			r = initial
		}
	}
	a.mu.Unlock()
	var err error
	if r.client == nil {
		r.client, err = peer.HTTPClientWithDial(a.device, r.id, r.dial)
		if err != nil {
			return "", err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", "https://tp/v1/identity", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("X-Fax-Listen-Port", strconv.Itoa(a.listener.Addr().(*net.TCPAddr).Port))
	resp, err := r.client.Do(req)
	if err != nil {
		r.client.CloseIdleConnections()
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("身份验证失败（%d）", resp.StatusCode)
	}
	var info struct{ ID, Name, Platform string }
	b, err := readLimited(resp.Body, 2048)
	if err != nil || json.Unmarshal(b, &info) != nil || info.ID != r.id || info.Name == "" || len(info.Name) > 255 || strings.ContainsFunc(info.Name, unicode.IsControl) {
		return "", errors.New("设备身份证明无效")
	}
	decision := access.Decision(resp.Header.Get("X-Fax-Access"))
	a.mu.Lock()
	p := a.peers[r.id]
	if p == nil {
		p = &deviceState{routes: make(map[string]*endpoint), medium: "auto"}
		a.peers[r.id] = p
	}
	prev := p.routes[key]
	if prev != nil && prev != r && prev != initial {
		a.mu.Unlock()
		r.client.CloseIdleConnections()
		return info.Name, nil
	}
	if prev != nil && prev != r {
		prev.client.CloseIdleConnections()
	}
	r.seen = time.Now()
	r.unreachable = false
	p.routes[key] = r
	p.name = info.Name
	switch info.Platform {
	case "android", "windows", "darwin", "linux", "ios":
		p.platform = info.Platform
	default:
		p.platform = ""
	}
	p.outbound = decision
	// Existing transfer owners retain their Session. Refresh that object when
	// the verified binding changes even if the UI makes no new requests.
	if p.session != nil && (p.medium == "auto" || p.medium == "" || p.medium == r.medium) && (prev == nil || prev.local != r.local) {
		_, err = a.sessionLocked(r.id, p)
	}
	display := p.info()
	a.mu.Unlock()
	if rec, ok := a.policy.Record(r.id); ok && (rec.Name != strings.TrimSpace(display.Name) || display.Platform != "" && rec.Platform != display.Platform) {
		_ = a.policy.NotePeer(r.id, display)
	}
	return info.Name, err
}

func readLimited(r io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err == nil && int64(len(data)) > limit {
		err = errors.New("响应超过大小限制")
	}
	return data, err
}

// A reverse identity proof covers networks where discovery packets can travel
// in only one direction. An incoming request by itself never sets Online.
func (a *App) offerReturnRoute(id, address, localIP string) {
	if a.ctx.Err() != nil {
		return
	}
	a.mu.Lock()
	medium := ""
	if net.ParseIP(localIP).IsLoopback() {
		medium = "手动地址"
	} else {
		for n, ip := range a.ifaces {
			if ip == localIP {
				medium = n
				break
			}
		}
	}
	if p := a.peers[id]; p != nil {
		for _, r := range p.routes {
			if r.address == address && (r.local == "" || r.local == localIP) && !r.unreachable && time.Since(r.seen) < 10*time.Second {
				a.mu.Unlock()
				return
			}
		}
	}
	a.mu.Unlock()
	if medium == "" {
		return
	}
	select {
	case a.returnHints <- endpoint{id: id, address: address, medium: medium, local: localIP}:
	default:
	}
}
func (a *App) confirmReturnRoutes() {
	recent := map[string]time.Time{}
	for {
		select {
		case <-a.ctx.Done():
			return
		case hint := <-a.returnHints:
			host, _, err := net.SplitHostPort(hint.address)
			if err != nil {
				continue
			}
			now := time.Now()
			if now.Before(recent[host]) {
				continue
			}
			for k, t := range recent {
				if !now.Before(t) {
					delete(recent, k)
				}
			}
			recent[host] = now.Add(5 * time.Second)
			_, _ = a.check(a.ctx, &hint)
		}
	}
}

var platformIPv4Links func(context.Context) []discovery.IPv4Link

func systemIPv4Links() []discovery.IPv4Link {
	all, _ := net.Interfaces()
	var out []discovery.IPv4Link
	for _, v := range all {
		if v.Flags&net.FlagLoopback != 0 || v.Flags&net.FlagMulticast == 0 {
			continue
		}
		addresses, _ := v.Addrs()
		for _, s := range addresses {
			p, err := netip.ParsePrefix(s.String())
			if err == nil && !p.Addr().IsLoopback() {
				if l, e := discovery.NewIPv4Link(v, p); e == nil {
					out = append(out, l)
					break
				}
			}
		}
	}
	return out
}
func (a *App) usableInterfaces() []discovery.IPv4Link {
	bind := a.listener.Addr().(*net.TCPAddr)
	if bind.IP.IsLoopback() {
		return nil
	}
	var links []discovery.IPv4Link
	if platformIPv4Links != nil {
		links = platformIPv4Links(a.ctx)
	} else {
		links = systemIPv4Links()
	}
	if !bind.IP.IsUnspecified() {
		links = slices.DeleteFunc(links, func(l discovery.IPv4Link) bool { return !bind.IP.Equal(net.IP(l.Address().AsSlice())) })
	}
	return links
}

type discoveryPass struct {
	done      chan struct{}
	requested bool
	err       error
}

// Refresh callers share both scheduled and manually requested discovery. A caller
// going away only cancels its wait; other callers and the service still use the result.
func (a *App) refreshDevices(ctx context.Context) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	a.mu.Lock()
	pass := a.discoveryPass
	if pass == nil {
		pass = &discoveryPass{done: make(chan struct{})}
		a.discoveryPass = pass
		a.refreshWake <- struct{}{}
	}
	pass.requested = true
	a.mu.Unlock()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-pass.done:
		if pass.err != nil {
			return nil, pass.err
		}
		return a.snapshot(), nil
	}
}

type endpointKey struct{ id, medium, address string }

func keyOf(r *endpoint) endpointKey { return endpointKey{r.id, r.medium, r.address} }

func (a *App) advertise(link discovery.IPv4Link) context.CancelFunc {
	ctx, cancel := context.WithCancel(a.ctx)
	a.wg.Go(func() {
		for ctx.Err() == nil {
			link.Advertise(ctx, a.listener.Addr().(*net.TCPAddr), a.device.Fingerprint())
			select {
			case <-ctx.Done():
				return
			case <-time.After(9 * time.Second):
			}
		}
	})
	return cancel
}

func (a *App) browseInterfaces(ctx context.Context, advertisers map[string]context.CancelFunc) (map[endpointKey]*endpoint, error) {
	links := a.usableInterfaces()
	a.mu.Lock()
	clear(a.ifaces)
	for _, link := range links {
		a.ifaces[link.Name] = link.Address().String()
	}
	a.mu.Unlock()

	active := make(map[string]bool, len(links))
	probes := make(map[endpointKey]*endpoint)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var lastErr error
	var succeeded bool
	for _, link := range links {
		key := fmt.Sprintf("%d/%s/%d", link.Index, link.Address(), link.PrefixBits())
		if active[key] {
			continue
		}
		active[key] = true
		if advertisers[key] == nil {
			advertisers[key] = a.advertise(link)
		}
		wg.Go(func() {
			hints, err := link.Browse(ctx)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				lastErr = err
				return
			}
			succeeded = true
			for _, h := range hints {
				if h.Fingerprint == a.device.Fingerprint() {
					continue
				}
				r := &endpoint{id: h.Fingerprint, address: h.Address, medium: link.Name, local: link.Address().String()}
				probes[keyOf(r)] = r
			}
		})
	}
	for key, stop := range advertisers {
		if !active[key] {
			stop()
			delete(advertisers, key)
		}
	}
	wg.Wait()
	if succeeded {
		lastErr = nil
	}
	return probes, lastErr
}

func (a *App) addKnownRoutes(start time.Time, probes map[endpointKey]*endpoint) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for id, p := range a.peers {
		for k, r := range p.routes {
			age := start.Sub(r.seen)
			current := a.ifaces[r.medium]
			sameLink := r.local != "" && current == r.local
			// A confirmed address change invalidates this socket binding now.
			// Keep the peer/session for a new proof. A temporarily empty
			// interface snapshot alone is not evidence of a change.
			if current != "" && r.local != "" && current != r.local && !r.unreachable {
				r.unreachable = true
				r.client.CloseIdleConnections()
			}
			// A phone can stop receiving multicast while its TCP listener is
			// fully usable. Give its verified address a unicast check on the
			// same interface. Bound how long unconfirmed addresses can survive.
			if age > 3*time.Minute || age > presenceTTL && !r.manual && (!sameLink || r.unreachable) {
				r.client.CloseIdleConnections()
				delete(p.routes, k)
				continue
			}
			key := keyOf(r)
			if !r.seen.Before(start) {
				delete(probes, key)
			} else if probes[key] == nil && (r.manual && age > 5*time.Second || sameLink && age > presenceTTL/2) {
				probes[key] = r
			}
		}
		if len(p.routes) == 0 {
			if p.session != nil {
				state, _ := p.session.Observe()
				if state.Active > 0 {
					continue
				}
			}
			p.close()
			delete(a.peers, id)
		}
	}
}

func (a *App) probeRoutes(ctx context.Context, routes map[endpointKey]*endpoint) []*endpoint {
	var wg sync.WaitGroup
	limit := make(chan struct{}, 4)
	failed := make(chan *endpoint, len(routes))
loop:
	for _, route := range routes {
		select {
		case limit <- struct{}{}:
		case <-ctx.Done():
			break loop
		}
		wg.Go(func() {
			defer func() { <-limit }()
			if _, err := a.check(ctx, route); err != nil && ctx.Err() == nil {
				failed <- route
			}
		})
	}
	wg.Wait()
	close(failed)
	var misses []*endpoint
	for r := range failed {
		misses = append(misses, r)
	}
	return misses
}

// A manual request may join even while the scheduled identity probes are in
// flight. Under the same lock as request admission, collect only missed routes.
func (a *App) unconfirmedLocked(start time.Time, checked map[endpointKey]*endpoint) map[endpointKey]*endpoint {
	var more map[endpointKey]*endpoint
	for _, p := range a.peers {
		for _, r := range p.routes {
			key := keyOf(r)
			if current := a.ifaces[r.medium]; current != "" && r.local != "" && r.local != current {
				continue
			}
			if !r.seen.Before(start) || checked[key] != nil {
				continue
			}
			if more == nil {
				more = make(map[endpointKey]*endpoint)
			}
			more[key] = r
		}
	}
	return more
}

func (a *App) discover() {
	advertisers := make(map[string]context.CancelFunc)
	defer func() {
		for _, stop := range advertisers {
			stop()
		}
	}()
	for a.ctx.Err() == nil {
		a.mu.Lock()
		pass := a.discoveryPass
		if pass == nil {
			pass = &discoveryPass{done: make(chan struct{})}
			a.discoveryPass = pass
		}
		// A scheduled pass may have taken a manual request just before waking.
		select {
		case <-a.refreshWake:
		default:
		}
		a.mu.Unlock()

		start := time.Now()
		ctx, cancel := context.WithTimeout(a.ctx, 8*time.Second)
		checked, browseErr := a.browseInterfaces(ctx, advertisers)
		a.addKnownRoutes(start, checked)
		misses := a.probeRoutes(ctx, checked)
		n := len(checked)
		a.mu.Lock()
		if pass.requested {
			if more := a.unconfirmedLocked(start, checked); len(more) > 0 {
				a.mu.Unlock()
				misses = append(misses, a.probeRoutes(ctx, more)...)
				n += len(more)
				a.mu.Lock()
			}
		}
		// An actual failed identity check changes visibility even during a
		// scheduled pass. Missing multicast alone is not a failure.
		for _, r := range misses {
			if p := a.peers[r.id]; p != nil {
				old := p.routes[r.medium+" "+r.address]
				if old != nil && old.local == r.local && old.seen.Before(start) {
					old.unreachable = true
				}
			}
		}
		switch {
		case ctx.Err() != nil:
			pass.err = fmt.Errorf("设备刷新未完成：%w", ctx.Err())
		case browseErr != nil && len(misses) == n:
			pass.err = fmt.Errorf("无法发现局域网设备：%w", browseErr)
		}
		cancel()
		close(pass.done)
		a.discoveryPass = nil
		a.mu.Unlock()
		select {
		case <-a.ctx.Done():
			return
		case <-a.refreshWake:
		case <-time.After(7 * time.Second):
		}
	}
}

func (a *App) snapshot() any {
	records := a.policy.Records()
	has, white := a.policy.Modes()
	a.mu.Lock()
	defer a.mu.Unlock()
	ids := make(map[string]bool)
	for id := range records {
		ids[id] = true
	}
	for id := range a.peers {
		ids[id] = true
	}
	keys := make([]string, 0, len(ids))
	for id := range ids {
		keys = append(keys, id)
	}
	slices.Sort(keys)
	rows := make([]map[string]any, 0, len(ids))
	for _, id := range keys {
		rec := records[id]
		n := rec.Name
		active := []string{}
		medium := "auto"
		var address, outbound string
		platform := rec.Platform
		if p := a.peers[id]; p != nil {
			if p.platform != "" {
				platform = p.platform
			}
			for _, r := range p.active(time.Now()) {
				if !slices.Contains(active, r.medium) {
					active = append(active, r.medium)
				}
				if address == "" {
					address = r.address
				}
			}
			n = p.name
			medium = p.medium
			if len(active) > 0 {
				outbound = string(p.outbound)
			}
		}
		if _, remembered := records[id]; len(active) == 0 && !remembered {
			continue
		}
		if n == "" {
			n = id[:10]
		}
		rows = append(rows, map[string]any{"id": id, "name": n, "platform": platform, "alias": rec.Alias, "pinOrder": rec.PinOrder, "online": len(active) > 0, "list": rec.List, "pass": rec.PassGeneration != 0, "inbound": a.policy.Evaluate(id), "outbound": outbound, "address": address, "medium": medium, "media": active})
	}
	bind := a.listener.Addr().(*net.TCPAddr)
	names := []string{}
	for n := range a.ifaces {
		names = append(names, n)
	}
	// Offer a private LAN address first on machines with both a VPN and Wi-Fi.
	slices.SortFunc(names, func(x, y string) int {
		ipx, ipy := net.ParseIP(a.ifaces[x]), net.ParseIP(a.ifaces[y])
		if ipx.IsPrivate() != ipy.IsPrivate() {
			if ipx.IsPrivate() {
				return -1
			}
			return 1
		}
		if ipx.IsLinkLocalUnicast() != ipy.IsLinkLocalUnicast() {
			if ipx.IsLinkLocalUnicast() {
				return 1
			}
			return -1
		}
		return strings.Compare(x, y)
	})
	addrs := []string{}
	for _, n := range names {
		addrs = append(addrs, net.JoinHostPort(a.ifaces[n], strconv.Itoa(bind.Port)))
	}
	address := bind.String()
	if len(addrs) > 0 {
		address = addrs[0]
	} else if bind.IP.IsUnspecified() {
		address = ""
	}
	return map[string]any{"local": map[string]any{"id": a.device.Fingerprint(), "name": a.name, "address": address, "addresses": addrs}, "peers": rows, "interfaces": names, "policy": map[string]bool{"password": has, "whiteOnly": white}}
}

func (a *App) endpoints(id string) ([]*endpoint, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if p := a.peers[id]; p != nil {
		if rows := p.selected(); len(rows) > 0 {
			return rows, nil
		}
	}
	return nil, errors.New("设备或所选接口离线")
}
func (a *App) submit(ctx context.Context, id, password string) error {
	routes, err := a.endpoints(id)
	if err != nil {
		return err
	}
	if password == "" || len(password) > 1024 {
		return fs.ErrInvalid
	}
	for _, r := range routes {
		req, e := http.NewRequestWithContext(ctx, "POST", "https://tp/v1/access/password", strings.NewReader(password))
		if e != nil {
			return e
		}
		resp, e := r.client.Do(req)
		if e != nil {
			err = e
			continue
		}
		resp.Body.Close()
		switch resp.StatusCode {
		case 204:
			_, _ = a.check(ctx, r)
			return nil
		case 401:
			return errors.New("访问密码不正确")
		case 429:
			return errors.New("尝试过多，请稍后再试")
		default:
			return fmt.Errorf("对端未授予访问资格（%d）", resp.StatusCode)
		}
	}
	return err
}
func (a *App) fetch(ctx context.Context, id, op, path string, thumb bool, dst any) error {
	routes, err := a.endpoints(id)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	endpointPath := "/app/desktop/" + op
	params := "path=" + url.QueryEscape(path) + "&thumbnail=" + strconv.FormatBool(thumb)
	if op == "search" {
		endpointPath = resourceSearchEndpoint
		params = "q=" + url.QueryEscape(path)
	}
	for _, r := range routes {
		req, e := http.NewRequestWithContext(ctx, "GET", "https://tp"+endpointPath+"?"+params, nil)
		if e != nil {
			return e
		}
		resp, e := r.client.Do(req)
		if e != nil {
			err = e
			continue
		}
		if resp.StatusCode != 200 {
			resp.Body.Close()
			d := access.Decision(resp.Header.Get("X-Fax-Access"))
			if d != "" {
				a.mu.Lock()
				if p := a.peers[id]; p != nil {
					p.outbound = d
				}
				a.mu.Unlock()
			}
			switch resp.StatusCode {
			case 401:
				return errors.New("需要对端访问密码")
			case 403:
				if d == access.WhitelistRequired {
					return errors.New("仅允许对端白名单设备访问")
				}
				return errors.New("对端已拒绝本机访问")
			case 404:
				if op == "search" {
					return errors.New("对方版本不支持文件搜索")
				}
				return errors.New("资源已失效或已移出开放区")
			case 409:
				if op == "search" {
					return errors.New("对方开放区已变化，请重新搜索")
				}
				return errors.New("资源状态已改变")
			case 422:
				return fmt.Errorf("目录项目超过 %d 项，请对方开放较小的子目录", catalog.MaxEntries)
			case 429:
				return errors.New("设备忙，请稍后重试")
			default:
				return fmt.Errorf("读取失败（%d）", resp.StatusCode)
			}
		}
		limit := int64(8 << 20)
		if op == "original" {
			limit = 32 << 20
		}
		data, e := readLimited(resp.Body, limit)
		resp.Body.Close()
		if e != nil {
			return e
		}
		if e = json.Unmarshal(data, dst); e != nil {
			return e
		}
		return nil
	}
	return err
}
