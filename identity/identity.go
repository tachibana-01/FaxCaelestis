// Package identity manages a device signing key and pins its peer's public key.
package identity

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"faxcaelestis/internal/publish"
)

const keyFile = ".faxcaelestis-device.key"

// ErrPeerIdentity marks local rejection of the peer's certificate, pin or
// negotiated protocol. A rejection by the remote TLS endpoint may be reported
// as a TLS alert instead.
var ErrPeerIdentity = errors.New("peer authentication failed")

// KeyPath identifies the file to exclude when serving a local directory.
func KeyPath(dir string) string { return filepath.Join(dir, keyFile) }

type Device struct {
	key         ed25519.PrivateKey
	fingerprint string
	mu          sync.Mutex
	certificate *tls.Certificate
}

// Init creates the identity if absent. Concurrent creators converge on one key.
func Init(dir string) (*Device, error) {
	if dir == "" {
		return nil, errors.New("identity directory required")
	}
	if d, err := Load(dir); !errors.Is(err, os.ErrNotExist) {
		return d, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	seed := make([]byte, ed25519.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		return nil, err
	}
	defer clear(seed)
	data, err := protect(seed)
	if err != nil {
		return nil, err
	}
	defer clear(data)
	tmp, err := os.CreateTemp(dir, ".faxcaelestis-device-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	if err = privateKeyFile(tmp); err != nil {
		tmp.Close()
		return nil, err
	}
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if err = publish.Rename(tmp.Name(), KeyPath(dir)); err != nil && !errors.Is(err, os.ErrExist) {
		// Some filesystems report a sharing conflict for a concurrent winner.
		if winner, readErr := Load(dir); readErr == nil {
			return winner, nil
		}
		return nil, fmt.Errorf("install identity: %w", err)
	}
	return Load(dir)
}

func Load(dir string) (*Device, error) {
	if dir == "" {
		return nil, errors.New("identity directory required")
	}
	f, err := openKey(KeyPath(dir))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if err = privateKeyFile(f); err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > 8192 {
		return nil, errors.New("invalid device key file")
	}
	encoded, err := io.ReadAll(io.LimitReader(f, 8193))
	if err != nil {
		return nil, err
	}
	defer clear(encoded)
	seed, err := unprotect(encoded)
	if err != nil {
		return nil, fmt.Errorf("read identity: %w", err)
	}
	defer clear(seed)
	if len(seed) != ed25519.SeedSize {
		return nil, errors.New("invalid device seed")
	}
	key := ed25519.NewKeyFromSeed(seed)
	spki, err := x509.MarshalPKIXPublicKey(key.Public())
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(spki)
	device := &Device{key: key, fingerprint: hex.EncodeToString(digest[:])}
	if _, err := device.certificateAt(time.Now()); err != nil {
		return nil, err
	}
	return device, nil
}

// The certificate is short-lived relative to the persistent key. Existing TLS
// configurations ask for it at handshake time, including when there is no SNI.
func (d *Device) certificateAt(now time.Time) (*tls.Certificate, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if c := d.certificate; c != nil && !now.Before(c.Leaf.NotBefore) && now.Add(24*time.Hour).Before(c.Leaf.NotAfter) {
		return c, nil
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return nil, err
	}
	cert := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "FaxCaelestis device"},
		NotBefore: now.Add(-24 * time.Hour), NotAfter: now.AddDate(1, 0, 0),
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, d.key.Public(), d.key)
	if err != nil {
		return nil, err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	d.certificate = &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: d.key, Leaf: leaf}
	return d.certificate, nil
}

func (d *Device) Fingerprint() string { return d.fingerprint }

// DiscoveryTLS proves possession of a candidate key on an explicitly chosen
// address. Only use this handshake to obtain the public fingerprint, then make
// requests through a pinned connection. It does not establish access or trust.
func (d *Device) DiscoveryTLS() *tls.Config {
	return d.config(false, "http/1.1", func(leaf *x509.Certificate, sum [sha256.Size]byte) bool {
		_, ok := leaf.PublicKey.(ed25519.PublicKey)
		return ok && hex.EncodeToString(sum[:]) != d.Fingerprint()
	})
}

