package bridge

import (
	"context"
	"testing"
	"time"

	"delta/core/inproc"
)

// A panic in the host's accept for one player closes that player's connection only.
func TestInProcessAcceptPanicClosesTheConnection(t *testing.T) {
	old := InProcessAccept
	defer func() { InProcessAccept = old }()
	InProcessAccept = func(*inproc.Conn) { panic("host bug") }
	c, err := inProcessNet{}.DialContext(context.Background(), "127.0.0.1:19132")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-c.(*inproc.Conn).Closed():
	case <-time.After(2 * time.Second):
		t.Fatal("connection left open after the panic")
	}
	InProcessAccept = nil
	if _, err := (inProcessNet{}).DialContext(context.Background(), "x"); err == nil {
		t.Fatal("a dial without a host must fail")
	}
}
