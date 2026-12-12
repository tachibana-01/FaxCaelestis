package desktop

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"io/fs"
	"net/http"
	"os"

	"faxcaelestis/catalog"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"
)

var errPreviewBusy = errors.New("其他图片正在生成预览，请稍后重试")

// Older clients accept PNG for clipboard image content, regardless of the
// encoding preserved in an Android gallery registration.
var platformClipboardPNG func(context.Context, string) ([]byte, error)

type previewResult struct {
	SourcePath string `json:"sourcePath,omitempty"`
	Kind       string `json:"kind"`
	Text       string `json:"text,omitempty"`
	Data       string `json:"data,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"`
}

func (v previewResult) validate(original bool) error {
	if v.SourcePath != "" {
		return fs.ErrInvalid
	}
	if original {
		if !v.Truncated && (v.Kind == "text" && len(v.Text) <= 4<<20 && v.Data == "" ||
			v.Kind == "image" && len(v.Data) <= base64.StdEncoding.EncodedLen(16<<20)+22 && strings.HasPrefix(v.Data, "data:image/png;base64,") && v.Text == "") {
			return nil
		}
		return fs.ErrInvalid
	}
	switch v.Kind {
	case "unsupported":
		if v.Text == "" && v.Data == "" {
			return nil
		}
	case "text":
		if len(v.Text) <= 64<<10 && v.Data == "" {
			return nil
		}
	case "image":
		if len(v.Data) < 7<<20 && (strings.HasPrefix(v.Data, "data:image/png;base64,") || strings.HasPrefix(v.Data, "data:image/jpeg;base64,")) && v.Text == "" {
			return nil
		}
	}
	return fs.ErrInvalid
}

// Keep the authorized handle live through the final network write. Both
// policy changes and withdrawal of the last registration cancel the same op.
func (a *App) content(ctx context.Context, path string, thumbnail, original bool, send func(context.Context, previewResult) error) (previewResult, error) {
	var empty previewResult
	if doc := a.document(path); doc != nil {
		if original {
			return empty, fs.ErrNotExist
		}
		op, done := doc.operation(ctx)
		defer done()
		file, err := doc.Open(op, path)
		if err != nil {
			return empty, err
		}
		defer file.Close()
		result, err := a.previewFile(op, nil, file, path, thumbnail, false)
		if err != nil {
			return empty, err
		}
		if op.Err() != nil {
			return empty, op.Err()
		}
		if send != nil {
			return empty, send(op, result)
		}
		return result, nil
	}
	pos := a.provider(path)
	var kt string
	if original {
		a.areaMu.Lock()
		kt = a.tempNames[path]
		a.areaMu.Unlock()
		if pos != a.temps || (kt != "text" && kt != "image") {
			return empty, fs.ErrNotExist
		}
	}
	f, op, release, err := pos.OpenRead(ctx, path)
	if err != nil {
		return empty, err
	}
	defer release()
	var result previewResult
	if original {
		// Original clipboard images may be 16 MiB before base64 encoding.
		// Keep their memory budget bounded until the peer finishes reading.
		select {
		case a.previewSlots <- struct{}{}:
			defer func() { <-a.previewSlots }()
		case <-op.Done():
			return empty, op.Err()
		case <-time.After(1500 * time.Millisecond):
			return empty, errPreviewBusy
		}
		result, err = originalFile(op, f, kt)
	} else {
		result, err = a.previewFile(op, pos, f, path, thumbnail, send == nil)
	}
	if err != nil {
		return empty, err
	}
	if err = op.Err(); err != nil {
		return empty, err
	}
	if err = pos.ConfirmRead(f); err != nil {
		return empty, err
	}
	if send != nil {
		err = send(op, result)
		return empty, err
	}
	return result, nil
}
func (a *App) serveContent(w http.ResponseWriter, r *http.Request, path string, original bool) {
	_, err := a.content(r.Context(), path, r.URL.Query().Get("thumbnail") == "true", original, func(op context.Context, result previewResult) error {
		return writeAuthorizedJSON(op, w, result)
	})
	if err == nil {
		return
	}
	code := 404
	if errors.Is(err, errPreviewBusy) {
		code = 429
	} else if errors.Is(err, context.Canceled) || errors.Is(err, fs.ErrPermission) {
		code = 403
	}
	http.Error(w, http.StatusText(code), code)
}

// Keep revocation effective through the last network write, including when a
// slow recipient has filled the socket's send buffer.
func writeAuthorizedJSON(ctx context.Context, w http.ResponseWriter, value any) error {
	controller := http.NewResponseController(w)
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { _ = controller.SetWriteDeadline(time.Now()); close(done) })
	defer func() {
		if !stop() {
			<-done
		}
	}()
	if err := ctx.Err(); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(value); err != nil || ctx.Err() != nil {
		panic(http.ErrAbortHandler)
	}
	if err := controller.Flush(); err != nil {
		panic(http.ErrAbortHandler)
	}
	return nil
}