// TLSConfig authorizes exactly one out-of-band SHA-256 SPKI fingerprint.
func (d *Device) TLSConfig(peer string, server bool, protocol string) (*tls.Config, error) {
	return d.TLSConfigForPeers([]string{peer}, server, protocol)
}

// TLSConfigForPeers accepts exactly the supplied public-key pins. Its copy
// of the pin set is immutable for the lifetime of the TLS configuration.
func (d *Device) TLSConfigForPeers(peers []string, server bool, protocol string) (*tls.Config, error) {
	if d == nil || len(d.key) == 0 {
		return nil, errors.New("device identity is required")
	}
	if len(peers) == 0 || len(peers) > 32 || len(protocol) == 0 || len(protocol) > 255 {
		return nil, errors.New("supply 1 to 32 peer pins and an ALPN protocol")
	}
	pins := make([][sha256.Size]byte, 0, len(peers))
	for _, peer := range peers {
		if len(peer) != sha256.Size*2 {
			return nil, errors.New("peer must be a 64-digit hexadecimal SHA-256 fingerprint")
		}
		pin, err := hex.DecodeString(peer)
		if err != nil {
			return nil, errors.New("invalid hexadecimal peer fingerprint")
		}
		if bytes.EqualFold([]byte(d.fingerprint), []byte(peer)) {
			return nil, errors.New("peer fingerprint belongs to this device")
		}
		key := [sha256.Size]byte(pin)
		if slices.Contains(pins, key) {
			return nil, errors.New("duplicate peer fingerprint")
		}
		pins = append(pins, key)
	}
	return d.config(server, protocol, func(leaf *x509.Certificate, sum [sha256.Size]byte) bool {
		for _, pin := range pins {
			if subtle.ConstantTimeCompare(sum[:], pin[:]) == 1 {
				return true
			}
		}
		return false
	}), nil
}

// AdmissionServerTLS proves possession of an incoming device key without
// granting it any resource privileges. Only use behind a per-request policy.
// Client-side password submission still requires a verified source pin.
func (d *Device) AdmissionServerTLS(protocol string) (*tls.Config, error) {
	if d == nil || len(d.key) == 0 || len(protocol) == 0 || len(protocol) > 255 {
		return nil, errors.New("source identity and ALPN protocol required")
	}
	return d.config(true, protocol, func(leaf *x509.Certificate, sum [sha256.Size]byte) bool {
		_, validType := leaf.PublicKey.(ed25519.PublicKey)
		return validType && hex.EncodeToString(sum[:]) != d.fingerprint
	}), nil
}

func (d *Device) config(server bool, protocol string, accept func(*x509.Certificate, [sha256.Size]byte) bool) *tls.Config {
	cfg := &tls.Config{MinVersion: tls.VersionTLS13,
		NextProtos: []string{protocol}, SessionTicketsDisabled: true,
		VerifyConnection: func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) != 1 || state.NegotiatedProtocol != protocol {
				return fmt.Errorf("%w: missing certificate or incompatible protocol", ErrPeerIdentity)
			}
			leaf := state.PeerCertificates[0]
			sum := sha256.Sum256(leaf.RawSubjectPublicKeyInfo)
			if !accept(leaf, sum) {
				return fmt.Errorf("%w: peer fingerprint mismatch", ErrPeerIdentity)
			}
			now := time.Now()
			if now.Before(leaf.NotBefore) || now.After(leaf.NotAfter) {
				return fmt.Errorf("%w: peer certificate outside validity period", ErrPeerIdentity)
			}
			return nil
		}}
	if server {
		cfg.ClientAuth = tls.RequireAnyClientCert
		cfg.GetCertificate = func(*tls.ClientHelloInfo) (*tls.Certificate, error) { return d.certificateAt(time.Now()) }
	} else {
		// The SPKI pin verifies the peer independently of DNS, public CAs and changing addresses.
		cfg.InsecureSkipVerify = true
		cfg.GetClientCertificate = func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return d.certificateAt(time.Now()) }
	}
	return cfg
}
