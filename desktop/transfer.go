package desktop

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"faxcaelestis/catalog"
	"faxcaelestis/exchange"
	"faxcaelestis/session"
)

// Task is the local receiver's record. Destination is a local path and never goes on the wire.
type Task struct {
	ID          string          `json:"id"`
	Peer        string          `json:"peer"`
	Path        string          `json:"path"`
	Name        string          `json:"name"`
	Kind        string          `json:"kind"`
	Destination string          `json:"destination"`
	Status      string          `json:"status"`
	Done        int64           `json:"done"`
	Total       int64           `json:"total"`
	Error       string          `json:"error,omitempty"`
	Reason      string          `json:"reason,omitempty"`
	ResumeName  string          `json:"resumeName,omitempty"` // Original basename after "keep both".
	Created     time.Time       `json:"created"`
	Updated     time.Time       `json:"updated"`
	Replace     *transferTarget `json:"replace,omitempty"`
	ExportTree  string          `json:"exportTree,omitempty"` // Android's local SAF target until the host acknowledges export.
}

// A verified download can still be the input of a pending Android export.
// Keep its record and destination reserved until the host has saved the result.
func (t *Task) inHistory() bool { return t.Status == "completed" && t.ExportTree == "" }

type transferTarget struct {
	Size     int64     `json:"size"`
	Modified time.Time `json:"modified"`
	Identity string    `json:"identity"`
}

type TransferItem struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	Size int64  `json:"size"`
}
type fetchRequest struct {
	Peer        string         `json:"peer"`
	Destination string         `json:"destination"`
	Items       []TransferItem `json:"items"`
	Conflict    string         `json:"conflict"`
	ExportTree  string         `json:"exportTree,omitempty"`
}
type transferConflict struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Path        string `json:"path"`
	Replaceable bool   `json:"replaceable"`
}
type fetchResult struct {
	IDs       []string           `json:"ids"`
	Conflicts []transferConflict `json:"conflicts"`
	Skipped   []string           `json:"skipped"`
}
type transferRun struct {
	stop  context.CancelFunc
	ended chan struct{}
}

type Transfers struct {
	mu        sync.Mutex
	wake      *sync.Cond
	ctx       context.Context
	stop      context.CancelFunc
	group     sync.WaitGroup
	dir       string
	resolve   func(string) (*session.Session, error)
	candidate func(peer, path string) string
	tasks     []*Task
	running   map[string]*transferRun
	storeErr  error
}

const maxCompletedTasks = 200

func NewTransfers(ctx context.Context, dir string, resolve func(string) (*session.Session, error)) (*Transfers, error) {
	return newTransfers(ctx, dir, resolve, nil)
}

// NewTransfers binds this profile's queue to its authenticated sessions and
// its most recently materialized clipboard files.
func (a *App) NewTransfers(ctx context.Context, dir string) (*Transfers, error) {
	return newTransfers(ctx, dir, a.Session, a.clipboardCandidate)
}

