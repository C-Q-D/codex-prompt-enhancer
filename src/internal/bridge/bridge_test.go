package bridge

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

const (
	header = `"version":1,"windowId":"window-1","pageId":"-123.456"`
	scope  = `"session":{"kind":"thread","id":"thread-a"},"draftVersion":0`
	guard  = `{"doc":{"type":"doc","content":[]},"attachmentStamp":""}`
)

var page = PageIdentity{WindowID: "window-1", PageID: "-123.456"}

func pageMessage(event MessageType, fields string) []byte {
	if fields != "" {
		fields = "," + fields
	}
	return []byte(`{` + header + `,"type":"` + string(event) + `"` + fields + `}`)
}

func TestDecodePageEvents(t *testing.T) {
	request := scope + `,"requestId":"request-a"`
	events := []struct {
		event  MessageType
		fields string
	}{
		{PageReady, ""},
		{ManagementOpen, ""},
		{SessionChanged, ""},
		{SessionChanged, scope},
		{DraftChanged, scope},
		{OptimizationStart, request + `,"body":"优化中文草稿","snapshot":` + guard +
			`,"references":[{"marker":"【优化1-文件1】","kind":"file","path":"F:/文档/文件.md"}],"codeBlocks":["` + strings.Repeat(string(rune(96)), 3) + `go\npackage demo\n` + strings.Repeat(string(rune(96)), 3) + `"]`},
		{OptimizationCancel, request},
		{RestoreRequest, request},
		{DraftWriteAck, request + `,"operation":"apply","status":"deferred"`},
		{DraftWriteAck, request + `,"operation":"apply","status":"applied","writtenVersion":1,"snapshot":` + guard},
		{DraftWriteAck, request + `,"operation":"restore","status":"applied","writtenVersion":0`},
	}

	for _, tt := range events {
		t.Run(string(tt.event), func(t *testing.T) {
			message, err := DecodePage(pageMessage(tt.event, tt.fields), page)
			if err != nil {
				t.Fatal(err)
			}
			if message.Type != tt.event || message.PageID != page.PageID {
				t.Fatalf("unexpected event or page: %s / %s", message.Type, message.PageID)
			}
			if strings.Contains(tt.fields, `"draftVersion":0`) && (message.DraftVersion == nil || *message.DraftVersion != 0) {
				t.Fatal("revision zero must stay present")
			}
		})
	}
}

func TestDecodePageRejectsInvalidInput(t *testing.T) {
	request := scope + `,"requestId":"request-a"`
	reference := `{"marker":"【优化1-文件1】","kind":"file","path":"F:/file.md"}`
	tests := map[string][]byte{
		"host event":                pageMessage(OptimizationState, request+`,"status":"running"`),
		"misplaced fields":          pageMessage(ManagementOpen, scope),
		"wrong case":                pageMessage(PageReady, `"PageId":"-123.456"`),
		"duplicate identity":        pageMessage(PageReady, `"pageId":"-123.456"`),
		"unknown event":             pageMessage("shell.execute", ""),
		"trailing object":           append(pageMessage(PageReady, ""), []byte("{}")...),
		"null session":              pageMessage(SessionChanged, `"session":null`),
		"session without version":   pageMessage(SessionChanged, `"session":{"kind":"new","id":"draft-a"}`),
		"temporary thread":          pageMessage(DraftChanged, `"session":{"kind":"thread","id":"local:client-new-thread:a"},"draftVersion":1`),
		"unsafe integer":            pageMessage(DraftChanged, strings.Replace(scope, ":0", ":9007199254740992", 1)),
		"missing request":           pageMessage(OptimizationCancel, scope),
		"empty draft":               pageMessage(OptimizationStart, request+`,"body":"   ","snapshot":`+guard),
		"foreign snapshot shape":    pageMessage(OptimizationStart, request+`,"body":"例","snapshot":{"type":"doc"}`),
		"duplicate reference":       pageMessage(OptimizationStart, request+`,"body":"例","snapshot":`+guard+`,"references":[`+reference+`,`+reference+`]`),
		"bad code block":            pageMessage(OptimizationStart, request+`,"body":"例","snapshot":`+guard+`,"codeBlocks":[null]`),
		"ack without written doc":   pageMessage(DraftWriteAck, request+`,"operation":"apply","status":"applied","writtenVersion":1`),
		"ack with update for stale": pageMessage(DraftWriteAck, request+`,"operation":"apply","status":"stale","writtenVersion":1,"snapshot":`+guard),
		"ack lowers version":        pageMessage(DraftWriteAck, strings.Replace(request, ":0", ":2", 1)+`,"operation":"restore","status":"applied","writtenVersion":1`),
		"invalid utf8":              []byte{0xff},
		"oversized payload":         bytes.Repeat([]byte(" "), MaxMessageBytes+1),
	}
	for name, raw := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := DecodePage(raw, page); !errors.Is(err, ErrInvalidMessage) {
				t.Fatalf("expected invalid message, got %v", err)
			}
		})
	}
}

