package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// responseSocket holds a worker's Responses connection across turns.
type responseSocket struct {
	conn        *websocket.Conn // Dedicated connection when the worker runs alone.
	hub         *socketHub      // Optional connection shared by parallel workers.
	unavailable bool            // Whether to skip further socket attempts for this worker.
}

// close closes and clears the worker's dedicated WebSocket connection.
func (s *responseSocket) close() {
	if s.conn != nil {
		s.conn.CloseNow()
		s.conn = nil
	}
}

// socketCreate frames a Responses request for WebSocket delivery.
type socketCreate struct {
	Type            string `json:"type"`                           // Event name for creating a response.
	Stream          string `json:"stream_id,omitempty"`            // Worker identifier for multiplexed requests.
	Previous        string `json:"previous_response_id,omitempty"` // Response ID to continue when sending only new items.
	responseRequest        // Model options and input for this turn.
}

// socketEvent decodes the terminal reply for one WebSocket request.
type socketEvent struct {
	Type   string `json:"type"`      // Event kind indicating completion or failure.
	Stream string `json:"stream_id"` // Worker identifier used to route this reply.
	Status int    `json:"status"`    // Provider status code for a failed request.
	// Structured failure details used to decide whether to retry.
	Error struct {
		Code string `json:"code"` // Provider error code such as previous_response_not_found.
	} `json:"error"`
	// Completed or interrupted turn and its reported usage.
	Response struct {
		ID     string            `json:"id"`     // Response handle for the next incremental turn.
		Output []json.RawMessage `json:"output"` // Complete response items retained for conversation history.
		Usage  json.RawMessage   `json:"usage"`  // Token counts reported for this attempt.
	} `json:"response"`
}

// readTerminal reads until a terminal event arrives or the connection fails.
func readTerminal(ctx context.Context, conn *websocket.Conn) (socketEvent, error) {
	for {
		var event socketEvent
		if err := wsjson.Read(ctx, conn, &event); err != nil {
			return socketEvent{}, err
		}
		switch event.Type {
		case "response.completed", "error", "response.failed", "response.incomplete", "response.cancelled":
			return event, nil
		}
	}
}

// socketHub routes replies from a shared WebSocket to individual workers.
// Each worker has at most one outstanding turn. A single reader dispatches
// interleaved terminal events to the corresponding worker in FIFO order.
type socketHub struct {
	once       sync.Once          // Ensures workers share one connection attempt.
	conn       *websocket.Conn    // WebSocket shared by all workers.
	dialErr    error              // Connection failure shared with waiting workers.
	readErr    error              // Terminal reader error published when done closes.
	dialStatus int                // HTTP status returned by the upgrade attempt.
	replies    []chan socketEvent // One reply channel per worker, indexed from zero.
	// Closed when the reader exits.
	done     chan struct{}
	fallback sync.Once // Limits the HTTP fallback notice to one per hub.
}

// newSocketHub allocates a reply channel for each worker sharing a connection.
func newSocketHub(n int) *socketHub {
	h := &socketHub{done: make(chan struct{}), replies: make([]chan socketEvent, n)}
	for i := range n {
		h.replies[i] = make(chan socketEvent, 1)
	}
	return h
}

// close closes the shared connection and waits for its reader to exit.
func (h *socketHub) close() {
	if h.conn != nil {
		h.conn.CloseNow()
		<-h.done
	}
}

// read routes terminal events to workers and signals all waiters when reading stops.
func (h *socketHub) read(ctx context.Context) {
	defer close(h.done)
	for {
		event, err := readTerminal(ctx, h.conn)
		if err != nil {
			h.readErr = err
			return
		}
		id, err := strconv.Atoi(event.Stream)
		if err != nil || id < 1 || id > len(h.replies) {
			h.readErr = errors.New("WebSocket did not identify the response stream")
			if event.Status == http.StatusUnauthorized {
				h.readErr = &credentialError{"model authentication failed (HTTP 401)"}
			} else if event.Status == http.StatusTooManyRequests {
				h.readErr = errRateLimited
			}
			return
		}
		select {
		case h.replies[id-1] <- event:
		default:
			h.readErr = errors.New("unexpected extra response")
			return
		}
	}
}

