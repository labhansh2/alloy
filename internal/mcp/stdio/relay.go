package stdio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	native "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Session relays JSON-RPC messages, without synthesizing a tool catalog or
// terminating negotiation. One reader dispatches messages to HTTP handlers;
// only the handler that owns a response writer ever writes to it.
type Session struct {
	conn native.Connection
	ctx  context.Context
	stop context.CancelFunc
	done chan struct{}

	mu         sync.Mutex
	calls      map[jsonrpc.ID]*stream
	standalone *stream
}

type stream struct {
	complete bool // guarded by Session.mu
	messages chan jsonrpc.Message
	done     <-chan struct{}
}

func newSession(conn native.Connection) *Session {
	ctx, stop := context.WithCancel(context.Background())
	return &Session{conn: conn, ctx: ctx, stop: stop, done: make(chan struct{}), calls: make(map[jsonrpc.ID]*stream)}
}

// Stop requests idempotent asynchronous shutdown.
func (s *Session) Stop() { s.stop() }

// Done closes only after the child is reaped and the relay has stopped.
func (s *Session) Done() <-chan struct{} { return s.done }

func (s *Session) read() {
	for {
		msg, err := s.conn.Read(s.ctx)
		if err != nil {
			return
		}

		dst := s.destination(msg)
		if dst != nil {
			select {
			case dst.messages <- msg:
				continue
			case <-dst.done:
			case <-s.ctx.Done():
				return
			}
		}
		// Late responses after cancellation and notifications without a
		// listener need no delivery. Never silently strand a child request.
		if r, ok := msg.(*jsonrpc.Request); ok && r.IsCall() {
			if s.control(&jsonrpc.Response{ID: r.ID, Error: &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: "no active client stream"}}) != nil {
				return
			}
		}
	}
}

// Control messages may outlive the HTTP request that triggered them.
func (s *Session) control(msg jsonrpc.Message) error {
	ctx, cancel := context.WithTimeout(s.ctx, time.Second)
	defer cancel()

	return s.write(ctx, msg)
}

func (s *Session) destination(msg jsonrpc.Message) *stream {
	s.mu.Lock()
	defer s.mu.Unlock()

	if res, ok := msg.(*jsonrpc.Response); ok {
		dst := s.calls[res.ID]
		if dst != nil {
			dst.complete = true
		}

		return dst
	}
	// stdio carries no HTTP context. Prefer the standalone listener for
	// unsolicited messages; POST-only clients receive them on an active call.
	if s.standalone != nil {
		return s.standalone
	}

	for _, dst := range s.calls {
		if !dst.complete {
			return dst
		}
	}

	return nil
}

func (s *Session) write(ctx context.Context, msg jsonrpc.Message) error {
	// Pipe writes can block if an upstream stops reading. On timeout,
	// close the session rather than retrying a possibly partial message.
	stop := context.AfterFunc(ctx, s.Stop)
	err := s.conn.Write(ctx, msg)

	stop()

	if err != nil {
		s.Stop()
	}

	return err
}

func (s *Session) attach(ctx context.Context, id jsonrpc.ID) (*stream, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()

	dst := &stream{messages: make(chan jsonrpc.Message), done: ctx.Done()}

	if id.IsValid() {
		if s.calls[id] != nil {
			return nil, nil
		}

		s.calls[id] = dst
	} else {
		if s.standalone != nil {
			return nil, nil
		}

		s.standalone = dst
	}

	return dst, func() {
		s.mu.Lock()
		defer s.mu.Unlock()

		if id.IsValid() {
			delete(s.calls, id)
		} else {
			s.standalone = nil
		}
	}
}

// Initialize completes the handshake before exposing the session ID.
// The original initialize response (including errors) goes back to the client.
func (s *Session) Initialize(ctx context.Context, req *jsonrpc.Request) (*jsonrpc.Response, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	stream, detach := s.attach(ctx, req.ID)
	defer detach()

	if err := s.write(ctx, req); err != nil {
		return nil, err
	}

	for {
		select {
		case msg := <-stream.messages:
			if res, ok := msg.(*jsonrpc.Response); ok {
				return res, nil
			}

			if call, ok := msg.(*jsonrpc.Request); ok && call.IsCall() {
				if call.Method != "ping" {
					return nil, errors.New("unexpected request during initialization")
				}

				if err := s.write(ctx, &jsonrpc.Response{ID: call.ID, Result: json.RawMessage(`{}`)}); err != nil {
					return nil, err
				}
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-s.ctx.Done():
			return nil, s.ctx.Err()
		}
	}
}

// Serve handles a POST message or a standalone GET stream (nil message).
func (s *Session) Serve(w http.ResponseWriter, r *http.Request, msg jsonrpc.Message) {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	call, ok := msg.(*jsonrpc.Request)

	var id jsonrpc.ID
	if ok {
		id = call.ID
	}

	if msg != nil && !id.IsValid() {
		if err := s.write(ctx, msg); err != nil {
			http.Error(w, "stdio unavailable", http.StatusBadGateway)
			return
		}

		w.WriteHeader(http.StatusAccepted)

		return
	}

	dst, detach := s.attach(ctx, id)
	if dst == nil {
		http.Error(w, "duplicate MCP stream", http.StatusConflict)
		return
	}
	defer detach()

	if msg != nil {
		if err := s.write(ctx, msg); err != nil {
			http.Error(w, "stdio unavailable", http.StatusBadGateway)
			return
		}
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	controller := http.NewResponseController(w)

	if id.IsValid() {
		// Cancel upstream work when the client disappears or an SSE write fails.
		// A response already dispatched by the reader completes the call.
		defer func() {
			s.mu.Lock()

			complete := dst.complete

			s.mu.Unlock()

			if !complete && s.ctx.Err() == nil {
				params, _ := json.Marshal(map[string]any{"requestId": id.Raw()})
				_ = s.control(&jsonrpc.Request{Method: "notifications/cancelled", Params: params})
			}
		}()
	}

	if controller.Flush() != nil {
		return
	}

	for {
		select {
		case next := <-dst.messages:
			data, err := jsonrpc.EncodeMessage(next)
			if err != nil {
				return
			}

			if _, err := fmt.Fprintf(w, "event: message\ndata: %s\n\n", data); err != nil || controller.Flush() != nil {
				return
			}

			if _, ok := next.(*jsonrpc.Response); ok {
				return
			}
		case <-ctx.Done():
			return
		case <-s.ctx.Done():
			return
		}
	}
}
