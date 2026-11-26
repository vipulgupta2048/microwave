// Package qmp is a minimal QMP client over a unix socket: one connection,
// sequential commands, events skipped.
package qmp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"
)

// commandTimeout bounds one command round trip.
const commandTimeout = 30 * time.Second

// Client is one unix-socket connection; commands run sequentially.
type Client struct {
	conn   net.Conn
	reader *bufio.Reader
}

type reply struct {
	Return json.RawMessage `json:"return"`
	Error  *struct {
		Desc string `json:"desc"`
	} `json:"error"`
	Event string          `json:"event"`
	QMP   json.RawMessage `json:"QMP"`
}

func openSocket(ctx context.Context, socket string, retry time.Duration) (net.Conn, error) {
	deadline := time.Now().Add(retry)
	var dialer net.Dialer
	for {
		conn, err := dialer.DialContext(ctx, "unix", socket)
		if err == nil {
			return conn, nil
		}
		if ctx.Err() != nil || !time.Now().Before(deadline) {
			return nil, fmt.Errorf("QMP socket not reachable: %s: %w", socket, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Dial connects to a QMP socket (retrying for up to retry) and negotiates
// capabilities.
func Dial(ctx context.Context, socket string, retry time.Duration) (*Client, error) {
	conn, err := openSocket(ctx, socket, retry)
	if err != nil {
		return nil, err
	}
	c := &Client{conn: conn, reader: bufio.NewReader(conn)}
	if _, err := c.Execute(ctx, "qmp_capabilities", nil); err != nil {
		conn.Close()
		return nil, err
	}
	return c, nil
}

// Close closes the connection.
func (c *Client) Close() error { return c.conn.Close() }

// readReply returns the next command reply, skipping the greeting and events.
func (c *Client) readReply() (reply, error) {
	for {
		line, err := c.reader.ReadBytes('\n')
		if err != nil {
			return reply{}, err
		}
		var r reply
		if err := json.Unmarshal(line, &r); err != nil {
			return reply{}, fmt.Errorf("bad QMP line %q: %w", line, err)
		}
		if r.Event != "" || r.QMP != nil {
			continue
		}
		return r, nil
	}
}

// Execute runs one command and returns its "return" payload. args may be nil.
func (c *Client) Execute(ctx context.Context, command string, args any) (json.RawMessage, error) {
	payload := map[string]any{"execute": command}
	if args != nil {
		payload["arguments"] = args
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("QMP %s: %w", command, err)
	}
	deadline := time.Now().Add(commandTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = c.conn.SetDeadline(deadline)
	// Unblock the read when the context is cancelled.
	stop := context.AfterFunc(ctx, func() { _ = c.conn.SetDeadline(time.Unix(1, 0)) })
	defer stop()
	if _, err := c.conn.Write(append(data, '\n')); err != nil {
		return nil, fmt.Errorf("QMP %s: %w", command, err)
	}
	r, err := c.readReply()
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("QMP %s: %w", command, ctx.Err())
		}
		if errors.Is(err, net.ErrClosed) || isTimeout(err) {
			return nil, fmt.Errorf("QMP %s timed out: %w", command, err)
		}
		return nil, fmt.Errorf("QMP %s: %w", command, err)
	}
	if r.Error != nil {
		return nil, fmt.Errorf("QMP %s: %s", command, r.Error.Desc)
	}
	return r.Return, nil
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// Once runs one command on a fresh connection.
func Once(ctx context.Context, socket, command string, args any) (json.RawMessage, error) {
	c, err := Dial(ctx, socket, 0)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	return c.Execute(ctx, command, args)
}
