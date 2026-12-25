package bridge

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	Version       = 1
	BindingName   = "__cpeSend"
	ReceiverName  = "__cpeReceive"
	IdentityName  = "__cpeIdentity"
	ReconnectName = "__cpeReconnect"
	DisposeName   = "__cpeDispose"

	MaxMessageBytes = 8 << 20
	MaxDraftVersion = (1 << 53) - 1
)

type MessageType string

const (
	PageReady          MessageType = "page.ready"
	ManagementOpen     MessageType = "management.open"
	SessionChanged     MessageType = "session.changed"
	DraftChanged       MessageType = "draft.changed"
	OptimizationStart  MessageType = "optimization.start"
	OptimizationCancel MessageType = "optimization.cancel"
	RestoreRequest     MessageType = "restore.request"
	DraftWriteAck      MessageType = "draft.writeAck"

	OptimizationProgress MessageType = "optimization.progress"
	OptimizationState    MessageType = "optimization.state"
	DraftApply           MessageType = "draft.apply"
	DraftRestore         MessageType = "draft.restore"
)

type PageIdentity struct {
	WindowID string `json:"windowId"`
	PageID   string `json:"pageId"`
}

type SessionIdentity struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

type Reference struct {
	Marker string `json:"marker"`
	Kind   string `json:"kind"`
	Path   string `json:"path"`
}

// Progress is a cumulative timing snapshot in route order. The last entry
// measures the current step. A waiting write does not accrue model time.
type Progress struct {
	Sequence    uint64   `json:"sequence"`
	Phase       string   `json:"phase"`
	DurationsUs []uint64 `json:"durationsUs"`
}

// DraftVersion is scoped to one page and session. A non-nil zero is valid.
// Snapshots contain local editor state and must never be forwarded to the model.
type Envelope struct {
	Version          int              `json:"version"`
	Type             MessageType      `json:"type"`
	WindowID         string           `json:"windowId"`
	PageID           string           `json:"pageId"`
	Session          *SessionIdentity `json:"session,omitempty"`
	DraftVersion     *uint64          `json:"draftVersion,omitempty"`
	RequestID        string           `json:"requestId,omitempty"`
	Body             string           `json:"body,omitempty"`
	Snapshot         json.RawMessage  `json:"snapshot,omitempty"`
	ExpectedSnapshot json.RawMessage  `json:"expectedSnapshot,omitempty"`

	Progress       *Progress   `json:"progress,omitempty"`
	ReadUs         uint64      `json:"readUs,omitempty"`
	WriteUs        uint64      `json:"writeUs,omitempty"`
	CodeBlocks     []string    `json:"codeBlocks,omitempty"`
	References     []Reference `json:"references,omitempty"`
	Operation      string      `json:"operation,omitempty"`
	Status         string      `json:"status,omitempty"`
	WrittenVersion *uint64     `json:"writtenVersion,omitempty"`
	Message        string      `json:"message,omitempty"`
}

var (
	ErrInvalidMessage = errors.New("invalid bridge message")
	ErrWrongPage      = errors.New("bridge message from unexpected page")
	identifier        = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)
)

// DecodePage requires the identity of the already authenticated local transport
// context. The IDs inside incoming JSON are never a source of authority.
func DecodePage(raw []byte, expected PageIdentity) (Envelope, error) {
	message, err := decode(raw, false)
	if err != nil {
		return Envelope{}, err
	}
	if message.WindowID != expected.WindowID || message.PageID != expected.PageID {
		return Envelope{}, ErrWrongPage
	}
	return message, nil
}

func EncodeHost(message Envelope) ([]byte, error) {
	raw, err := json.Marshal(message)
	if err != nil {
		return nil, ErrInvalidMessage
	}
	// Optional timing metadata must not exclude a previously valid large draft.
	if len(raw) > MaxMessageBytes && message.Type == OptimizationState && message.Progress != nil {
		message.Progress = nil
		return EncodeHost(message)
	}
	if _, err := decode(raw, true); err != nil {
		return nil, err
	}
	return raw, nil
}

