// Package desktop hosts one Windows desktop identity and its read-only resource area.
package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"faxcaelestis/access"
	"faxcaelestis/catalog"
	"faxcaelestis/identity"
	"faxcaelestis/peer"
	"faxcaelestis/session"
)

type App struct {
	returnHints   chan endpoint
	refreshWake   chan struct{}
	discoveryPass *discoveryPass // guarded by mu
	lifeMu        sync.RWMutex
	ctx           context.Context
	cancel        context.CancelFunc
	wg            sync.WaitGroup
	closeOnce     sync.Once
	device        *identity.Device
	policy        *access.Policy
	local         *catalog.Positions
	temps         *catalog.Positions
	tempDir, name string
	areaMu        sync.Mutex
	tempNames     map[string]string
	docs          map[string]*documentRoot
	documentIndex string
	listener      net.Listener
	mu            sync.Mutex
	peers         map[string]*deviceState
	ifaces        map[string]string
	previewSlots  chan struct{}
	searches      map[*sourceSearch]struct{} // active local RA scans, guarded by areaMu
}

func Open(ctx context.Context, dir, name string) (*App, error) {
	if !filepath.IsAbs(dir) {
		return nil, fs.ErrInvalid
	}
	if name == "" {
		name, _ = os.Hostname()
	}
	if name == "" {
		name = "FaxCaelestis"
	}
	ctx, cancel := context.WithCancel(ctx)
	a := &App{ctx: ctx, cancel: cancel, name: name, peers: make(map[string]*deviceState), ifaces: make(map[string]string), tempNames: make(map[string]string), tempDir: filepath.Join(dir, "temporary-content"), previewSlots: make(chan struct{}, 2)}
	var err error
	defer func() {
		if err != nil {
			a.Close()
		}
	}()
	if a.policy, err = access.Open(dir); err != nil {
		return nil, err
	}
	if a.device, err = identity.Init(dir); err != nil {
		return nil, err
	}
	if a.local, err = catalog.OpenPositions(dir); err != nil {
		return nil, err
	}
	if err = os.MkdirAll(a.tempDir, 0700); err != nil {
		return nil, err
	}
	if a.temps, err = catalog.OpenRootedPositions(filepath.Join(dir, "temporary-index"), a.tempDir); err != nil {
		return nil, err
	}
	if err = a.clearTemporary(); err != nil {
		return nil, err
	}
	if err = a.loadDocuments(dir); err != nil {
		return nil, err
	}
	address := os.Getenv("FAXCAELESTIS_LISTEN")
	if address == "" {
		a.listener, err = net.Listen("tcp4", "0.0.0.0:47352")
		if err != nil {
			a.listener, err = net.Listen("tcp4", "0.0.0.0:0")
		}
	} else {
		a.listener, err = net.Listen("tcp4", address)
	}
	if err != nil {
		return nil, err
	}
	a.returnHints = make(chan endpoint, 16)
	a.refreshWake = make(chan struct{}, 1)
	a.wg.Go(func() {
		if e := peer.ServeNamedArea(a.ctx, a.listener, a.device, a.policy, a.handler(), a.name, a.offerReturnRoute); e != nil && a.ctx.Err() == nil {
			a.cancel()
		}
	})
	a.wg.Go(a.discover)
	a.wg.Go(a.confirmReturnRoutes)
	return a, nil
}

func (a *App) Close() {
	a.closeOnce.Do(func() {
		a.cancel()
		if a.listener != nil {
			a.listener.Close()
		}
		a.wg.Wait()
		a.lifeMu.Lock()
		defer a.lifeMu.Unlock()
		a.mu.Lock()
		for _, p := range a.peers {
			p.close()
		}
		a.mu.Unlock()
		if a.temps != nil {
			a.clearTemporary()
			a.temps.Close()
		}
		if a.local != nil {
			a.local.Close()
		}
		if a.policy != nil {
			a.policy.Close()
		}
	})
}

