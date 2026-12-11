package desktop

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"time"

	"faxcaelestis/discovery"
)

func requestAndroidPlatform(ctx context.Context, payload any) (net.Conn, func(), error) {
	name := os.Getenv("FAX_SAF_SOCKET")
	if name == "" {
		return nil, nil, fs.ErrClosed
	}
	socket, err := (&net.Dialer{}).DialContext(ctx, "unix", "@"+name)
	if err != nil {
		return nil, nil, err
	}
	stop := context.AfterFunc(ctx, func() { socket.Close() })
	closeSocket := func() { stop(); socket.Close() }
	socket.SetDeadline(time.Now().Add(15 * time.Second))
	if err = json.NewEncoder(socket).Encode(payload); err != nil {
		closeSocket()
		return nil, nil, err
	}
	return socket, closeSocket, nil
}

func init() {
	if os.Getenv("FAX_SAF_SOCKET") != "" {
		platformIPv4Links = androidIPv4Links
		platformClipboardPNG = androidClipboardPNG
	}
}

func androidClipboardPNG(ctx context.Context, name string) ([]byte, error) {
	socket, closeSocket, err := requestAndroidPlatform(ctx, map[string]string{"op": "clipboardPng", "name": name})
	if err != nil {
		return nil, err
	}
	defer closeSocket()
	reader := bufio.NewReader(socket)
	header, err := reader.ReadSlice('\n')
	if err != nil {
		return nil, err
	}
	var reply struct {
		Size  int
		Error string
	}
	if err = json.Unmarshal(header, &reply); err != nil {
		return nil, err
	}
	if reply.Error != "" {
		return nil, errors.New(reply.Error)
	}
	if reply.Size <= 0 || reply.Size > 16<<20 {
		return nil, fs.ErrInvalid
	}
	data := make([]byte, reply.Size)
	_, err = io.ReadFull(reader, data)
	return data, err
}

// Android can prohibit the application's netlink requests. The service reads
// upstream Wi-Fi/Ethernet and local hotspot links via Android platform APIs.
func androidIPv4Links(ctx context.Context) []discovery.IPv4Link {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	c, closeSocket, err := requestAndroidPlatform(ctx, map[string]string{"op": "interfaces"})
	if err != nil {
		return nil
	}
	defer closeSocket()
	var result struct {
		Interfaces []struct {
			Name, IP      string
			Index, Prefix int
		}
	}
	if json.NewDecoder(io.LimitReader(c, 32768)).Decode(&result) != nil {
		return nil
	}
	var links []discovery.IPv4Link
	for _, item := range result.Interfaces {
		ip, err := netip.ParseAddr(item.IP)
		if err != nil || ip.IsLoopback() || item.Name == "" {
			continue
		}
		iface := net.Interface{Index: item.Index, Name: item.Name, Flags: net.FlagUp | net.FlagMulticast}
		if v, e := discovery.NewIPv4Link(iface, netip.PrefixFrom(ip, item.Prefix)); e == nil {
			links = append(links, v)
		}
	}
	return links
}