func decode(raw []byte, fromHost bool) (Envelope, error) {
	if len(raw) == 0 || len(raw) > MaxMessageBytes || !utf8.Valid(raw) {
		return Envelope{}, ErrInvalidMessage
	}
	fields, err := objectFields(raw)
	if err != nil {
		return Envelope{}, ErrInvalidMessage
	}
	var message Envelope
	if err := json.Unmarshal(raw, &message); err != nil {
		return Envelope{}, ErrInvalidMessage
	}
	if message.Version != Version || !identifier.MatchString(message.WindowID) || !identifier.MatchString(message.PageID) {
		return Envelope{}, ErrInvalidMessage
	}
	required, optional, valid := eventFields(message, fromHost)
	required = append(required, "version", "type", "windowId", "pageId")
	if !valid || !matchFields(fields, required, optional) || !validatePayload(message, fields) {
		return Envelope{}, ErrInvalidMessage
	}
	return message, nil
}

func eventFields(message Envelope, fromHost bool) (required, optional []string, valid bool) {
	scope := []string{"session", "draftVersion"}
	request := []string{"session", "draftVersion", "requestId"}
	if fromHost {
		switch message.Type {
		case OptimizationProgress:
			return append(request, "progress"), nil, true
		case OptimizationState:
			required = append(request, "status")
			switch message.Status {
			case "running":
				return required, []string{"snapshot", "progress"}, true
			case "restorable":
				return required, []string{"expectedSnapshot", "message", "progress"}, true
			case "idle":
				return required, nil, true
			case "failed":
				return append(required, "message"), []string{"progress"}, true
			}
		case DraftApply:
			return append(request, "body", "snapshot"), []string{"references"}, true
		case DraftRestore:
			return append(request, "snapshot", "expectedSnapshot"), nil, true
		}
		return nil, nil, false
	}
	switch message.Type {
	case PageReady, ManagementOpen:
		return nil, nil, true
	case SessionChanged:
		if message.Session == nil {
			return nil, nil, true
		}
		return scope, nil, true
	case DraftChanged:
		return scope, nil, true
	case OptimizationStart:
		return append(request, "body", "snapshot"), []string{"references", "codeBlocks", "readUs"}, true
	case OptimizationCancel, RestoreRequest:
		return request, nil, true
	case DraftWriteAck:
		required = append(request, "operation", "status")
		if message.Operation != "apply" && message.Operation != "restore" {
			return nil, nil, false
		}
		switch message.Status {
		case "applied":
			required = append(required, "writtenVersion")
			if message.Operation == "apply" {
				return append(required, "snapshot"), []string{"writeUs"}, true
			}
			return required, nil, true
		case "failed":
			if message.Operation == "apply" {
				return required, []string{"writeUs"}, true
			}
			return required, nil, true
		case "deferred", "stale":
			return required, nil, true
		}
	}
	return nil, nil, false
}

func validatePayload(message Envelope, fields map[string]json.RawMessage) bool {
	if message.Session != nil {
		session, err := objectFields(fields["session"])
		if err != nil || !matchFields(session, []string{"kind", "id"}, nil) ||
			!identifier.MatchString(message.Session.ID) || strings.Contains(message.Session.ID, ":") ||
			(message.Session.Kind != "thread" && message.Session.Kind != "new") {
			return false
		}
	}
	if _, hasRequest := fields["requestId"]; hasRequest && !identifier.MatchString(message.RequestID) {
		return false
	}
	if message.DraftVersion != nil && *message.DraftVersion > MaxDraftVersion {
		return false
	}
	if message.WrittenVersion != nil && (message.DraftVersion == nil ||
		*message.WrittenVersion < *message.DraftVersion || *message.WrittenVersion > MaxDraftVersion) {
		return false
	}
	if message.ReadUs > MaxDraftVersion || message.WriteUs > MaxDraftVersion ||
		bytes.Equal(fields["readUs"], []byte("null")) || bytes.Equal(fields["writeUs"], []byte("null")) {
		return false
	}
	if raw, present := fields["progress"]; present && !validProgress(message, raw) {
		return false
	}
	if _, hasBody := fields["body"]; hasBody && strings.TrimSpace(message.Body) == "" {
		return false
	}
	if _, hasMessage := fields["message"]; hasMessage &&
		(strings.TrimSpace(message.Message) == "" || utf8.RuneCountInString(message.Message) > 1024) {
		return false
	}
	for _, block := range message.CodeBlocks {
		if strings.TrimSpace(block) == "" {
			return false
		}
	}
	return validSnapshot(message.Snapshot) && validSnapshot(message.ExpectedSnapshot) &&
		validReferences(fields["references"], message.References)
}