type arguments struct {
	Query                                                               string
	ID, Peer, Path, Name, Kind, Text, Data, Address, Pin, Medium, Alias string
	IDs, Paths                                                          []string
	List                                                                access.List
	ExpectedList                                                        *access.List
	Password                                                            *string
	WhiteOnly                                                           *bool
	Pinned                                                              *bool
	Thumbnail, Original                                                 bool
	URI                                                                 string
	Dir                                                                 bool
}

func (a *App) Call(ctx context.Context, op string, raw json.RawMessage) (any, error) {
	a.lifeMu.RLock()
	defer a.lifeMu.RUnlock()
	if a.ctx.Err() != nil {
		return nil, errors.New("设备服务已停止")
	}
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(a.ctx, cancel)
	defer func() { stop(); cancel() }()
	var q arguments
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &q); err != nil {
			return nil, err
		}
	}
	switch op {
	case "registerDocument":
		return a.registerDocument(q.Name, q.URI, q.Dir)
	case "search":
		return a.search(ctx, q.Peer, q.Query)
	case "snapshot":
		return a.snapshot(), nil
	case "refreshDevices":
		return a.refreshDevices(ctx)
	case "connect":
		return a.connect(ctx, q.Address, q.Pin)
	case "medium":
		return nil, a.chooseMedium(q.Peer, q.Medium)
	case "list":
		if q.Peer == "local" {
			return a.rows(ctx, q.Path, true)
		}
		var rows []resource
		if err := a.fetch(ctx, q.Peer, "list", q.Path, false, &rows); err != nil {
			return nil, err
		}
		// Do not trust a remote host to select local targets or inject absolute paths.
		if len(rows) > catalog.MaxEntries {
			return nil, catalog.ErrLimit
		}
		seen := make(map[string]bool, len(rows))
		for i := range rows {
			r := &rows[i]
			if !catalog.ValidName(r.Name) || r.ID != resourceID(q.Path, r.Name) || seen[r.Name] || r.Size < 0 {
				return nil, fs.ErrInvalid
			}
			seen[r.Name] = true
			r.SourcePath = ""
			switch r.Kind {
			case "file", "folder", "image", "video", "text", "code", "zip":
			default:
				r.Kind = "file"
			}
		}
		return rows, nil
	case "preview":
		if q.Peer == "local" {
			return a.content(ctx, q.Path, q.Thumbnail, q.Original, nil)
		}
		var v previewResult
		action := "preview"
		if q.Original {
			action = "original"
		}
		if err := a.fetch(ctx, q.Peer, action, q.Path, q.Thumbnail, &v); err != nil {
			return nil, err
		}
		if err := v.validate(q.Original); err != nil {
			return nil, err
		}
		return v, nil
	case "register":
		return nil, a.register(q.Paths)
	case "remove":
		return nil, a.remove(q.IDs)
	case "temp":
		return a.addTemporary(q)
	case "setPolicy":
		if q.Password != nil {
			if err := a.policy.SetPassword(*q.Password); err != nil {
				return nil, err
			}
		}
		if q.WhiteOnly != nil {
			return nil, a.policy.SetWhitelistOnly(*q.WhiteOnly)
		}
		return nil, nil
	case "setPinned":
		if q.Pinned == nil || strings.EqualFold(q.ID, a.device.Fingerprint()) {
			return nil, fs.ErrInvalid
		}
		a.mu.Lock()
		var name string
		if p := a.peers[q.ID]; p != nil {
			name = p.name
		}
		a.mu.Unlock()
		return nil, a.policy.SetPinned(q.ID, *q.Pinned, name)
	case "setList", "alias":
		ids := q.IDs
		if op == "alias" {
			ids = []string{q.ID}
		}
		for _, id := range ids {
			if id == a.device.Fingerprint() {
				return nil, fs.ErrInvalid
			}
			var err error
			if op == "alias" {
				err = a.policy.SetAlias(id, q.Alias)
			} else {
				err = a.policy.SetListIfCurrent(id, q.List, q.ExpectedList)
				if errors.Is(err, access.ErrListChanged) {
					return nil, errors.New("设备的名单状态已改变，请重新打开菜单。")
				}
			}
			if err != nil {
				return nil, err
			}
			a.mu.Lock()
			p := a.peers[id]
			var n string
			if p != nil {
				n = p.name
			}
			a.mu.Unlock()
			if n != "" {
				if err := a.policy.NoteName(id, n); err != nil {
					return nil, err
				}
			}
		}
		return nil, nil
	case "forget":
		return nil, a.policy.Forget(q.IDs...)
	case "password":
		if q.Password == nil {
			return nil, fs.ErrInvalid
		}
		return nil, a.submit(ctx, q.Peer, *q.Password)
	}
	return nil, fmt.Errorf("不支持的设备操作 %q", op)
}

