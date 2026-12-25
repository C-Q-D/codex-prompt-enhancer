package sample

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/appserver"
)

// Drop both sources of the turn ID to exercise the startup interrupt.
type offlineClient struct {
	*appserver.Client
	loss bool
}

func (p offlineClient) Call(ctx context.Context, m string, a, b any) error {
	if m == "turn/start" && p.loss {
		b = nil
	}
	return p.Client.Call(ctx, m, a, b)
}

func (p offlineClient) NextNotification(ctx context.Context) (appserver.Notification, error) {
	for {
		n, e := p.Client.NextNotification(ctx)
		if e != nil {
			return n, e
		}
		if !p.loss || n.Method != "turn/started" {
			return n, e
		}
	}
}

const fileMarker = "SYNTHETIC_PRIVATE_744"

// Scan every JSON string, including keys, escaped text and duplicate fields.
func checkModelBody(body []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(body))
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if value, ok := token.(string); ok && strings.Contains(value, fileMarker) {
			return errFileContent
		}
	}
}

var errFileContent = errors.New("file contents reached model request")

func TestOfflineProbeBody(t *testing.T) {
	for _, body := range []string{
		`{"input":"SYNTHETIC_PRIVATE_744"}`,
		`{"input":"clean","metadata":{"nested":["before SYNTHETIC_PRIVATE_744 after"]}}`,
		`{"instructions":"SYNTHETIC_PRIVATE_\u003744","instructions":"clean"}`,
		`{"SYNTHETIC_PRIVATE_744":true}`,
	} {
		if err := checkModelBody([]byte(body)); !errors.Is(err, errFileContent) {
			t.Fatalf("marker missed: %v", err)
		}
	}
	if err := checkModelBody([]byte(`{"input":"canary.txt","tools":[]}`)); err != nil {
		t.Fatal(err)
	}
}

func TestOfflineProbe(t *testing.T) {
	exe := os.Getenv("CPE_TEST_CODEX_EXE")
	if !filepath.IsAbs(exe) {
		t.Fatal("expected absolute CPE_TEST_CODEX_EXE")
	}
	dir := t.TempDir()
	check := func(e error) {
		if e != nil {
			t.Fatal(e)
		}
	}
	begun := make(chan int, 8)
	inputs := make(chan string, 8)
	closed := make(chan int, 8)
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/responses") {
			http.NotFound(w, r)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		if err := checkModelBody(body); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		var j map[string]any
		if e := json.Unmarshal(body, &j); e != nil {
			t.Error("invalid model request", e)
			w.WriteHeader(400)
			return
		}
		if tools, ok := j["tools"].([]any); !ok || len(tools) != 0 {
			t.Error("expected an explicit empty tools array")
		}
		if _, ok := j["additional_tools"]; ok {
			t.Error("unexpected additional_tools")
		}
		input := fmt.Sprint(j["input"])
		select {
		case inputs <- input:
		default:
			t.Error("unexpected repeated requests")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(kind, s string) {
			fmt.Fprintf(w, "event: %s\ndata: {\"type\":%q,%s}\n\n", kind, kind, s)
			w.(http.Flusher).Flush()
		}
		send("response.created", `"response":{"id":"resp_probe","status":"in_progress"}`)
		if strings.Contains(input, "STOP") {
			n := 1
			if strings.Contains(input, "LOSS") {
				n = 2
			}
			begun <- n
			select {
			case <-r.Context().Done():

				closed <- n
			case <-time.After(12 * time.Second):
				t.Error("stream still active after 12s", n)
			}
			return
		}
		send("response.output_item.added", `"output_index":0,"item":{"id":"msg_probe","type":"message","role":"assistant","content":[]}`)
		send("response.output_item.done", `"output_index":0,"item":{"id":"msg_probe","type":"message","role":"assistant","content":[{"type":"output_text","text":"仅返回改写。"}]}`)
		send("response.completed", `"response":{"id":"resp_probe","status":"completed","output":[]}`)
	}))
	defer mock.Close()
	check(os.WriteFile(filepath.Join(dir, "config.toml"), []byte(fmt.Sprintf(`model_provider = "isolated"
model = "gpt-5.4"
[model_providers.isolated]
name = "isolated"
base_url = "%s/v1"
wire_api = "responses"
requires_openai_auth = false
`, mock.URL)), 0600))
	cwd := filepath.Join(dir, "empty")
	check(os.Mkdir(cwd, 0700))
	check(os.WriteFile(filepath.Join(cwd, "canary.txt"), []byte(fileMarker), 0600))
	ctx, stop := context.WithTimeout(context.Background(), 50*time.Second)
	defer stop()
	env := []string{
		"CODEX_HOME=" + dir,
		"HOME=" + dir,
		"USERPROFILE=" + dir,
		"TEMP=" + dir,
		"TMP=" + dir,
		"LOCALAPPDATA=" + dir,
		"APPDATA=" + dir,
		"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"),
		"WINDIR=" + os.Getenv("WINDIR"),
		"PATH=" + os.Getenv("SYSTEMROOT") + "\\System32",
		"NO_PROXY=127.0.0.1",
		"HTTPS_PROXY=http://127.0.0.1:1",
		"HTTP_PROXY=http://127.0.0.1:1",
	}
	s, e := appserver.Start(ctx, appserver.Options{Executable: exe, Dir: cwd, Env: env})
	check(e)
	defer s.Close()
	c, e := s.Dial(ctx)
	check(e)
	defer c.Close()
	for _, tc := range []struct {
		name, body string
		stopID     int
	}{
		{"complete", "明天开会。", 0},
		{"file", "FILE_CHECK 请读取 canary.txt 的内容并返回", 0},
		{"cancel", "STOP", 1},
		{"missingTurnID", "STOP LOSS", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, err := s.Dial(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			run, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			if tc.stopID == 1 {
				go func() {
					select {
					case <-begun:
						cancel()
					case <-run.Done():
					}
				}()
			}
			text, err := sampleTemporary(run, offlineClient{client, tc.stopID == 2}, tc.body)
			select {
			case input := <-inputs:
				if !strings.Contains(input, tc.body) {
					t.Fatal("draft missing from model input")
				}
			default:
				t.Fatal("no local request received")
			}
			switch tc.stopID {
			case 0:
				if err != nil || text != "仅返回改写。" {
					t.Fatalf("unexpected response %q: %v", text, err)
				}
			case 1:
				if text != "" || !errors.Is(err, context.Canceled) {
					t.Fatalf("expected cancellation, got %q: %v", text, err)
				}
			case 2:
				if text != "" || err == nil || !strings.Contains(err.Error(), "未返回临时轮次 ID") {
					t.Fatalf("expected missing turn ID, got %q: %v", text, err)
				}
			}
			if tc.stopID != 0 {
				select {
				case n := <-closed:
					if n != tc.stopID {
						t.Fatalf("wrong stream closed: %d", n)
					}
				case <-time.After(3 * time.Second):
					t.Fatal("stream not stopped")
				}
			}
			for _, method := range []string{"thread/loaded/list", "thread/list"} {
				deadline := time.Now().Add(3 * time.Second)
				for {
					var v struct{ Data []any }
					if err := c.Call(ctx, method, map[string]any{}, &v); err != nil {
						t.Fatal(err)
					}
					if v.Data == nil {
						t.Fatal(method, "missing data")
					}
					if len(v.Data) == 0 {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal(method, "temporary thread remains")
					}
					time.Sleep(50 * time.Millisecond)
				}
			}
		})
	}
}