func TestDecodePageRejectsWrongSource(t *testing.T) {
	raw := pageMessage(PageReady, "")
	for _, source := range []PageIdentity{
		{WindowID: page.WindowID, PageID: "-123.999"},
		{WindowID: "window-2", PageID: page.PageID},
		{},
	} {
		if _, err := DecodePage(raw, source); !errors.Is(err, ErrWrongPage) {
			t.Fatalf("expected page mismatch for %+v, got %v", source, err)
		}
	}
}

func TestEncodeRestorableFeedback(t *testing.T) {
	version := uint64(0)
	state := Envelope{
		Version: Version, Type: OptimizationState, WindowID: page.WindowID, PageID: page.PageID,
		Session: &SessionIdentity{Kind: "thread", ID: "thread-a"}, DraftVersion: &version,
		RequestID: "request-a", Status: "restorable", Message: "原始草稿太大，暂时无法还原。",
	}

	raw, err := EncodeHost(state)
	if err != nil || !bytes.Contains(raw, []byte(state.Message)) {
		t.Fatalf("encode restorable with feedback: %s, %v", raw, err)
	}
	state.ExpectedSnapshot = json.RawMessage(guard)
	if _, err := EncodeHost(state); err != nil {
		t.Fatalf("feedback with expected snapshot: %v", err)
	}

	for _, invalid := range []string{"  ", strings.Repeat("字", 1025)} {
		state.Message = invalid
		if _, err := EncodeHost(state); !errors.Is(err, ErrInvalidMessage) {
			t.Fatalf("expected invalid feedback text, got %v", err)
		}
	}
	state.Status, state.Message = "idle", "原始草稿太大"
	state.ExpectedSnapshot = nil
	if _, err := EncodeHost(state); !errors.Is(err, ErrInvalidMessage) {
		t.Fatalf("expected idle state to reject feedback, got %v", err)
	}
}

func TestEncodeHostEvents(t *testing.T) {
	version := uint64(0)
	base := Envelope{
		Version: Version, WindowID: page.WindowID, PageID: page.PageID,
		Session:      &SessionIdentity{Kind: "new", ID: "draft-1"},
		DraftVersion: &version, RequestID: "request-1",
	}
	for _, status := range []string{"running", "restorable", "idle", "failed"} {
		state := base
		state.Type, state.Status = OptimizationState, status
		switch status {
		case "running":
			state.Snapshot = json.RawMessage(guard)
		case "restorable":
			state.ExpectedSnapshot = json.RawMessage(guard)
		case "failed":
			state.Message = "请求超时"
		}
		raw, err := EncodeHost(state)
		if err != nil || !bytes.Contains(raw, []byte(`"draftVersion":0`)) {
			t.Fatalf("encode %s: %s, %v", status, raw, err)
		}
	}

	apply := base
	apply.Type, apply.Body, apply.Snapshot = DraftApply, "优化后的文本", json.RawMessage(guard)
	if _, err := EncodeHost(apply); err != nil {
		t.Fatal(err)
	}
	restore := base
	restore.Type, restore.Snapshot, restore.ExpectedSnapshot = DraftRestore, json.RawMessage(guard), json.RawMessage(guard)
	if _, err := EncodeHost(restore); err != nil {
		t.Fatal(err)
	}
	restore.PageID = ""
	if _, err := EncodeHost(restore); !errors.Is(err, ErrInvalidMessage) {
		t.Fatalf("expected required page ID, got %v", err)
	}
}
