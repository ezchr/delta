package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"
)

// client is the plugin side of Beacon's plugin API (2, and 1 with an older Beacon): JSON-RPC 2.0, one JSON message per line,
// over the loopback connection to BEACON_PLUGIN_ADDR.
type client struct {
	c      net.Conn
	wmu    sync.Mutex
	mu     sync.Mutex
	nextID int64
	wait   map[int64]chan reply
	closed chan struct{}
	// onNotify gets Beacon's notifications (backends.changed, shutdown).
	onNotify func(method string, params json.RawMessage)
}

type reply struct {
	Result json.RawMessage
	Err    error
}

type wireMsg struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int64          `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// apiError is an error Beacon answered with.
type apiError struct {
	Code    int
	Message string
}

func (e *apiError) Error() string { return e.Message }

func dialBeacon(addr string) (*client, error) {
	conn, err := net.DialTimeout("tcp", addr, 10*time.Second)
	if err != nil {
		return nil, fmt.Errorf("connect to Beacon: %w", err)
	}
	return newClient(conn), nil
}

func newClient(conn net.Conn) *client {
	c := &client{c: conn, wait: map[int64]chan reply{}, closed: make(chan struct{})}
	go c.read()
	return c
}

func (c *client) read() {
	defer func() {
		c.mu.Lock()
		for id, ch := range c.wait {
			ch <- reply{Err: errors.New("connection to Beacon closed")}
			delete(c.wait, id)
		}
		c.mu.Unlock()
		close(c.closed)
	}()
	sc := bufio.NewScanner(c.c)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		var m wireMsg
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			continue
		}
		if m.Method != "" {
			if c.onNotify != nil {
				go c.onNotify(m.Method, m.Params)
			}
			continue
		}
		if m.ID == nil {
			continue
		}
		c.mu.Lock()
		ch := c.wait[*m.ID]
		delete(c.wait, *m.ID)
		c.mu.Unlock()
		if ch == nil {
			continue
		}
		if m.Error != nil {
			ch <- reply{Err: &apiError{Code: m.Error.Code, Message: m.Error.Message}}
		} else {
			ch <- reply{Result: m.Result}
		}
	}
}

func (c *client) send(m wireMsg) error {
	m.JSONRPC = "2.0"
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_ = c.c.SetWriteDeadline(time.Now().Add(10 * time.Second))
	_, err = c.c.Write(append(b, '\n'))
	return err
}

// call sends a request and decodes its result into out (which may be nil).
func (c *client) call(ctx context.Context, method string, params, out any) error {
	p, err := json.Marshal(params)
	if err != nil {
		return err
	}
	ch := make(chan reply, 1)
	c.mu.Lock()
	c.nextID++
	id := c.nextID
	c.wait[id] = ch
	c.mu.Unlock()
	if err := c.send(wireMsg{ID: &id, Method: method, Params: p}); err != nil {
		c.mu.Lock()
		delete(c.wait, id)
		c.mu.Unlock()
		return err
	}
	select {
	case r := <-ch:
		if r.Err != nil {
			return r.Err
		}
		if out != nil {
			return json.Unmarshal(r.Result, out)
		}
		return nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.wait, id)
		c.mu.Unlock()
		return ctx.Err()
	}
}

func (c *client) notify(method string, params any) error {
	p, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return c.send(wireMsg{Method: method, Params: p})
}

// helloResult is hello's result.
type helloResult struct {
	APIVersion    int            `json:"api_version"`
	BeaconVersion string         `json:"beacon_version"`
	Name          string         `json:"name"`
	Config        map[string]any `json:"config"`
	Permissions   []string       `json:"permissions"`
	Backends      []backend      `json:"backends"`
}

// apiVersion is the plugin API version this plugin is written for.
const apiVersion = 2

func (c *client) hello(secret, version string) (helloResult, error) {
	var h helloResult
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := c.call(ctx, "hello", map[string]any{"secret": secret, "api_version": apiVersion, "version": version}, &h); err != nil {
		return h, fmt.Errorf("hello: %w", err)
	}
	if h.APIVersion < 1 || h.APIVersion > apiVersion {
		return h, fmt.Errorf("Beacon speaks plugin API %d, this Delta %d", h.APIVersion, apiVersion)
	}
	signs := false
	for _, p := range h.Permissions {
		signs = signs || p == "sign-logins"
	}
	if !signs {
		return h, errors.New("Beacon does not let this plugin sign logins (sign-logins = false under [plugins.delta]?): Java players could not join")
	}
	return h, nil
}