func validProgress(m Envelope, raw json.RawMessage) bool {
	p := m.Progress
	if p == nil || m.Session == nil || p.Sequence == 0 || p.Sequence > MaxDraftVersion {
		return false
	}
	fields, err := objectFields(raw)
	if err != nil || !matchFields(fields, []string{"sequence", "phase", "durationsUs"}, nil) || bytes.Contains(fields["durationsUs"], []byte("null")) {
		return false
	}
	limit := 10
	if m.Session.Kind == "new" {
		limit = 12
	}
	n := len(p.DurationsUs)
	if n < 1 || n > limit {
		return false
	}
	for _, us := range p.DurationsUs {
		if us > MaxDraftVersion {
			return false
		}
	}
	switch p.Phase {
	case "running", "waiting":
		return (m.Type == OptimizationProgress || m.Status == "running") && (p.Phase != "waiting" || n == limit)
	case "completed":
		return m.Status == "restorable" && n == limit
	case "failed":
		return m.Status == "failed"
	}
	return false
}

func validSnapshot(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return true
	}
	fields, err := objectFields(raw)
	if err != nil || !matchFields(fields, []string{"doc", "attachmentStamp"}, nil) {
		return false
	}
	var doc map[string]json.RawMessage
	if json.Unmarshal(fields["doc"], &doc) != nil {
		return false
	}
	var nodeType, stamp string
	return json.Unmarshal(doc["type"], &nodeType) == nil && nodeType == "doc" &&
		json.Unmarshal(fields["attachmentStamp"], &stamp) == nil
}

func validReferences(raw json.RawMessage, references []Reference) bool {
	if len(raw) == 0 {
		return true
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil || len(entries) != len(references) {
		return false
	}
	markers := make(map[string]struct{}, len(references))
	for index, reference := range references {
		fields, err := objectFields(entries[index])
		if err != nil || !matchFields(fields, []string{"marker", "kind", "path"}, nil) ||
			strings.TrimSpace(reference.Marker) == "" || strings.TrimSpace(reference.Path) == "" ||
			(reference.Kind != "file" && reference.Kind != "skill") {
			return false
		}
		if _, duplicate := markers[reference.Marker]; duplicate {
			return false
		}
		markers[reference.Marker] = struct{}{}
	}
	return true
}

func matchFields(fields map[string]json.RawMessage, required, optional []string) bool {
	for _, name := range required {
		if _, exists := fields[name]; !exists {
			return false
		}
	}
	for name := range fields {
		if !slices.Contains(required, name) && !slices.Contains(optional, name) {
			return false
		}
	}
	return true
}

// objectFields rejects duplicate keys and trailing JSON before struct decoding.
// This also prevents aliases differing only in case from passing field checks.
func objectFields(raw []byte) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	first, err := decoder.Token()
	if err != nil || first != json.Delim('{') {
		return nil, ErrInvalidMessage
	}
	fields := make(map[string]json.RawMessage)
	for decoder.More() {
		name, err := decoder.Token()
		if err != nil {
			return nil, ErrInvalidMessage
		}
		key, ok := name.(string)
		if _, duplicate := fields[key]; !ok || duplicate {
			return nil, ErrInvalidMessage
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil || bytes.Equal(value, []byte("null")) {
			return nil, ErrInvalidMessage
		}
		fields[key] = value
	}
	if end, err := decoder.Token(); err != nil || end != json.Delim('}') {
		return nil, ErrInvalidMessage
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, fmt.Errorf("%w: trailing JSON", ErrInvalidMessage)
	}
	return fields, nil
}
