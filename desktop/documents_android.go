package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"os"

	"golang.org/x/sys/unix"
)

func init() { documentBridge = callDocumentService }

func callDocumentService(ctx context.Context, op, uri string, path []string) (reply documentReply, file *os.File, err error) {
	socket, closeSocket, e := requestAndroidPlatform(ctx, map[string]any{"op": op, "uri": uri, "path": path})
	if e != nil {
		return reply, nil, e
	}
	defer closeSocket()
	var input io.Reader = socket
	if op == "open" {
		var data [4096]byte
		rights := make([]byte, unix.CmsgSpace(4))
		n, oob, _, _, e := socket.(*net.UnixConn).ReadMsgUnix(data[:], rights)
		if e != nil {
			return reply, nil, e
		}
		msgs, e := unix.ParseSocketControlMessage(rights[:oob])
		if e != nil {
			return reply, nil, e
		}
		for _, msg := range msgs {
			fds, e := unix.ParseUnixRights(&msg)
			if e != nil {
				continue
			}
			for _, fd := range fds {
				if file == nil {
					unix.CloseOnExec(fd)
					file = os.NewFile(uintptr(fd), "saf-document")
				} else {
					unix.Close(fd)
				}
			}
		}
		// Use the return value independently of the named result on error paths.
		opened := file
		defer func() {
			if err != nil && opened != nil {
				opened.Close()
			}
		}()
		input = io.MultiReader(bytes.NewReader(data[:n]), socket)
	}
	if e = json.NewDecoder(io.LimitReader(input, 8<<20)).Decode(&reply); e != nil {
		return reply, nil, e
	}
	if reply.Error != "" {
		return reply, nil, errors.New(reply.Error)
	}
	if op == "open" {
		if file == nil {
			return reply, nil, fs.ErrNotExist
		}
		st, e := file.Stat()
		if e != nil || !st.Mode().IsRegular() {
			return reply, nil, errors.New("文档提供程序未提供可续传的普通文件")
		}
	}
	return reply, file, nil
}
