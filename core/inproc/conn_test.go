package inproc

import (
	"errors"
	"net"
	"os"
	"testing"
	"time"
)

func TestPipeKeepsBatches(t *testing.T) {
	c, s := Pipe(&net.TCPAddr{IP: net.IPv4(203, 0, 113, 5), Port: 5000}, &Player{Name: "Steve"})
	buf := []byte{1, 2, 3}
	c.Write(buf)
	buf[0] = 9 // the batch was copied
	c.Write([]byte{4})
	if b, _ := s.ReadPacket(); len(b) != 3 || b[0] != 1 {
		t.Fatalf("first batch %v", b)
	}
	if b, _ := s.ReadPacket(); len(b) != 1 || b[0] != 4 {
		t.Fatalf("second batch %v", b)
	}
	if s.RemoteAddr().String() != "203.0.113.5:5000" || s.Player.Name != "Steve" {
		t.Fatal("server end lost the player")
	}
}

func TestCloseDeliversWhatWasWritten(t *testing.T) {
	c, s := Pipe(nil, nil)
	s.Write([]byte{7}) // a Disconnect, say
	s.Close()
	if b, err := c.ReadPacket(); err != nil || b[0] != 7 {
		t.Fatalf("%v %v", b, err)
	}
	if _, err := c.ReadPacket(); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("after close: %v", err)
	}
	if _, err := c.Write([]byte{1}); err == nil {
		t.Fatal("write after close")
	}
}

func TestReadDeadline(t *testing.T) {
	c, _ := Pipe(nil, nil)
	c.SetReadDeadline(time.Now().Add(30 * time.Millisecond))
	if _, err := c.ReadPacket(); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("%v", err)
	}
	// A deadline set while a read waits wakes it.
	c.SetReadDeadline(time.Time{})
	done := make(chan error)
	go func() { _, err := c.ReadPacket(); done <- err }()
	time.Sleep(20 * time.Millisecond)
	c.SetReadDeadline(time.Now())
	select {
	case err := <-done:
		if !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("read did not see the new deadline")
	}
}
