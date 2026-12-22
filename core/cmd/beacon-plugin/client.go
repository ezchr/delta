package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"sync"
	"time"
)

// client is the plugin side of Beacon's plugin API (3, and 2 or 1 with an older Beacon): JSON-RPC 2.0, one JSON message per line,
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
	// onRequest answers Beacon's requests (API 3).
	onRequest func(method string, params json.RawMessage) error
}

type reply struct {
	Result json.RawMessage
	Err    error
}

type wireMsg struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *wireError      `json:"error,omitempty"`
}

type wireError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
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
		if m.Method != "" && len(m.ID) > 0 {
			go c.answer(m)
			continue
		}
		if m.Method != "" {
			if c.onNotify != nil {
				go c.onNotify(m.Method, m.Params)
			}
			continue
		}
		id, err := strconv.ParseInt(string(m.ID), 10, 64)
		if err != nil {
			continue
		}
		c.mu.Lock()
		ch := c.wait[id]
		delete(c.wait, id)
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

// answer runs a request of Beacon's and tells it the outcome.
func (c *client) answer(m wireMsg) {
	r := wireMsg{ID: m.ID, Result: json.RawMessage(`{}`)}
	err := errors.New("no method " + m.Method)
	if c.onRequest != nil {
		err = c.onRequest(m.Method, m.Params)
	}
	if err != nil {
		r.Result, r.Error = nil, &wireError{Code: -32003, Message: err.Error()}
	}
	_ = c.send(r)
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
	if err := c.send(wireMsg{ID: json.RawMessage(strconv.FormatInt(id, 10)), Method: method, Params: p}); err != nil {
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
const apiVersion = 3

func (c *client) hello(secret, version string) (helloResult, error) {
	var h helloResult
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	speak := apiVersion
	if v, err := strconv.Atoi(os.Getenv("BEACON_PLUGIN_API")); err == nil && v < speak {
		speak = v // an older Beacon refuses a plugin that says a newer version than its own
	}
	if err := c.call(ctx, "hello", map[string]any{"secret": secret, "api_version": speak, "version": version}, &h); err != nil {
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