type deviceState struct {
	name, medium, platform string
	outbound               access.Decision
	routes                 map[string]*endpoint
	session                *session.Session
	routeNames             []string
}

func (p *deviceState) close() {
	if p.session != nil {
		p.session.Close()
	}
	for _, r := range p.routes {
		r.client.CloseIdleConnections()
	}
}

type endpoint struct {
	id, address, medium, local string
	manual, unreachable        bool
	seen                       time.Time
	client                     *http.Client
}

func (p *deviceState) active(now time.Time) []*endpoint {
	var result []*endpoint
	for _, r := range p.routes {
		if !r.unreachable && now.Sub(r.seen) <= presenceTTL {
			result = append(result, r)
		}
	}
	slices.SortFunc(result, func(a, b *endpoint) int {
		if a.manual != b.manual {
			if a.manual {
				return 1
			}
			return -1
		}
		return strings.Compare(a.medium+" "+a.address, b.medium+" "+b.address)
	})
	return result
}
func (p *deviceState) selected() []*endpoint {
	rows := p.active(time.Now())
	if p.medium != "" && p.medium != "auto" {
		rows = slices.DeleteFunc(rows, func(r *endpoint) bool { return r.medium != p.medium })
	}
	return rows
}
func (a *App) chooseMedium(id, medium string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	p := a.peers[id]
	if p == nil {
		return errors.New("设备离线")
	}
	if medium != "" && medium != "auto" {
		if !slices.ContainsFunc(p.active(time.Now()), func(r *endpoint) bool { return medium == r.medium }) {
			return errors.New("所选接口当前不可用")
		}
	}
	p.medium = medium
	if p.session != nil {
		_, err := a.sessionLocked(id, p)
		return err
	}
	return nil
}

func (a *App) Session(id string) (*session.Session, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	p := a.peers[id]
	if p == nil || a.ctx.Err() != nil {
		return nil, errors.New("设备离线")
	}
	return a.sessionLocked(id, p)
}
func (a *App) sessionLocked(id string, p *deviceState) (*session.Session, error) {
	routes := p.selected()
	if len(routes) == 0 {
		return nil, errors.New("设备或所选接口离线")
	}
	var names []string
	var candidates []session.Route
	for _, r := range routes {
		name := r.medium + " " + r.local + " " + r.address
		names = append(names, name)
		candidates = append(candidates, session.Route{Name: name, Dial: r.dial})
		if len(names) == 16 {
			break
		}
	}
	if p.session == nil {
		s, err := session.New(a.device, id, candidates...)
		if err != nil {
			return nil, err
		}
		p.session = s
	} else if !slices.Equal(names, p.routeNames) {
		state, _ := p.session.Observe()
		if state.Active > 0 && len(p.routeNames) > 0 && !slices.ContainsFunc(p.routeNames, func(previous string) bool { return !slices.Contains(names, previous) }) {
			// Adding a secondary route should not interrupt an in-progress folder copy.
			return p.session, nil
		}
		if err := p.session.SetRoutes(candidates...); err != nil {
			return nil, err
		}
	}
	p.routeNames = names
	return p.session, nil
}
