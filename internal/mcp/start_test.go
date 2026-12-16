package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"
	"time"
)

// slowHello is a stand-in whose initialize takes hold long, so a test can
// act while a start is being opened.
func slowHello(hold time.Duration) *fakeServer {
	f := &fakeServer{}
	f.handler = func(f *fakeServer, method string, params json.RawMessage) ([]string, any, bool) {
		if method == "initialize" {
			time.Sleep(hold)
		}
		return stdHandler(f, method, params)
	}
	return f
}

// heldHello is a stand-in whose initialize waits until the test lets it
// go (or 10 seconds pass), so a test acts while a start is surely being
// opened, whatever the machine's load: a fixed hold let the start finish
// before Close under load (pre-release pass 1 of v0.7.1, P8).
func heldHello(t *testing.T) *fakeServer {
	gate := make(chan struct{})
	t.Cleanup(func() { close(gate) })
	f := &fakeServer{}
	f.handler = func(f *fakeServer, method string, params json.RawMessage) ([]string, any, bool) {
		if method == "initialize" {
			select {
			case <-gate:
			case <-time.After(10 * time.Second):
			}
		}
		return stdHandler(f, method, params)
	}
	return f
}

// Close while a start is being opened kills that start's process, and the
// start does not become current afterwards: nothing is left running.
func TestCloseDuringAStartKillsIt(t *testing.T) {
	f := heldHello(t)
	c := newClient("slowhello", f.spawn, 30*time.Second, 30*time.Second, "test", "")
	done := make(chan error, 1)
	go func() {
		_, err := c.ListTools(context.Background())
		done <- err
	}()
	eventually(t, "the start beginning", func() bool { return f.spawnCount() == 1 })
	c.Close()
	// The start cannot finish by itself while the gate is shut, so it
	// must end because Close stopped it, well before the gate's own
	// 10-second limit (pre-release pass 2 of v0.7.1, Q3).
	select {
	case err := <-done:
		if err == nil {
			t.Error("a start closed while opening must fail")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not stop the start")
	}
	if !f.wasKilled(1) {
		t.Error("the process of the start that was closed was not killed")
	}
	if c.live() != nil {
		t.Error("the closed start became current")
	}
}

// Close between the process starting and the client holding its kill: the
// start is ended all the same, and does not become current.
func TestCloseRightAfterTheSpawnIsSeen(t *testing.T) {
	f := heldHello(t)
	var c *Client
	spawn := func() (io.WriteCloser, io.ReadCloser, func(), error) {
		in, out, kill, err := f.spawn()
		c.Close()
		return in, out, kill, err
	}
	c = newClient("slowhello", spawn, 30*time.Second, 30*time.Second, "test", "")
	done := make(chan error, 1)
	go func() {
		_, err := c.ListTools(context.Background())
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Error("a start closed while opening must fail")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not stop the start")
	}
	if !f.wasKilled(1) || c.live() != nil {
		t.Error("the process of the start that was closed is left")
	}
}

// A second caller waiting on another caller's start gives up at its own
// deadline, not the start's.
func TestAStartWaitAnswersToTheCallersContext(t *testing.T) {
	f := slowHello(time.Second)
	c := newClient("slowhello", f.spawn, 3*time.Second, 3*time.Second, "test", "")
	defer c.Close()
	go func() { _, _ = c.ListTools(context.Background()) }()
	eventually(t, "the first start beginning", func() bool { return f.spawnCount() == 1 })

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, _, err := c.CallTool(ctx, "check_ip", nil)
	if elapsed := time.Since(start); elapsed > 600*time.Millisecond {
		t.Errorf("the waiting call took %v for its 100ms", elapsed)
	}
	var ce *CallError
	if !errors.As(err, &ce) || ce.Sent || !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v — want a not-sent CallError carrying the caller's deadline", err)
	}
}
