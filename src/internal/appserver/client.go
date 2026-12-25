package appserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

const (
	maxMessageSize       = 64 << 20
	maxNotificationBytes = 8 << 20
	writeTimeout         = 3 * time.Second
)

var ErrDisconnected = errors.New("App Server connection closed")

// RPCError is returned for a JSON-RPC error response.
type RPCError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *RPCError) Error() string {
	return fmt.Sprintf("App Server RPC error %d", e.Code)
}

// Notification is an unsolicited event from the App Server.
type Notification struct {
	Method string
	Params json.RawMessage
}

type message struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *RPCError       `json:"error,omitempty"`
}

type outgoing struct {
	ctx     context.Context
	message message
	written chan<- struct{}
}

// Client is a single initialized WebSocket connection. Call and CallWithID
// may run concurrently. A single consumer reads notifications in wire order.
type Client struct {
	conn   *websocket.Conn
	cancel context.CancelFunc
	done   chan struct{}
	once   sync.Once
	err    error // Read only after done closes.
	loops  sync.WaitGroup

	nextID   atomic.Int64
	mu       sync.Mutex
	pending  map[any]chan message
	explicit map[string]struct{}

	outgoing          chan outgoing
	notifications     chan Notification
	notificationBytes atomic.Int64
}

var directHTTP = &http.Client{
	// A dedicated transport does not consult the proxy environment.
	Transport: &http.Transport{DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func dial(ctx context.Context, url string) (*Client, error) {
	conn, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPClient: directHTTP})
	if err != nil {
		return nil, fmt.Errorf("connect to shared App Server: %w", err)
	}
	conn.SetReadLimit(maxMessageSize)

	lifetime, cancel := context.WithCancel(context.Background())
	client := &Client{
		conn:          conn,
		cancel:        cancel,
		done:          make(chan struct{}),
		pending:       make(map[any]chan message),
		explicit:      make(map[string]struct{}),
		outgoing:      make(chan outgoing, 16),
		notifications: make(chan Notification, 64),
	}
	client.loops.Add(2)
	go client.readLoop(lifetime)
	go client.writeLoop(lifetime)

	params := map[string]any{
		"clientInfo":   map[string]string{"name": "codex_prompt_enhancer", "version": "0.1.0"},
		"capabilities": map[string]bool{"experimentalApi": true},
	}
	if err := client.Call(ctx, "initialize", params, nil); err != nil {
		client.Close()
		return nil, fmt.Errorf("initialize App Server connection: %w", err)
	}

	written := make(chan struct{})
	if err := client.enqueue(outgoing{ctx: ctx, message: message{Method: "initialized"}, written: written}); err != nil {
		client.Close()
		return nil, err
	}
	select {
	case <-ctx.Done():
		client.Close()
		return nil, ctx.Err()
	case <-client.done:
		client.Close()
		return nil, client.err
	case <-written:
		return client, nil
	}
}

func (c *Client) Call(ctx context.Context, method string, params, result any) error {
	return c.call(ctx, c.nextID.Add(1), method, params, result)
}

// CallWithID sends a caller-owned ID for methods whose cancellation requires
// that ID (for example, thread/sample). Use each string ID once per connection.
// Cancelling ctx stops the local wait. The caller may send a separate cancel RPC.
func (c *Client) CallWithID(ctx context.Context, id string, method string, params, result any) error {
	if id == "" {
		return errors.New("App Server request ID is empty")
	}
	return c.call(ctx, id, method, params, result)
}

func (c *Client) call(ctx context.Context, id any, method string, params, result any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if method == "" {
		return errors.New("App Server method is empty")
	}
	encodedID, err := json.Marshal(id)
	if err != nil {
		return err
	}
	request := message{ID: encodedID, Method: method}
	if params != nil {
		encodedParams, err := json.Marshal(params)
		if err != nil {
			return fmt.Errorf("encode App Server request params: %w", err)
		}
		request.Params = encodedParams
	}

	response := make(chan message, 1)
	if err := c.track(id, response); err != nil {
		return err
	}
	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}()

	if err := c.enqueue(outgoing{ctx: ctx, message: request}); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.done:
		return c.err
	case msg := <-response:
		if err := ctx.Err(); err != nil {
			return err
		}
		if msg.Error != nil {
			return msg.Error
		}
		if result != nil {
			if err := json.Unmarshal(msg.Result, result); err != nil {
				return fmt.Errorf("decode App Server result: %w", err)
			}
		}
		return ctx.Err()
	}
}

