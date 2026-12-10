// Package exchange implements authenticated-peer listing and resumable pulls.
// Handler must be served behind transport authentication for its catalog's peer.
package exchange

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"strconv"

	"faxcaelestis/catalog"
)

const (
	sizeHeader       = "X-Fax-Size"
	offsetHeader     = "X-Fax-Offset"
	prefixHeader     = "X-Fax-Prefix-Sha256"
	digestTrailer    = "X-Fax-Sha256"
	resultTrailer    = "X-Fax-Result"
	maxListingsBytes = 8 << 20
	blockSize        = 128 << 10
)

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// Source opens authorized, stable-size regular files. Each Open transfers
// ownership of a handle to the handler. Reads use ReadAt and ignore its offset.
type Source interface {
	List(context.Context, string) ([]catalog.Entry, error)
	Open(context.Context, string) (*os.File, error)
}

// fileHandler allows up to eight concurrent file operations on this source.
type openRead func(context.Context, string) (*os.File, context.Context, func(), error)

func fileHandler(list func(context.Context, string) ([]catalog.Entry, error), open openRead, confirm func(*os.File) error) http.Handler {
	slots := make(chan struct{}, 8)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if r.ContentLength != 0 || len(r.TransferEncoding) != 0 || len(r.URL.RawQuery) > 16384 {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		params, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(params) != 1 || len(params["path"]) != 1 || len(params.Get("path")) > 4096 {
			http.Error(w, "invalid query", http.StatusBadRequest)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			http.Error(w, "busy", http.StatusTooManyRequests)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		path := params.Get("path")
		switch r.URL.Path {
		case "/v1/list":
			entries, err := list(r.Context(), path)
			if errors.Is(context.Cause(r.Context()), fs.ErrPermission) {
				http.Error(w, "authorization revoked", http.StatusForbidden)
				return
			}
			if err != nil {
				catalogError(w, err)
				return
			}
			if entries == nil {
				entries = []catalog.Entry{}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(entries)
		case "/v1/file":
			serveFile(w, r, open, confirm, path)
		default:
			http.NotFound(w, r)
		}
	})
}

func catalogError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, fs.ErrInvalid):
		http.Error(w, "invalid path", http.StatusBadRequest)
	case errors.Is(err, catalog.ErrLimit):
		http.Error(w, "listing limit reached", http.StatusUnprocessableEntity)
	default:
		http.Error(w, "item unavailable", http.StatusNotFound)
	}
}

func serveFile(w http.ResponseWriter, r *http.Request, open openRead, confirm func(*os.File) error, path string) {
	offset, err := strconv.ParseInt(r.Header.Get(offsetHeader), 10, 64)
	if err != nil || offset < 0 || len(r.Header.Values(offsetHeader)) != 1 {
		http.Error(w, "invalid offset", http.StatusBadRequest)
		return
	}
	prefix := r.Header.Get(prefixHeader)
	if len(r.Header.Values(prefixHeader)) > 1 || (offset == 0 && prefix != "") || (offset != 0 && len(prefix) != sha256.Size*2) {
		http.Error(w, "invalid prefix", http.StatusBadRequest)
		return
	}
	if _, err = hex.DecodeString(prefix); err != nil {
		http.Error(w, "invalid prefix", http.StatusBadRequest)
		return
	}
	f, op, release, err := open(r.Context(), path)
	if err != nil {
		if errors.Is(context.Cause(r.Context()), fs.ErrPermission) {
			http.Error(w, "authorization revoked", http.StatusForbidden)
			return
		}
		catalogError(w, err)
		return
	}
	defer release()
	if errors.Is(context.Cause(op), fs.ErrPermission) {
		http.Error(w, "authorization revoked", http.StatusForbidden)
		return
	}
	before, err := f.Stat()
	if err != nil {
		catalogError(w, err)
		return
	}
	hash := sha256.New()
	source := contextReader{op, io.NewSectionReader(f, 0, before.Size())}
	if offset > before.Size() {
		http.Error(w, "prefix changed", http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set(sizeHeader, strconv.FormatInt(before.Size(), 10))
	w.Header().Set(offsetHeader, strconv.FormatInt(offset, 10))
	w.Header().Add("Trailer", digestTrailer)
	w.Header().Add("Trailer", resultTrailer)
	w.WriteHeader(http.StatusOK)
	// During a pending write a final kernel-buffered block can still arrive.
	// A truncated read must never produce the success digest.
	proved := false
	defer func() {
		if !proved && errors.Is(context.Cause(op), fs.ErrPermission) {
			w.Header().Set(resultTrailer, "revoked")
		}
	}()
	if offset > 0 {
		// Hashing many GiB on slow storage can exceed the HTTP response-header
		// timeout. Release the headers before reading the prefix.
		if err = http.NewResponseController(w).Flush(); err != nil {
			return
		}
		if _, err = io.CopyN(hash, source, offset); err != nil {
			return
		}
		if hex.EncodeToString(hash.Sum(nil)) != prefix {
			w.Header().Set(resultTrailer, "prefix-changed")
			return
		}
	}
	output := io.MultiWriter(w, hash)
	remaining := before.Size() - offset
	if remaining > 0 {
		n, err := io.CopyBuffer(output, io.LimitReader(source, remaining), make([]byte, min(int64(blockSize), remaining)))
		if err != nil || n != remaining {
			return
		}
	}
	after, err := f.Stat()
	if err != nil || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) || op.Err() != nil {
		return
	}
	if confirm != nil && confirm(f) != nil {
		return
	}
	if op.Err() != nil {
		return
	}
	proved = true
	w.Header().Set(digestTrailer, hex.EncodeToString(hash.Sum(nil)))
}
