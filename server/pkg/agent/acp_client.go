package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
)

// acpConn is a JSON-RPC 2.0 client over an ACP agent's stdio, one message per
// line. Its parse method is run's parser, so notifications and the agent's
// own requests are handled on the goroutine reading the agent's output.
type acpConn struct {
	wmu sync.Mutex
	w   io.WriteCloser

	mu    sync.Mutex
	next  int64
	calls map[int64]chan acpReply

	gone     chan struct{} // closed once the agent's output has ended
	goneOnce sync.Once

	// notify handles a notification; request answers a request from the agent.
	notify  func(method string, params json.RawMessage, emit emitMessage, res *Result)
	request func(method string, params json.RawMessage) (any, *rpcError)
	// replied runs before a response is handed to its caller; nil = nothing.
	replied func(emit emitMessage)
}

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

// rpcDetailMax is how much of data.message an error's text takes, in bytes.
const rpcDetailMax = 500

// Error adds data.message, where a CLI may put the cause: Grok's limit is only
// "Rate limited" without it.
func (e *rpcError) Error() string {
	var data struct {
		Message string `json:"message"`
	}
	text, detail := e.Message, ""
	if json.Unmarshal(e.Data, &data) == nil { // data can have any shape
		detail = strings.TrimSpace(data.Message)
	}
	if len(detail) > rpcDetailMax {
		// Cut between words: half a key wouldn't be recognised and blanked.
		detail = strings.TrimSpace(detail[:max(0, strings.LastIndexAny(detail[:rpcDetailMax], " \n\t"))])
		if detail != "" {
			detail += "…"
		}
	}
	switch {
	case detail == "" || strings.Contains(text, strings.TrimSuffix(detail, "…")):
	case text == "":
		text = detail
	default:
		text += ": " + detail
	}
	return fmt.Sprintf("%s (code %d)", text, e.Code)
}

type acpReply struct {
	result json.RawMessage
	err    *rpcError
}

var errACPGone = errors.New("ACP agent exited")

func newACPConn(w io.WriteCloser) *acpConn {
	return &acpConn{w: w, calls: map[int64]chan acpReply{}, gone: make(chan struct{})}
}

func (c *acpConn) write(v map[string]any) error {
	v["jsonrpc"] = "2.0"
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_, err = c.w.Write(append(b, '\n'))
	return err
}

// closeInput ends the agent's input, which asks it to exit.
func (c *acpConn) closeInput() {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.w.Close()
}

// start sends a request; its reply arrives on the channel.
func (c *acpConn) start(method string, params any) (<-chan acpReply, error) {
	ch := make(chan acpReply, 1)
	c.mu.Lock()
	c.next++
	id := c.next
	c.calls[id] = ch
	c.mu.Unlock()
	if err := c.write(map[string]any{"id": id, "method": method, "params": params}); err != nil {
		c.mu.Lock()
		delete(c.calls, id)
		c.mu.Unlock()
		return nil, err
	}
	return ch, nil
}

// await waits for a reply and decodes its result into out.
func (c *acpConn) await(ctx context.Context, ch <-chan acpReply, out any) error {
	select {
	case r := <-ch:
		if r.err != nil {
			return r.err
		}
		if out == nil || len(r.result) == 0 || string(r.result) == "null" {
			return nil
		}
		return json.Unmarshal(r.result, out)
	case <-c.gone:
		return errACPGone
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *acpConn) call(ctx context.Context, method string, params, out any) error {
	ch, err := c.start(method, params)
	if err != nil {
		return err
	}
	return c.await(ctx, ch, out)
}

func (c *acpConn) notifyAgent(method string, params any) error {
	return c.write(map[string]any{"method": method, "params": params})
}

func (c *acpConn) close() { c.goneOnce.Do(func() { close(c.gone) }) }

func (c *acpConn) parse(line []byte, emit emitMessage, res *Result) (bool, error) {
	var m struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
		Result json.RawMessage `json:"result"`
		Error  *rpcError       `json:"error"`
	}
	if err := json.Unmarshal(line, &m); err != nil {
		return false, fmt.Errorf("invalid ACP message: %w", err)
	}
	switch {
	case m.Method != "" && len(m.ID) > 0:
		result, rerr := c.request(m.Method, m.Params)
		reply := map[string]any{"id": m.ID}
		if rerr != nil {
			reply["error"] = rerr
		} else {
			reply["result"] = result
		}
		// The agent may be gone already; its exit is reported elsewhere.
		_ = c.write(reply)
	case m.Method != "":
		c.notify(m.Method, m.Params, emit, res)
	default:
		var id int64
		if json.Unmarshal(m.ID, &id) != nil {
			return false, nil
		}
		if c.replied != nil {
			c.replied(emit)
		}
		c.mu.Lock()
		ch := c.calls[id]
		delete(c.calls, id)
		c.mu.Unlock()
		if ch != nil {
			ch <- acpReply{m.Result, m.Error}
		}
	}
	return false, nil
}