// dialSocket opens an authenticated WebSocket and records the upgrade status when available.
func (c *modelClient) dialSocket(ctx context.Context, endpoint url.URL) (*websocket.Conn, error) {
	header := make(http.Header)
	c.authorize(header)
	dialCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	conn, res, err := websocket.Dial(dialCtx, endpoint.String(), &websocket.DialOptions{HTTPClient: c.http, HTTPHeader: header})
	if res != nil {
		c.status = res.StatusCode
	}
	if err != nil {
		if res != nil && res.StatusCode == http.StatusUnauthorized {
			return nil, fmt.Errorf("Responses WebSocket handshake: %w", c.unauthorizedResponse(res.Body))
		}
		return nil, err
	}
	conn.SetReadLimit(4 << 20)
	return conn, nil
}

var errMissingResponse = errors.New("previous response expired")
var errRateLimited = errors.New("model endpoint returned HTTP 429")
var errTerminalResponse = errors.New("Responses request did not complete")
var errWebSocketRequired = errors.New("Responses WebSocket required")

// responsesTurn returns the response ID and output, using HTTP recovery when permitted.
func (c *modelClient) responsesTurn(
	ctx context.Context, request responseRequest, previousID string, nextInput int,
) (string, []json.RawMessage, error) {
	endpoint := *c.endpoint
	endpoint.Path = strings.TrimSuffix(endpoint.Path, "/chat/completions") + "/responses"
	endpoint.RawPath = ""
	available := c.useWebSocket && !c.socket.unavailable
	if !available && c.requireWebSocket {
		return "", nil, errWebSocketRequired
	}
	if available {
		id, output, err := c.sendSocketHistory(ctx, endpoint, request, previousID, nextInput)
		if err == nil {
			return id, output, nil
		}
		if problem := c.socketFailure(ctx, err); problem != nil {
			return "", nil, problem
		}
	}
	output, err := c.exchangeResponses(ctx, endpoint.String(), request)
	return "", output, err
}

// sendSocketHistory sends new conversation items and restores full history when a continuation expires.
func (c *modelClient) sendSocketHistory(
	ctx context.Context, endpoint url.URL, request responseRequest, previousID string, nextInput int,
) (string, []json.RawMessage, error) {
	incremental := request
	if previousID != "" {
		incremental.Input = request.Input[nextInput:]
	}
	id, output, err := c.socketTurn(ctx, endpoint, incremental, previousID)
	if errors.Is(err, errMissingResponse) && previousID != "" && c.official {
		id, output, err = c.socketTurn(ctx, endpoint, request, "")
	}
	return id, output, err
}

// socketFailure disables a failed socket and returns nil only when an HTTP replay is appropriate.
func (c *modelClient) socketFailure(ctx context.Context, err error) error {
	c.socket.close()
	c.socket.unavailable = true
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if _, ok := errors.AsType[*credentialError](err); ok {
		return err
	}
	if c.requireWebSocket {
		return c.requiredSocketError(err)
	}
	if c.status == http.StatusTooManyRequests || errors.Is(err, errRateLimited) {
		return errRateLimited
	}
	if errors.Is(err, errTerminalResponse) {
		return err
	}
	notify := func() { fmt.Fprintln(os.Stderr, "Responses WebSocket unavailable. Continuing over HTTP.") }
	if c.socket.hub != nil {
		c.socket.hub.fallback.Do(notify)
	} else {
		notify()
	}
	return nil
}

