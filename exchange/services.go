package exchange

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"

	"faxcaelestis/catalog"
)

const maxExtensions = 32

// ServiceInfo identifies a protocol implemented by the authenticated endpoint.
// Version is the major version. "files" version 1 means list, read and prefix resume.
type ServiceInfo struct {
	Name    string `json:"name"`
	Version int    `json:"version"`
}
type Info struct {
	Version  int           `json:"version"`
	Services []ServiceInfo `json:"services"`
}

// Extension runs under /app/<name>/ on the same authenticated listener.
// Its handler sees the remaining path starting with /. Apply business permissions,
// request size limits and any protocol-specific deadlines inside the handler.
type Extension struct {
	Name    string
	Version int
	Handler http.Handler
}

func serviceName(name string) bool {
	if len(name) == 0 || len(name) > 48 || name[0] < 'a' || name[0] > 'z' {
		return false
	}
	for _, c := range name {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
			return false
		}
	}
	return true
}

// Handler provides the file protocol and its read-only capability manifest.
// Serve it behind peer authentication, just like NewHandler.
func Handler(source Source) http.Handler {
	h, _ := NewHandler(source)
	return h
}

// NewHandler configures a fixed set of services for this peer. Pass a nil
// source for an extension-only endpoint. Reading the prebuilt manifest makes
// no filesystem or provider calls. A file transfer needs no prior probe.
func NewHandler(source Source, extensions ...Extension) (http.Handler, error) {
	var files http.Handler
	if source != nil {
		files = fileHandler(source.List, func(ctx context.Context, path string) (*os.File, context.Context, func(), error) {
			f, err := source.Open(ctx, path)
			if err != nil {
				return nil, nil, nil, err
			}
			return f, ctx, func() { f.Close() }, nil
		}, nil)
	}
	return servicesHandler(files, extensions)
}

// PositionHandler serves a shared, location-based RA. The host must wrap it
// with authenticated source-side admission. The same handler can serve all TPs.
func PositionHandler(area *catalog.Positions) http.Handler {
	h, _ := servicesHandler(fileHandler(area.List, area.OpenRead, area.ConfirmRead), nil)
	return h
}

func servicesHandler(files http.Handler, extensions []Extension) (http.Handler, error) {
	if len(extensions) > maxExtensions {
		return nil, errors.New("too many protocol extensions")
	}
	manifest := Info{Version: 1, Services: make([]ServiceInfo, 0, len(extensions)+1)}
	if files != nil {
		manifest.Services = append(manifest.Services, ServiceInfo{"files", 1})
	} else {
		files = http.NotFoundHandler()
	}
	offset := len(manifest.Services)
	routes := make(map[string]http.Handler, len(extensions))
	for _, ext := range extensions {
		if !serviceName(ext.Name) || ext.Name == "files" || ext.Version < 1 || ext.Handler == nil || routes[ext.Name] != nil {
			return nil, fmt.Errorf("invalid or duplicate extension %q", ext.Name)
		}
		routes[ext.Name] = http.StripPrefix("/app/"+ext.Name, ext.Handler)
		manifest.Services = append(manifest.Services, ServiceInfo{ext.Name, ext.Version})
	}
	extra := manifest.Services[offset:]
	sort.Slice(extra, func(i, j int) bool { return extra[i].Name < extra[j].Name })
	body, err := json.Marshal(manifest)
	if err != nil {
		return nil, err
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/info" {
			if r.Method != http.MethodGet {
				w.Header().Set("Allow", "GET")
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			if r.ContentLength != 0 || len(r.TransferEncoding) != 0 || r.URL.RawQuery != "" && r.URL.RawQuery != "path=" {
				http.Error(w, "invalid capability request", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write(body)
			return
		}
		if tail, ok := strings.CutPrefix(r.URL.Path, "/app/"); ok {
			name, _, valid := strings.Cut(tail, "/")
			if valid && routes[name] != nil {
				routes[name].ServeHTTP(w, r)
				return
			}
			http.NotFound(w, r)
			return
		}
		files.ServeHTTP(w, r)
	}), nil
}

// Info probes the peer on demand. Older file servers can still list and pull
// directly even when they return 404 to this optional request.
func (c *Client) Info(ctx context.Context) (Info, error) {
	req, err := c.request(ctx, "info", "")
	if err != nil {
		return Info{}, err
	}
	resp, err := c.do(req)
	if err != nil {
		return Info{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Info{}, &StatusError{StatusCode: resp.StatusCode}
	}
	const limit = 16 << 10
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return Info{}, err
	}
	var info Info
	if len(b) > limit || json.Unmarshal(b, &info) != nil || info.Version != 1 || info.Services == nil || len(info.Services) > maxExtensions+1 {
		return Info{}, errors.New("unsupported or invalid service manifest")
	}
	seen := make(map[string]bool, len(info.Services))
	for _, s := range info.Services {
		if !serviceName(s.Name) || s.Version < 1 || seen[s.Name] {
			return Info{}, errors.New("invalid service description")
		}
		seen[s.Name] = true
	}
	return info, nil
}