func newTransfers(ctx context.Context, dir string, resolve func(string) (*session.Session, error), candidate func(string, string) string) (*Transfers, error) {
	if ctx == nil || !filepath.IsAbs(dir) {
		return nil, fs.ErrInvalid
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(filepath.Join(dir, "transfers-v1.json"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var tasks []*Task
	if err == nil {
		if err = json.Unmarshal(data, &tasks); err != nil {
			return nil, fmt.Errorf("读取传输记录: %w", err)
		}
	}
	ids := map[string]bool{}
	for _, t := range tasks {
		if t == nil || !validTransferToken(t.ID, 16) || ids[t.ID] || !validTransferToken(t.Peer, 32) || !validTransferPath(t.Path) || !validTransferDestination(t.Destination) || (t.ResumeName != "" && !catalog.ValidName(t.ResumeName)) {
			return nil, errors.New("传输记录含无效标识或路径")
		}
		ids[t.ID] = true
		switch t.Status {
		case "queued", "running":
			t.Status = "interrupted"
			t.Error = "上次退出时尚未完成，可继续获取"
		case "completed", "paused", "interrupted":
		default:
			return nil, errors.New("传输状态无效")
		}
	}
	live, stop := context.WithCancel(ctx)
	q := &Transfers{ctx: live, stop: stop, dir: filepath.Clean(dir), resolve: resolve, candidate: candidate, tasks: tasks, running: make(map[string]*transferRun)}
	q.wake = sync.NewCond(&q.mu)
	context.AfterFunc(live, func() { q.mu.Lock(); q.wake.Broadcast(); q.mu.Unlock() })
	for range 3 {
		q.group.Go(q.worker)
	}
	return q, nil
}

func validTransferToken(value string, length int) bool {
	if len(value) != length*2 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func (q *Transfers) Close() {
	q.stop()
	q.group.Wait()
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.storeErr != nil {
		_ = q.saveLocked()
	}
}

func (q *Transfers) saveLocked() (result error) {
	defer func() { q.storeErr = result }()
	f, err := os.CreateTemp(q.dir, ".faxcaelestis-tasks-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(q.tasks)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(q.dir, "transfers-v1.json"))
}

func (q *Transfers) Call(ctx context.Context, op string, data json.RawMessage) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if op == "fetch" {
		var in fetchRequest
		if err := json.Unmarshal(data, &in); err != nil {
			return nil, err
		}
		return q.enqueue(in)
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.ctx.Err() != nil {
		return nil, fs.ErrClosed
	}
	switch op {
	case "tasks":
		rows := make([]Task, 0, len(q.tasks))
		for i := len(q.tasks) - 1; i >= 0; i-- {
			t := *q.tasks[i]
			t.Replace = nil
			t.ResumeName = ""
			if q.storeErr != nil && t.Error == "" {
				t.Error = "未能保存最新任务记录：" + q.storeErr.Error()
			}
			rows = append(rows, t)
		}
		return rows, nil
	case "exportAck":
		var arg struct {
			IDs []string `json:"ids"`
		}
		if err := json.Unmarshal(data, &arg); err != nil {
			return nil, err
		}
		ids := make(map[string]bool, len(arg.IDs))
		for _, id := range arg.IDs {
			ids[id] = true
		}
		original := slices.Clone(q.tasks)
		changed := false
		for i, t := range q.tasks {
			if t.Status == "completed" && t.ExportTree != "" && ids[t.ID] {
				done := *t
				done.ExportTree = ""
				q.tasks[i] = &done
				changed = true
			}
		}
		if !changed {
			return true, nil
		}
		q.trimHistoryLocked()
		if err := q.saveLocked(); err != nil {
			q.tasks = original
			return nil, err
		}
		return true, nil
	case "historyClear":
		original := slices.Clone(q.tasks)
		q.tasks = slices.DeleteFunc(q.tasks, (*Task).inHistory)
		if err := q.saveLocked(); err != nil {
			q.tasks = original
			return nil, err
		}
		return true, nil
	case "pause", "resume", "discard":
	default:
		return nil, fmt.Errorf("不支持的传输操作 %q", op)
	}
	var arg struct {
		ID           string `json:"id"`
		KeepBoth     bool   `json:"keepBoth"`
		CreateFolder bool   `json:"createFolder"`
	}
	if err := json.Unmarshal(data, &arg); err != nil {
		return nil, err
	}
	i := slices.IndexFunc(q.tasks, func(t *Task) bool { return t.ID == arg.ID })
	if i < 0 {
		return nil, fs.ErrNotExist
	}
	t := q.tasks[i]
	if t.Status == "completed" {
		return nil, errors.New("此项已经完成")
	}
	if run := q.running[t.ID]; run != nil {
		if op == "resume" {
			return nil, errors.New("此项正在获取")
		}
		run.stop()
		q.mu.Unlock()
		select {
		case <-run.ended:
		case <-ctx.Done():
			q.mu.Lock()
			return nil, ctx.Err()
		}
		q.mu.Lock()
		// Another window may have reached the same task while the worker drained.
		i = slices.Index(q.tasks, t)
		if i < 0 {
			return nil, fs.ErrNotExist
		}
		if t.Status == "completed" {
			return nil, errors.New("此项已经完成")
		}
		if _, busy := q.running[t.ID]; busy {
			return nil, errors.New("其他窗口已恢复此项，请重试")
		}
	}
	prior := *t
	switch op {
	case "resume":
		if t.Status == "queued" {
			return nil, errors.New("此项已在队列中")
		}
		if arg.CreateFolder {
			if t.Reason != "folder" {
				return nil, errors.New("任务状态已变化")
			}
			if err := q.checkFolder(filepath.Dir(t.Destination), true); err != nil {
				return nil, err
			}
		}
		if arg.KeepBoth {
			if t.Reason != "conflict" {
				return nil, errors.New("任务状态已变化")
			}
			if err := q.checkFolder(filepath.Dir(t.Destination), false); err != nil {
				return nil, err
			}
			base := filepath.Join(filepath.Dir(t.Destination), filepath.Base(filepath.FromSlash(t.Path)))
			dest, err := transferCopyName(base, t.Kind == "folder", q.claimsLocked())
			if err != nil {
				return nil, err
			}
			if t.ResumeName == "" {
				t.ResumeName = filepath.Base(t.Destination)
			}
			t.Destination = dest
		}
		t.Status = "queued"
		t.Error, t.Reason = "", ""
	case "pause":
		t.Status = "paused"
		t.Error, t.Reason = "", ""
	case "discard":
		if err := q.cleanTask(t); err != nil {
			return nil, err
		}
		q.tasks = slices.Delete(q.tasks, i, i+1)
	}
	t.Updated = time.Now().UTC()
	if err := q.saveLocked(); err != nil {
		if op == "discard" {
			q.tasks = slices.Insert(q.tasks, i, t)
		}
		*t = prior
		return nil, err
	}
	q.wake.Broadcast()
	return true, nil
}

func (q *Transfers) claimsLocked() map[string]bool {
	claims := make(map[string]bool)
	for _, t := range q.tasks {
		if !t.inHistory() {
			claims[strings.ToUpper(t.Destination)] = true
			if t.ResumeName != "" && t.Replace == nil && t.Kind != "folder" {
				claims[strings.ToUpper(filepath.Join(filepath.Dir(t.Destination), t.ResumeName))] = true
			}
		}
	}
	return claims
}

func (q *Transfers) enqueue(in fetchRequest) (fetchResult, error) {
	out := fetchResult{IDs: []string{}, Conflicts: []transferConflict{}, Skipped: []string{}}
	if in.Conflict == "" {
		in.Conflict = "ask"
	}
	if !validTransferToken(in.Peer, 32) || len(in.Items) == 0 || len(in.Items) > 4096 || !slices.Contains([]string{"ask", "keep", "skip", "replace"}, in.Conflict) {
		return out, fs.ErrInvalid
	}
	for _, it := range in.Items {
		if !validTransferPath(it.ID) || it.Name != filepath.Base(filepath.FromSlash(it.ID)) || it.Size < 0 {
			return out, errors.New("无效的资源路径或名称")
		}
	}
	if !validTransferDestination(in.Destination) {
		return out, errors.New("接收位置必须是有效的绝对目录")
	}
	in.Destination = filepath.Clean(in.Destination)
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.ctx.Err() != nil {
		return out, fs.ErrClosed
	}
	if err := q.checkFolder(in.Destination, true); err != nil {
		return out, err
	}
	claims := q.claimsLocked()
	var fresh []*Task
	seen := make(map[string]bool)
	for _, it := range in.Items {
		if seen[it.ID] {
			continue
		}
		seen[it.ID] = true
		dst := filepath.Join(in.Destination, it.Name)
		existing, err := os.Lstat(dst)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return out, err
		}
		busy := claims[strings.ToUpper(dst)]
		var replace *transferTarget
		if existing != nil || busy {
			canReplace := !busy && existing != nil && existing.Mode().IsRegular() && !transferLink(existing) && it.Kind != "folder"
			switch in.Conflict {
			case "skip":
				out.Skipped = append(out.Skipped, it.ID)
				continue
			case "keep":
				dst, err = transferCopyName(dst, it.Kind == "folder", claims)
				if err != nil {
					return out, err
				}
			case "replace":
				if !canReplace {
					return out, errors.New("目录或已在获取的目标请保留两份或跳过")
				}
				replace, err = transferFileStamp(dst)
				if err != nil {
					return out, err
				}
			case "ask":
				out.Conflicts = append(out.Conflicts, transferConflict{it.ID, it.Name, dst, canReplace})
				continue
			}
		}
		claims[strings.ToUpper(dst)] = true
		var token [16]byte
		if _, err := rand.Read(token[:]); err != nil {
			return out, err
		}
		now := time.Now().UTC()
		t := &Task{ID: hex.EncodeToString(token[:]), Peer: in.Peer, Path: it.ID, Name: it.Name, Kind: it.Kind, Destination: dst, Status: "queued", Total: it.Size, Replace: replace, Created: now, Updated: now, ExportTree: in.ExportTree}
		fresh = append(fresh, t)
	}
	if len(out.Conflicts) > 0 || len(fresh) == 0 {
		return out, nil
	}
	before := len(q.tasks)
	q.tasks = append(q.tasks, fresh...)
	if err := q.saveLocked(); err != nil {
		q.tasks = q.tasks[:before]
		return out, err
	}
	for _, t := range fresh {
		out.IDs = append(out.IDs, t.ID)
	}
	q.wake.Broadcast()
	return out, nil
}

func (q *Transfers) worker() {
	for {
		q.mu.Lock()
		var next *Task
		for q.ctx.Err() == nil && next == nil {
			for _, t := range q.tasks {
				if t.Status == "queued" {
					next = t
					break
				}
			}
			if next == nil {
				q.wake.Wait()
			}
		}
		if q.ctx.Err() != nil {
			q.mu.Unlock()
			return
		}
		next.Status = "running"
		ctx, stop := context.WithCancel(q.ctx)
		run := &transferRun{stop, make(chan struct{})}
		q.running[next.ID] = run
		input := *next
		q.mu.Unlock()
		var last time.Time
		update := func(done, total int64) {
			if done != total && done != 0 && time.Since(last) < 120*time.Millisecond {
				return
			}
			q.mu.Lock()
			next.Done = done
			next.Total = total
			q.mu.Unlock()
			last = time.Now()
		}
		err := q.receive(ctx, &input, update)
		q.mu.Lock()
		stop()
		next.Updated = time.Now().UTC()
		if err != nil {
			next.Status = "interrupted"
			next.Reason, next.Error = transferFailure(err)
		} else {
			next.Status = "completed"
			next.Error = ""
			next.ResumeName = ""
			next.Done = next.Total
		}
		delete(q.running, next.ID)
		if next.inHistory() {
			q.trimHistoryLocked()
		}
		_ = q.saveLocked()
		close(run.ended)
		q.mu.Unlock()
	}
}

func (q *Transfers) trimHistoryLocked() {
	if len(q.tasks) <= maxCompletedTasks {
		return
	}
	// A batch acknowledgement can release many entries at once.
	completed := 0
	for _, t := range q.tasks {
		if t.inHistory() {
			completed++
		}
	}
	q.tasks = slices.DeleteFunc(q.tasks, func(t *Task) bool {
		if completed <= maxCompletedTasks || !t.inHistory() {
			return false
		}
		completed--
		return true
	})
}

var errDestinationChanged = errors.New("同名文件在确认替换后发生了变化，已保留原件")
var errReceiveFolder = errors.New("接收目录不存在")

func transferFailure(err error) (reason, message string) {
	var status *exchange.StatusError
	if errors.As(err, &status) {
		switch status.StatusCode {
		case 401, 403:
			return "access", "来源设备已拒绝访问。恢复授权后可继续。"
		case 404, 410:
			return "missing", "来源资源已失效或不再开放，请检查对方开放区。"
		case 429, 503:
			return "busy", "来源设备忙，请稍后重试。"
		}
	}
	switch {
	case errors.Is(err, exchange.ErrRevoked):
		return "access", "访问授权已撤销。恢复授权后可继续。"
	case errors.Is(err, catalog.ErrUnavailable):
		return "missing", "来源资源当前不可用，请检查对方开放区。"
	case errors.Is(err, context.Canceled):
		return "", "获取已中断，可继续。"
	case errors.Is(err, session.ErrNoRoute), errors.Is(err, session.ErrRoutesChanged), errors.Is(err, exchange.ErrLink):
		return "offline", "设备离线或连接中断。重新连接后可继续。"
	case errors.Is(err, errReceiveFolder):
		return "folder", "接收目录已不存在。请检查存储设备是否已连接，或重新创建该目录。"
	case errors.Is(err, errDestinationChanged):
		return "conflict", errDestinationChanged.Error()
	case errors.Is(err, fs.ErrExist):
		return "conflict", "目标已存在，已保留现有文件。若上次异常退出，可核对该文件后清除此记录。"
	case errors.Is(err, fs.ErrPermission):
		return "storage", "无法写入接收位置。请关闭占用文件的应用，并检查目录写入权限。"
	default:
		return "", err.Error()
	}
}