// requiredSocketError reports a safe failure without disclosing endpoint URLs or peer messages.
func (c *modelClient) requiredSocketError(err error) error {
	switch {
	case c.status == http.StatusTooManyRequests || errors.Is(err, errRateLimited):
		return fmt.Errorf("%w: %w", errWebSocketRequired, errRateLimited)
	case errors.Is(err, errTerminalResponse):
		return fmt.Errorf("%w: %w", errWebSocketRequired, errTerminalResponse)
	case c.status != 0 && c.status != http.StatusSwitchingProtocols:
		return fmt.Errorf("%w: endpoint returned HTTP %d", errWebSocketRequired, c.status)
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("%w: request timed out", errWebSocketRequired)
	default:
		return fmt.Errorf("%w: connection failed", errWebSocketRequired)
	}
}

// socketTurn sends one socket request and returns its response ID and output items.
func (c *modelClient) socketTurn(
	ctx context.Context, endpoint url.URL, request responseRequest, previousID string,
) (id string, output []json.RawMessage, problem error) {
	create := socketCreate{Type: "response.create", Previous: previousID, responseRequest: request}
	h := c.socket.hub
	if h != nil {
		create.Stream = strconv.Itoa(c.worker + 1)
	}
	call := c.beginCall("responses_websocket", create, previousID != "")
	defer func() { c.finishCall(call, output, problem) }()
	conn, err := c.socketConnection(ctx, endpoint)
	if err != nil {
		return "", nil, err
	}
	if c.http.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.http.Timeout)
		defer cancel()
	}
	if err := wsjson.Write(ctx, conn, create); err != nil {
		return "", nil, err
	}
	event, err := c.socketReply(ctx, conn)
	if err != nil {
		return "", nil, err
	}
	return c.finishSocketTurn(event)
}

// socketConnection opens at most one connection for the current worker or shared hub.
func (c *modelClient) socketConnection(ctx context.Context, endpoint url.URL) (*websocket.Conn, error) {
	h := c.socket.hub
	if h != nil {
		h.once.Do(func() {
			h.conn, h.dialErr = c.dialSocket(ctx, endpoint)
			h.dialStatus = c.status
			if h.dialErr == nil {
				go h.read(ctx)
			}
		})
		if h.dialErr != nil {
			c.status = h.dialStatus
			return nil, h.dialErr
		}
		select {
		case <-h.done:
			return nil, h.readErr
		default:
		}
		return h.conn, nil
	}
	if c.socket.conn == nil {
		var err error
		c.socket.conn, err = c.dialSocket(ctx, endpoint)
		if err != nil {
			return nil, err
		}
	}
	return c.socket.conn, nil
}

// socketReply reads a dedicated connection or waits for the reply routed to this worker.
func (c *modelClient) socketReply(ctx context.Context, conn *websocket.Conn) (socketEvent, error) {
	h := c.socket.hub
	if h == nil {
		return readTerminal(ctx, conn)
	}
	replies := h.replies[c.worker]
	select {
	case event := <-replies:
		return event, nil
	case <-ctx.Done():
		return socketEvent{}, ctx.Err()
	case <-h.done:
		// The reader may have delivered this worker's last reply before closing.
		select {
		case event := <-replies:
			return event, nil
		default:
			return socketEvent{}, h.readErr
		}
	}
}

// finishSocketTurn records usage and distinguishes terminal generation errors from transport errors.
func (c *modelClient) finishSocketTurn(event socketEvent) (string, []json.RawMessage, error) {
	if event.Type != "response.completed" {
		c.status = event.Status
		if event.Status == http.StatusUnauthorized {
			return "", nil, c.unauthorized(event.Error.Code)
		}
		if event.Error.Code == "previous_response_not_found" {
			return "", nil, errMissingResponse
		}
		if event.Type != "error" {
			// The server already processed this turn. Replaying a failed,
			// incomplete or cancelled generation could bill it twice.
			if len(event.Response.Usage) > 0 {
				c.recordUsage(event.Response.Usage)
			}
			return "", nil, errTerminalResponse
		}
		return "", nil, errors.New("Responses WebSocket turn failed")
	}
	if event.Response.ID == "" || len(event.Response.Output) == 0 {
		return "", nil, errors.New("invalid completed WebSocket response")
	}
	c.recordUsage(event.Response.Usage)
	return event.Response.ID, event.Response.Output, nil
}
