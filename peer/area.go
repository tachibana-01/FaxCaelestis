package peer

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"faxcaelestis/access"
	"faxcaelestis/identity"
)

const passwordPath = "/v1/access/password"

// ServeArea owns listener and publishes one common handler to admitted peers.
// Unlike ServeRegistry, a new identity may authenticate before admission.
// No caller-controlled name, header or IP address is used to grant access.
func ServeArea(ctx context.Context, listener net.Listener, device *identity.Device, policy *access.Policy, area http.Handler) error {
	name, _ := os.Hostname()
	return ServeNamedArea(ctx, listener, device, policy, area, name, nil)
}

// ServeNamedArea reports this device's display name and the requesting
// identity's current admission decision, even when a resource read is denied.
func ServeNamedArea(ctx context.Context, listener net.Listener, device *identity.Device, policy *access.Policy, area http.Handler, name string, returnRoute func(id, address, localIP string)) error {
	if listener == nil {
		return errors.New("peer listener is required")
	}
	defer listener.Close()
	if policy == nil || area == nil {
		return errors.New("source policy and RA handler are required")
	}
	cfg, err := device.AdmissionServerTLS("http/1.1")
	if err != nil {
		return err
	}
	if name == "" {
		name = "FaxCaelestis"
	}
	advertised := struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Platform string `json:"platform"`
	}{device.Fingerprint(), name, runtime.GOOS}
	info, err := json.Marshal(advertised)
	if err != nil {
		return err
	}
	protected := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		// Serve installs AdmissionServerTLS and net/http fills TLS only after
		// CertificateVerify has proven possession of the presented private key.
		sum := sha256.Sum256(r.TLS.PeerCertificates[0].RawSubjectPublicKeyInfo)
		id := hex.EncodeToString(sum[:])
		switch r.URL.Path {
		case "/v1/identity":
			if r.Method != http.MethodGet {
				w.Header().Set("Allow", "GET")
				http.Error(w, "method not allowed", 405)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Fax-Access", string(policy.Evaluate(id)))
			// A caller may offer a return route to its own TLS identity. Only the
			// port comes from the caller; both IP addresses come from this socket.
			if returnRoute != nil {
				port, e := strconv.ParseUint(r.Header.Get("X-Fax-Listen-Port"), 10, 16)
				host, _, splitErr := net.SplitHostPort(r.RemoteAddr)
				local, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
				if e == nil && port > 0 && splitErr == nil && ok {
					if lip, _, err := net.SplitHostPort(local.String()); err == nil {
						returnRoute(id, net.JoinHostPort(host, strconv.Itoa(int(port))), lip)
					}
				}
			}
			_, _ = w.Write(info)
		case passwordPath:
			handlePassword(w, r, policy, id)
		default:
			op, release, decision := policy.Begin(r.Context(), id)
			if decision != access.Allowed {
				rejectDecision(w, decision)
				return
			}
			defer release()
			area.ServeHTTP(w, r.WithContext(op))
		}
	})
	limited := &cappedListener{Listener: listener, slots: make(chan struct{}, 32), done: make(chan struct{})}
	return serve(ctx, tls.NewListener(limited, cfg), protected)
}

func rejectDecision(w http.ResponseWriter, d access.Decision) {
	w.Header().Set("X-Fax-Access", string(d))
	code := http.StatusForbidden
	if d == access.NeedPassword {
		code = http.StatusUnauthorized
	}
	http.Error(w, string(d), code)
}

func handlePassword(w http.ResponseWriter, r *http.Request, p *access.Policy, id string) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", 405)
		return
	}
	if r.ContentLength > 1024 {
		http.Error(w, "password too long", 413)
		return
	}
	switch d := p.Evaluate(id); d {
	case access.Blocked, access.WhitelistRequired:
		rejectDecision(w, d)
		return
	}
	control := http.NewResponseController(w)
	_ = control.SetReadDeadline(time.Now().Add(5 * time.Second))
	defer control.SetReadDeadline(time.Time{})
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024))
	if err != nil || len(raw) == 0 {
		http.Error(w, "invalid password body", 400)
		return
	}
	err = p.VerifyPassword(id, string(raw))
	clear(raw)
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, access.ErrThrottled):
		w.Header().Set("Retry-After", "5")
		http.Error(w, "try again shortly", 429)
	case errors.Is(err, access.ErrPassword):
		rejectDecision(w, access.NeedPassword)
	case errors.Is(err, fs.ErrPermission):
		rejectDecision(w, p.Evaluate(id))
	default:
		http.Error(w, "could not save access decision", http.StatusServiceUnavailable)
	}
}

// SubmitPassword sends a password over TLS pinned to a source identity that
// the application has already verified out of band (e.g. compared on both
// screens). Never populate verifiedSourcePin solely from a discovery packet.
// The successful PASS is bound by the server to device's authenticated key.
func SubmitPassword(ctx context.Context, device *identity.Device, address, verifiedSourcePin, password string) error {
	if len(password) == 0 || len(password) > 1024 {
		return fs.ErrInvalid
	}
	if _, _, err := net.SplitHostPort(address); err != nil {
		return err
	}
	h, err := HTTPClient(device, verifiedSourcePin)
	if err != nil {
		return err
	}
	defer h.CloseIdleConnections()
	endpoint := url.URL{Scheme: "https", Host: address, Path: passwordPath}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), strings.NewReader(password))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := h.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent:
		return nil
	case http.StatusUnauthorized:
		return access.ErrPassword
	case http.StatusForbidden:
		return fs.ErrPermission
	case http.StatusTooManyRequests:
		return access.ErrThrottled
	default:
		return errors.New("password authorization failed: " + resp.Status)
	}
}
