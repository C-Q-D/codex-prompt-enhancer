// Package progress measures actual optimization steps without doing any I/O.
package progress

import (
	"context"
	"sync"
	"time"

	"github.com/C-Q-D/codex-prompt-enhancer/internal/bridge"
)

// Node numbers are the length of the completed + current prefix on the wire.
// Nodes 1 and 2 are the draft read and task setup in both routes.
type Node uint8

const (
	ReadPrompt     Node = 3
	AssemblePrompt Node = 4

	ConnectThread  Node = 5
	ReadThread     Node = 6
	ConnectSampler Node = 7
	SampleThread   Node = 8
	ValidateThread Node = 9
	WriteThread    Node = 10

	ConnectTemporary  Node = 5
	MakeDirectory     Node = 6
	StartThread       Node = 7
	StartTurn         Node = 8
	WaitTurn          Node = 9
	Cleanup           Node = 10
	ValidateTemporary Node = 11
	WriteTemporary    Node = 12
)

type Tracker struct {
	mu        sync.Mutex
	durations [WriteTemporary]uint64
	node      Node
	since     time.Time
	sequence  uint64
	phase     string
	changed   chan struct{}
}

func New(readUs uint64, started time.Time) *Tracker {
	t := &Tracker{node: 2, since: started, phase: "running", changed: make(chan struct{}, 1)}
	t.durations[0] = readUs
	return t
}

type key struct{}

func WithTracker(ctx context.Context, t *Tracker) context.Context {
	return context.WithValue(ctx, key{}, t)
}

// Start records a transition, including across the sampler's derived contexts.
func Start(ctx context.Context, node Node) {
	if t, _ := ctx.Value(key{}).(*Tracker); t != nil {
		t.Start(node)
	}
}

func (t *Tracker) Changed() <-chan struct{} { return t.changed }

func (t *Tracker) notify() {
	select {
	case t.changed <- struct{}{}:
	default:
	}
}

func (t *Tracker) Start(node Node) {
	if t == nil {
		return
	}
	t.mu.Lock()
	if node <= t.node || node > WriteTemporary || t.phase != "running" {
		t.mu.Unlock()
		return
	}
	now := time.Now()
	t.durations[t.node-1] = uint64(now.Sub(t.since).Microseconds())
	t.node = node
	t.since = now
	t.mu.Unlock()
	t.notify()
}

// Waiting for the original composer is not editor work. Only its write
// acknowledgement can supply the final duration of that step.
func (t *Tracker) Wait() {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.phase = "waiting"
	t.mu.Unlock()
	t.notify()
}

func (t *Tracker) Finish(phase string, writeUs uint64, writing bool) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if writing {
		t.durations[t.node-1] = writeUs
	} else {
		t.durations[t.node-1] = uint64(time.Since(t.since).Microseconds())
	}
	t.phase = phase
}

func (t *Tracker) Snapshot() *bridge.Progress {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.sequence++
	values := append([]uint64(nil), t.durations[:t.node]...)
	if t.phase == "running" {
		values[t.node-1] = uint64(time.Since(t.since).Microseconds())
	}
	return &bridge.Progress{Sequence: t.sequence, DurationsUs: values, Phase: t.phase}
}
