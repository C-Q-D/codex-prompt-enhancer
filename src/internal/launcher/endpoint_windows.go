package launcher

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var getExtendedTCPTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedTcpTable")

const tcpTableOwnerPIDListener = 3

func listeningPorts(pid uint32) ([]uint16, error) {
	var size uint32
	for attempt := 0; attempt < 5; attempt++ {
		buffer := make([]byte, size)
		code, _, _ := getExtendedTCPTable.Call(uintptr(unsafe.Pointer(unsafe.SliceData(buffer))), uintptr(unsafe.Pointer(&size)),
			0, windows.AF_INET, tcpTableOwnerPIDListener, 0)
		switch windows.Errno(code) {
		case windows.ERROR_INSUFFICIENT_BUFFER:
			size += 4096
			continue
		case 0:
			return localListeners(buffer, pid)
		default:
			return nil, windows.Errno(code)
		}
	}
	return nil, windows.ERROR_INSUFFICIENT_BUFFER
}

func localListeners(buffer []byte, pid uint32) ([]uint16, error) {
	const headerBytes, rowBytes = 4, 24
	if len(buffer) < headerBytes {
		return nil, errors.New("Windows TCP 列表头不完整")
	}
	count := int(binary.LittleEndian.Uint32(buffer[:headerBytes]))
	if count < 0 || count > (len(buffer)-headerBytes)/rowBytes {
		return nil, errors.New("Windows TCP 列表记录不完整")
	}
	var ports []uint16
	for offset := headerBytes; offset < headerBytes+count*rowBytes; offset += rowBytes {
		entry := buffer[offset : offset+rowBytes]
		if binary.LittleEndian.Uint32(entry[20:24]) != pid ||
			entry[4] != 127 || entry[5] != 0 || entry[6] != 0 || entry[7] != 1 {
			continue
		}
		port := binary.BigEndian.Uint16(entry[8:10])
		if port != 0 {
			ports = append(ports, port)
		}
	}
	return ports, nil
}

func findEndpoint(ctx context.Context, process desktopProcess) (string, error) {
	client := http.Client{
		Transport:     &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       500 * time.Millisecond,
	}
	tick := time.NewTicker(125 * time.Millisecond)
	defer tick.Stop()
	for {
		if err := context.Cause(ctx); err != nil {
			return "", err
		}
		select {
		case <-process.Done():
			return "", ErrDesktopExited
		default:
		}
		ports, err := listeningPorts(process.PID())
		if err != nil {
			return "", fmt.Errorf("无法核对本机监听进程: %w", err)
		}
		for _, port := range ports {
			endpoint := probeEndpoint(ctx, &client, port)
			if endpoint == "" {
				continue
			}
			owned, err := listeningPorts(process.PID())
			if err != nil {
				return "", err
			}
			if slices.Contains(owned, port) && context.Cause(ctx) == nil {
				select {
				case <-process.Done():
					return "", ErrDesktopExited
				default:
					return endpoint, nil
				}
			}
		}
		select {
		case <-process.Done():
			return "", ErrDesktopExited
		case <-ctx.Done():
			return "", context.Cause(ctx)
		case <-tick.C:
		}
	}
}

func probeEndpoint(ctx context.Context, client *http.Client, port uint16) string {
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port)))
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+"/json/version", nil)
	if err != nil {
		return ""
	}
	response, err := client.Do(request)
	if err != nil {
		return ""
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return ""
	}
	var version struct {
		BrowserWSURL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 16<<10)).Decode(&version); err != nil {
		return ""
	}
	endpoint, err := parseLoopbackWS(version.BrowserWSURL)
	if err != nil || endpoint.Host != address ||
		!strings.HasPrefix(endpoint.EscapedPath(), "/devtools/browser/") ||
		len(endpoint.EscapedPath()) == len("/devtools/browser/") {
		return ""
	}
	return endpoint.String()
}
