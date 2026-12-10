package desktop

import (
	"context"
	"errors"
	"faxcaelestis/catalog"
	"io/fs"
	"net"
	"net/http"
	"path"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	resourceSearchEndpoint = "/app/resource-search/v1"
	maxSearchItems         = 200
	maxSearchDirs          = 1024
	searchBudget           = 8 * time.Second
)

var errSearchBusy = errors.New("此设备正在搜索，请稍后再试")

type searchItem struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Temporary bool   `json:"temporary,omitempty"`
	Available bool   `json:"available"`
}

type searchResults struct {
	Items     []searchItem `json:"items"`
	Truncated bool         `json:"truncated"`
}

type sourceSearch struct{ cancel context.CancelFunc }

func searchTerm(query string) (string, error) {
	q := strings.TrimSpace(query)
	if q == "" || len(q) > 1024 || !utf8.ValidString(q) {
		return "", errors.New("请输入有效的资源名称或其中一部分")
	}
	return strings.ToLower(q), nil
}

func (a *App) search(ctx context.Context, peer, query string) (searchResults, error) {
	term, err := searchTerm(query)
	if err != nil {
		return searchResults{}, err
	}
	if peer == "local" {
		return a.searchOwn(ctx, term, nil)
	}
	var result searchResults
	if err := a.fetch(ctx, peer, "search", term, false, &result); err != nil {
		var netErr net.Error
		if errors.As(err, &netErr) {
			return searchResults{}, errors.New("无法联系对方设备，请重新搜索")
		}
		return searchResults{}, err
	}
	if result.Items == nil || len(result.Items) > maxSearchItems {
		return searchResults{}, fs.ErrInvalid
	}
	seen := make(map[string]bool, len(result.Items))
	for i := range result.Items {
		row := &result.Items[i]
		if !row.Available || !validTransferPath(row.ID) || path.Base(row.ID) != row.Name || !strings.Contains(strings.ToLower(row.Name), term) || seen[row.ID] {
			return searchResults{}, fs.ErrInvalid
		}
		seen[row.ID] = true
		switch row.Kind {
		case "file", "folder", "image", "video", "text", "code", "zip":
		default:
			row.Kind = "file"
		}
	}
	return result, ctx.Err()
}

func (a *App) serveSearch(w http.ResponseWriter, r *http.Request, query string) {
	term, err := searchTerm(query)
	if err != nil {
		http.Error(w, "invalid query", http.StatusBadRequest)
		return
	}
	_, err = a.searchOwn(r.Context(), term, w)
	if err == nil {
		return
	}
	code := http.StatusConflict
	if errors.Is(err, errSearchBusy) {
		code = http.StatusTooManyRequests
	} else if r.Context().Err() != nil {
		code = http.StatusForbidden
	}
	http.Error(w, http.StatusText(code), code)
}

// An explicit registration withdrawal cancels even a completed scan that is
// still writing results. A peer's policy lease is inherited through ctx.
func (a *App) searchOwn(ctx context.Context, term string, w http.ResponseWriter) (searchResults, error) {
	a.areaMu.Lock()
	if len(a.searches) >= 2 {
		a.areaMu.Unlock()
		return searchResults{}, errSearchBusy
	}
	// Include time spent delivering the bounded response to a slow peer.
	op, cancel := context.WithTimeout(ctx, 20*time.Second)
	lease := &sourceSearch{cancel}
	if a.searches == nil {
		a.searches = make(map[*sourceSearch]struct{})
	}
	a.searches[lease] = struct{}{}
	a.areaMu.Unlock()
	defer func() {
		a.areaMu.Lock()
		delete(a.searches, lease)
		a.areaMu.Unlock()
		cancel()
	}()
	scan, endScan := context.WithTimeout(op, searchBudget)
	result, err := a.scanNames(scan, term)
	endScan()
	if op.Err() != nil {
		if ctx.Err() == nil {
			return searchResults{}, errors.New("开放区已变化或搜索已超时，请重新搜索")
		}
		return searchResults{}, op.Err()
	}
	if err != nil {
		return searchResults{}, err
	}
	if w != nil {
		err = writeAuthorizedJSON(op, w, result)
	}
	return result, err
}

func (a *App) scanNames(ctx context.Context, term string) (searchResults, error) {
	result := searchResults{Items: []searchItem{}}
	matches := func(name string) bool { return strings.Contains(strings.ToLower(name), term) }
	// Shallow matches are returned first. Both the work queue and result set
	// have fixed ceilings even for trees containing mostly empty directories.
	var dirs []string
	add := func(id, name, kind string, temporary bool) bool {
		if !validTransferPath(id) {
			result.Truncated = true
			return true
		}
		if kind == "folder" {
			if len(dirs) < maxSearchDirs {
				dirs = append(dirs, id)
			} else {
				result.Truncated = true
			}
		}
		if matches(name) {
			if len(result.Items) >= maxSearchItems {
				result.Truncated = true
				return false
			}
			result.Items = append(result.Items, searchItem{ID: id, Name: name, Kind: kind, Temporary: temporary, Available: true})
		}
		return true
	}
	root, err := a.rows(ctx, "", false)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			result.Truncated = true
			return result, nil
		}
		return searchResults{}, err
	}
	for _, row := range root {
		if row.Available && !add(row.ID, row.Name, row.Kind, row.Temporary) {
			return result, nil
		}
	}
	for i := 0; i < len(dirs); i++ {
		dir := dirs[i]
		var entries []catalog.Entry
		var err error
		if doc := a.document(dir); doc != nil {
			entries, err = doc.List(ctx, dir)
		} else {
			entries, err = a.local.ListMatching(ctx, dir, matches)
		}
		if err != nil {
			result.Truncated = true
			if ctx.Err() != nil {
				break
			}
			continue
		}
		for _, entry := range entries {
			if !entry.Unavailable && !add(resourceID(dir, entry.Name), entry.Name, kind(entry.Name, entry.Dir), false) {
				return result, nil
			}
		}
	}
	return result, nil
}