func originalFile(ctx context.Context, f *os.File, kt string) (previewResult, error) {
	var none previewResult
	if kt == "text" {
		data, err := readLimited(f, 4<<20)
		if err != nil {
			return none, err
		}
		return previewResult{Kind: "text", Text: string(data)}, nil
	}
	var signature [8]byte
	_, err := f.ReadAt(signature[:], 0)
	if err != nil {
		return none, err
	}
	var data []byte
	if string(signature[:]) == "\x89PNG\r\n\x1a\n" {
		data, err = readLimited(f, 16<<20)
	} else {
		name := filepath.Base(f.Name())
		if platformClipboardPNG == nil || !(strings.HasPrefix(name, "clip-photo-") || strings.HasPrefix(name, "clip-share-")) || !strings.HasSuffix(name, ".fcdata") {
			return none, errors.New("此图片无法复制到剪贴板，可获取原文件")
		}
		data, err = platformClipboardPNG(ctx, name)
	}
	if err != nil {
		return none, err
	}
	return previewResult{Kind: "image", Data: "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)}, nil
}

func (a *App) previewFile(op context.Context, pos *catalog.Positions, f *os.File, path string, thumbnail, local bool) (previewResult, error) {
	var empty previewResult
	category := kind(path, false)
	if pos == a.temps {
		a.areaMu.Lock()
		category = a.tempNames[path]
		a.areaMu.Unlock()
	}
	unsupported := func() (previewResult, error) {
		if local && pos == a.local && (category == "image" || category == "video") {
			root, rel, _ := strings.Cut(path, "/")
			for _, reg := range pos.Registrations() {
				if reg.Name == root {
					return previewResult{Kind: "shell", SourcePath: filepath.Join(reg.Path, filepath.FromSlash(rel))}, nil
				}
			}
			return empty, fs.ErrNotExist
		}
		return previewResult{Kind: "unsupported"}, nil
	}
	info, err := f.Stat()
	if err != nil {
		return empty, err
	}
	var result previewResult
	switch category {
	case "text", "code":
		data, e := io.ReadAll(io.LimitReader(f, 16<<10))
		if e != nil {
			return empty, e
		}
		result = decodeText(data, info.Size() > int64(len(data)))
	case "image":
		switch strings.ToLower(filepath.Ext(path)) {
		case ".png", ".jpg", ".jpeg", ".gif":
		default:
			return unsupported()
		}
		if info.Size() > 32<<20 {
			return unsupported()
		}
		// Bound decoded pixels and concurrent decoders rather than pulling entire
		// image files to the receiver whenever their rows enter a viewport.
		select {
		case a.previewSlots <- struct{}{}:
			defer func() { <-a.previewSlots }()
		case <-op.Done():
			return empty, op.Err()
		case <-time.After(1500 * time.Millisecond):
			return empty, errPreviewBusy
		}
		config, _, e := image.DecodeConfig(f)
		if e != nil {
			return empty, errors.New("无法读取图片")
		}
		if config.Width <= 0 || config.Height <= 0 || int64(config.Width)*int64(config.Height) > 26_000_000 {
			return unsupported()
		}
		if _, e = f.Seek(0, 0); e != nil {
			return empty, e
		}
		original, _, e := image.Decode(io.LimitReader(f, 32<<20))
		if e != nil {
			return empty, errors.New("图片解码失败")
		}
		size := 1024
		if thumbnail {
			size = 192
		}
		result, e = imagePreview(op, original, size)
		if e != nil {
			return empty, e
		}
	default:
		return unsupported()
	}
	return result, nil
}
func decodeText(data []byte, truncated bool) previewResult {
	unsupported := previewResult{Kind: "unsupported"}
	var s string
	if len(data) >= 2 && (bytes.HasPrefix(data, []byte{0xff, 0xfe}) || bytes.HasPrefix(data, []byte{0xfe, 0xff})) {
		var order binary.ByteOrder = binary.LittleEndian
		if data[0] == 0xfe {
			order = binary.BigEndian
		}
		words := make([]uint16, 0, len(data)/2)
		for i := 2; i+1 < len(data); i += 2 {
			words = append(words, order.Uint16(data[i:]))
		}
		if truncated && len(words) > 0 && 0xd800 <= words[len(words)-1] && words[len(words)-1] <= 0xdbff {
			words = words[:len(words)-1]
		}
		s = string(utf16.Decode(words))
	} else {
		data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
		if truncated && len(data) > 0 && !utf8.Valid(data) {
			for i := len(data) - 1; i >= 0 && i >= len(data)-4; i-- {
				if utf8.RuneStart(data[i]) {
					if !utf8.FullRune(data[i:]) {
						data = data[:i]
					}
					break
				}
			}
		}
		if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
			return unsupported
		}
		s = string(data)
	}
	return previewResult{Kind: "text", Text: s, Truncated: truncated}
}
func imagePreview(ctx context.Context, src image.Image, maxSize int) (previewResult, error) {
	var result previewResult
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	long := max(w, h)
	if long > maxSize {
		w = max(1, w*maxSize/long)
		h = max(1, h*maxSize/long)
	}
	scaled := image.NewRGBA(image.Rect(0, 0, w, h))
	opaque := true
	for y := 0; y < h; y++ {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		for x := 0; x < w; x++ {
			// Sample the centers of four equal quadrants of the corresponding source cell.
			var r, g, bl, alpha uint32
			for _, dy := range [2]int{1, 3} {
				for _, dx := range [2]int{1, 3} {
					px := b.Min.X + int(int64(4*x+dx)*int64(b.Dx())/int64(4*w))
					py := b.Min.Y + int(int64(4*y+dy)*int64(b.Dy())/int64(4*h))
					cr, cg, cb, ca := src.At(px, py).RGBA()
					r += cr
					g += cg
					bl += cb
					alpha += ca
				}
			}
			c := color.RGBA{R: uint8(r / 1028), G: uint8(g / 1028), B: uint8(bl / 1028), A: uint8(alpha / 1028)}
			opaque = opaque && c.A == 255
			scaled.SetRGBA(x, y, c)
		}
	}
	var out bytes.Buffer
	format := "jpeg"
	var err error
	if opaque {
		err = jpeg.Encode(&out, scaled, &jpeg.Options{Quality: 86})
	} else {
		format = "png"
		err = png.Encode(&out, scaled)
	}
	if err != nil {
		return result, err
	}
	return previewResult{Kind: "image", Data: fmt.Sprintf("data:image/%s;base64,%s", format, base64.StdEncoding.EncodeToString(out.Bytes()))}, nil
}
