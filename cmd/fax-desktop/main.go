// fax-desktop owns one desktop profile for the lifetime of its parent's
// private pipes. Only the authenticated, read-only RA is exposed on the LAN.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"faxcaelestis/desktop"
)

type request struct {
	ID   uint64          `json:"id"`
	Op   string          `json:"op"`
	Args json.RawMessage `json:"args"`
}

type reply struct {
	ID    uint64 `json:"id"`
	Value any    `json:"value"`
	Error string `json:"error,omitempty"`
}

func serve(input io.Reader, output io.Writer, dir, name string) error {
	if !filepath.IsAbs(dir) {
		return errors.New("桌面数据目录必须是绝对路径")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app, err := desktop.Open(ctx, dir, name)
	if err != nil {
		return err
	}
	defer app.Close()
	queue, err := desktop.NewTransfers(ctx, dir, app.Session)
	if err != nil {
		return err
	}
	defer queue.Close()
	encoder := json.NewEncoder(output)
	var write sync.Mutex
	send := func(r reply) {
		write.Lock()
		defer write.Unlock()
		if encoder.Encode(r) != nil {
			cancel()
		}
	}
	var active sync.WaitGroup
	var searchMu sync.Mutex
	searches := make(map[string]context.CancelFunc)
	slots := make(chan struct{}, 40)
	reader := bufio.NewScanner(input)
	reader.Buffer(make([]byte, 16384), 40<<20)
	for reader.Scan() {
		var req request
		if err := json.Unmarshal(reader.Bytes(), &req); err != nil || req.ID == 0 {
			send(reply{Error: "无效的本机请求"})
			continue
		}
		// Register and cancel in pipe order. A fast edit/close can otherwise
		// overtake the goroutine that was about to start an earlier search.
		var searchID string
		if req.Op == "search" || req.Op == "cancelSearch" {
			var args struct{ SearchID string }
			if json.Unmarshal(req.Args, &args) != nil || args.SearchID == "" || len(args.SearchID) > 192 {
				send(reply{ID: req.ID, Error: "搜索请求标识无效"})
				continue
			}
			searchID = args.SearchID
			if req.Op == "cancelSearch" {
				searchMu.Lock()
				if stop := searches[searchID]; stop != nil {
					stop()
				}
				searchMu.Unlock()
				send(reply{ID: req.ID})
				continue
			}
		}
		select {
		case slots <- struct{}{}:
		default:
			send(reply{ID: req.ID, Error: "请求过多，请稍后重试"})
			continue
		}
		call, done := context.WithTimeout(ctx, 90*time.Second)
		if searchID != "" {
			searchMu.Lock()
			if searches[searchID] != nil {
				searchMu.Unlock()
				done()
				<-slots
				send(reply{ID: req.ID, Error: "此搜索已在进行"})
				continue
			}
			searches[searchID] = done
			searchMu.Unlock()
		}
		active.Add(1)
		go func() {
			defer active.Done()
			defer func() { <-slots }()
			defer done()
			if searchID != "" {
				defer func() {
					searchMu.Lock()
					delete(searches, searchID)
					searchMu.Unlock()
				}()
			}
			var value any
			var err error
			switch req.Op {
			case "tasks", "fetch", "pause", "resume", "discard", "historyClear":
				value, err = queue.Call(call, req.Op, req.Args)
			default:
				value, err = app.Call(call, req.Op, req.Args)
			}
			response := reply{ID: req.ID, Value: value}
			if err != nil {
				response.Error = err.Error()
			}
			send(response)
		}()
	}
	cancel()
	active.Wait()
	return reader.Err()
}

func main() {
	profile := flag.String("profile", "", "absolute private application profile")
	name := flag.String("name", "", "device display name (defaults to computer name)")
	flag.Parse()
	if *name == "" {
		*name, _ = os.Hostname()
	}
	if err := serve(os.Stdin, os.Stdout, *profile, *name); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
