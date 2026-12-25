package bridge

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestProgressContract(t *testing.T) {
	version := uint64(1)
	event := Envelope{Version: Version, WindowID: page.WindowID, PageID: page.PageID, Session: &SessionIdentity{Kind: "thread", ID: "a"}, DraftVersion: &version, RequestID: "r", Type: OptimizationProgress}
	event.Progress = &Progress{Sequence: 1, Phase: "running", DurationsUs: []uint64{100, 200}}
	raw, err := EncodeHost(event)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = DecodePage(raw, page); err == nil {
		t.Fatal("accepted progress from page")
	}
	for _, invalid := range []Progress{
		{0, "running", []uint64{10}}, {1, "running", nil}, {1, "waiting", []uint64{0}},
		{1, "running", make([]uint64, 11)}, {1, "completed", make([]uint64, 10)},
		{1, "running", []uint64{MaxDraftVersion + 1}},
	} {
		event.Progress = &invalid
		if _, err := EncodeHost(event); err == nil {
			t.Fatalf("accepted %+v", invalid)
		}
	}
	event.Type = OptimizationState
	event.Status = "restorable"
	event.Progress = &Progress{Sequence: 4, Phase: "completed", DurationsUs: make([]uint64, 10)}
	if _, err := EncodeHost(event); err != nil {
		t.Fatal(err)
	}
	event.Session.Kind = "new"
	if _, err := EncodeHost(event); err == nil {
		t.Fatal("accepted incomplete temporary route")
	}
}

func TestProgressDoesNotShrinkSnapshotLimit(t *testing.T) {
	version := uint64(1)
	event := Envelope{Version: Version, WindowID: page.WindowID, PageID: page.PageID, Session: &SessionIdentity{Kind: "thread", ID: "a"}, DraftVersion: &version, RequestID: "r", Type: OptimizationState, Status: "running", Snapshot: json.RawMessage(guard)}
	base, _ := json.Marshal(event)
	event.Snapshot = json.RawMessage(strings.Replace(guard, `""`, `"`+strings.Repeat("x", MaxMessageBytes-len(base))+`"`, 1))
	event.Progress = &Progress{Sequence: 1, Phase: "running", DurationsUs: []uint64{10}}
	raw, err := EncodeHost(event)
	if err != nil || len(raw) != MaxMessageBytes {
		t.Fatalf("size %d, error %v", len(raw), err)
	}
}

func TestPageTimingsAreScoped(t *testing.T) {
	req := scope + `,"requestId":"abc"`
	start := req + `,"snapshot":` + guard + `,"body":"x"`
	if m, err := DecodePage(pageMessage(OptimizationStart, start+`,"readUs":123`), page); err != nil || m.ReadUs != 123 {
		t.Fatal(err)
	}
	for _, field := range []string{`,"readUs":null`, `,"readUs":-1`, `,"writeUs":12`, `,"progress":{}`} {
		if _, err := DecodePage(pageMessage(OptimizationStart, start+field), page); err == nil {
			t.Fatal(field)
		}
	}
	ack := req + `,"operation":"apply","status":"failed","writeUs":724`
	if m, err := DecodePage(pageMessage(DraftWriteAck, ack), page); err != nil || m.WriteUs != 724 {
		t.Fatal(err)
	}
}
