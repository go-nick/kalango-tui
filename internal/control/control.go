// Package control is the local socket through which agents see and drive a running
// kalango. It's line-delimited JSON over a Unix socket in the user's runtime folder:
// one request per line, one response per line.
//
// The socket only ever carries what's on screen and the commands a person could
// give with the keyboard. It never carries a password: privileged actions stop at
// kalango's own password screen, for the person in front of it.
package control

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// Request asks the running app for something.
type Request struct {
	ID     int             `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

// Response answers one request: a result, or an error in plain words.
type Response struct {
	ID     int             `json:"id"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

// Path is where the running app listens: $XDG_RUNTIME_DIR/kalango.sock, a folder
// only this user can enter.
func Path() string {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = filepath.Join("/run/user", strconv.Itoa(os.Getuid()))
	}
	return filepath.Join(dir, "kalango.sock")
}

// ErrNotRunning means no kalango app is open to talk to.
var ErrNotRunning = errors.New("kalango isn't open: start it with 'kalango' in a terminal, then try again")

// ErrAlreadyRunning means another kalango app already owns the socket.
var ErrAlreadyRunning = errors.New("another kalango is already open")

// Listen claims the socket. A socket left behind by a kalango that crashed is
// replaced; one that still answers belongs to another open kalango.
func Listen(path string) (net.Listener, error) {
	if conn, err := net.DialTimeout("unix", path, time.Second); err == nil {
		conn.Close()
		return nil, ErrAlreadyRunning
	}
	os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	// Only this user may connect, even if the folder were shared
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		return nil, err
	}
	return ln, nil
}

// Handler answers one request.
type Handler func(Request) Response

// Serve answers requests on ln until it's closed. Each connection may send many
// requests; they're answered in order.
func Serve(ln net.Listener, handle Handler) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go func() {
			defer conn.Close()
			in := bufio.NewScanner(conn)
			in.Buffer(make([]byte, 64*1024), 1024*1024)
			enc := json.NewEncoder(conn)
			for in.Scan() {
				var req Request
				if err := json.Unmarshal(in.Bytes(), &req); err != nil {
					enc.Encode(Response{Error: "not a valid request: " + err.Error()})
					continue
				}
				if err := enc.Encode(handle(req)); err != nil {
					return
				}
			}
		}()
	}
}

// Client talks to a running kalango.
type Client struct {
	mu   sync.Mutex
	conn net.Conn
	in   *bufio.Scanner
	next int
}

// Dial connects to the running app.
func Dial(path string) (*Client, error) {
	conn, err := net.DialTimeout("unix", path, 2*time.Second)
	if err != nil {
		return nil, ErrNotRunning
	}
	in := bufio.NewScanner(conn)
	in.Buffer(make([]byte, 64*1024), 16*1024*1024)
	return &Client{conn: conn, in: in}, nil
}

// Close hangs up.
func (c *Client) Close() error { return c.conn.Close() }

// Call sends one request and returns its raw result, waiting up to 30 seconds.
func (c *Client) Call(method string, params any) (json.RawMessage, error) {
	return c.CallTimeout(method, params, 30*time.Second)
}

// CallTimeout is Call with its own wait, for requests that wait for the person.
func (c *Client) CallTimeout(method string, params any, wait time.Duration) (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.next++
	req := Request{ID: c.next, Method: method}
	if params != nil {
		raw, err := json.Marshal(params)
		if err != nil {
			return nil, err
		}
		req.Params = raw
	}
	line, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	c.conn.SetDeadline(time.Now().Add(wait))
	if _, err := c.conn.Write(append(line, '\n')); err != nil {
		return nil, ErrNotRunning
	}
	if !c.in.Scan() {
		return nil, ErrNotRunning
	}
	var resp Response
	if err := json.Unmarshal(c.in.Bytes(), &resp); err != nil {
		return nil, fmt.Errorf("kalango's answer isn't readable: %w", err)
	}
	if resp.Error != "" {
		return nil, errors.New(resp.Error)
	}
	return resp.Result, nil
}