func (c *Client) track(id any, response chan message) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if explicit, ok := id.(string); ok {
		if _, used := c.explicit[explicit]; used {
			return errors.New("App Server request ID has already been used on this connection")
		}
		c.explicit[explicit] = struct{}{}
	}
	c.pending[id] = response
	return nil
}

func (c *Client) enqueue(out outgoing) error {
	select {
	case <-out.ctx.Done():
		return out.ctx.Err()
	case <-c.done:
		return c.err
	case c.outgoing <- out:
		return nil
	}
}

func (c *Client) writeLoop(ctx context.Context) {
	defer c.loops.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case out := <-c.outgoing:
			if out.ctx.Err() != nil {
				continue
			}
			if err := c.write(ctx, out.message); err != nil {
				c.stop(fmt.Errorf("%w: write failed: %w", ErrDisconnected, err))
				return
			}
			if out.written != nil {
				close(out.written)
			}
		}
	}
}

func (c *Client) write(ctx context.Context, msg message) error {
	payload, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	// The connection lifetime and a write deadline govern the frame. A
	// caller cancelling one request must not abort an in-flight frame.
	ctx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()
	return c.conn.Write(ctx, websocket.MessageText, payload)
}

func (c *Client) readLoop(ctx context.Context) {
	defer c.loops.Done()
	for {
		kind, payload, err := c.conn.Read(ctx)
		if err != nil {
			c.stop(fmt.Errorf("%w: read failed: %w", ErrDisconnected, err))
			return
		}
		var msg message
		if kind != websocket.MessageText || json.Unmarshal(payload, &msg) != nil {
			c.stop(fmt.Errorf("%w: invalid JSON-RPC frame", ErrDisconnected))
			return
		}
		if err := c.receive(ctx, msg); err != nil {
			c.stop(err)
			return
		}
	}
}

func (c *Client) receive(ctx context.Context, msg message) error {
	if msg.Method != "" {
		if msg.ID == nil {
			return c.publish(Notification{Method: msg.Method, Params: msg.Params})
		}
		// This client never authorizes server-initiated tool or UI requests.
		return c.enqueue(outgoing{
			ctx: ctx,
			message: message{ID: msg.ID, Error: &RPCError{
				Code: -32601, Message: "Method not supported by prompt enhancer",
			}},
		})
	}

	id, err := parseResponseID(msg.ID)
	if err != nil || (msg.Result == nil) == (msg.Error == nil) {
		return fmt.Errorf("%w: invalid JSON-RPC response", ErrDisconnected)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if response := c.pending[id]; response != nil {
		delete(c.pending, id)
		response <- msg
	}
	return nil
}

func parseResponseID(raw json.RawMessage) (any, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, errors.New("missing response ID")
	}
	if raw[0] == '"' {
		var id string
		err := json.Unmarshal(raw, &id)
		return id, err
	}
	var id int64
	err := json.Unmarshal(raw, &id)
	return id, err
}

func (n Notification) size() int64 {
	return int64(len(n.Method) + len(n.Params))
}

func (c *Client) publish(n Notification) error {
	if c.notificationBytes.Add(n.size()) <= maxNotificationBytes {
		select {
		case c.notifications <- n:
			return nil
		default:
		}
	}
	c.notificationBytes.Add(-n.size())
	return fmt.Errorf("%w: notification queue full", ErrDisconnected)
}

func (c *Client) NextNotification(ctx context.Context) (Notification, error) {
	select {
	case <-ctx.Done():
		return Notification{}, ctx.Err()
	case <-c.done:
		return Notification{}, c.err
	case notification := <-c.notifications:
		c.notificationBytes.Add(-notification.size())
		if err := ctx.Err(); err != nil {
			return Notification{}, err
		}
		return notification, nil
	}
}

func (c *Client) stop(err error) {
	c.once.Do(func() {
		c.err = err
		close(c.done)
		c.cancel()
		c.conn.CloseNow()
	})
}

func (c *Client) Close() error {
	c.stop(ErrDisconnected)
	c.loops.Wait()
	return nil
}
