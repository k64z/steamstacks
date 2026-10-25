package steamclient

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/k64z/steamstacks/protocol"
	"google.golang.org/protobuf/proto"
)

// asyncTimeout bounds how long a test waits for something a goroutine should
// do. It is generous on purpose: a select returns as soon as the event
// arrives, so a passing test never pays for it, while go test -race running
// every package at once can delay a goroutine past a tight 1s deadline.
const asyncTimeout = 5 * time.Second

func TestFireDisconnectCallsHandler(t *testing.T) {
	got := make(chan *DisconnectEvent, 1)
	c := New(WithDisconnectHandler(func(evt *DisconnectEvent) {
		got <- evt
	}))
	c.done = make(chan struct{})

	want := &DisconnectEvent{Err: context.Canceled}
	c.fireDisconnect(want)

	select {
	case evt := <-got:
		if evt.Err != context.Canceled {
			t.Errorf("Err = %v, want %v", evt.Err, context.Canceled)
		}
		if evt.ServerInitiated {
			t.Error("ServerInitiated should be false")
		}
	case <-time.After(asyncTimeout):
		t.Fatalf("OnDisconnect was not called within %v", asyncTimeout)
	}
}

func TestFireDisconnectOnlyOnce(t *testing.T) {
	var count int
	var mu sync.Mutex
	done := make(chan struct{}, 1)

	c := New(WithDisconnectHandler(func(evt *DisconnectEvent) {
		mu.Lock()
		count++
		mu.Unlock()
		// Signal after first invocation.
		select {
		case done <- struct{}{}:
		default:
		}
	}))
	c.done = make(chan struct{})

	c.fireDisconnect(&DisconnectEvent{Err: context.Canceled})
	c.fireDisconnect(&DisconnectEvent{Err: context.DeadlineExceeded})
	c.fireDisconnect(&DisconnectEvent{ServerInitiated: true})

	select {
	case <-done:
	case <-time.After(asyncTimeout):
		t.Fatalf("OnDisconnect was not called within %v", asyncTimeout)
	}

	// Give a little time for any extra goroutines to fire (they shouldn't).
	time.Sleep(50 * time.Millisecond)

	mu.Lock()
	defer mu.Unlock()
	if count != 1 {
		t.Errorf("OnDisconnect called %d times, want 1", count)
	}
}

func TestFireDisconnectNilHandler(t *testing.T) {
	c := New() // no disconnect handler
	c.done = make(chan struct{})

	// Should not panic.
	c.fireDisconnect(&DisconnectEvent{Err: context.Canceled})
}

func TestLoggedOffFiresDisconnect(t *testing.T) {
	got := make(chan *DisconnectEvent, 1)
	c := New(WithDisconnectHandler(func(evt *DisconnectEvent) {
		got <- evt
	}))
	c.done = make(chan struct{})

	body, err := proto.Marshal(&protocol.CMsgClientLoggedOff{
		Eresult: proto.Int32(6),
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	pkt := &Packet{
		EMsg:    EMsgClientLoggedOff,
		IsProto: true,
		Header:  &protocol.CMsgProtoBufHeader{},
		Body:    body,
	}
	c.handlePacket(pkt)

	select {
	case evt := <-got:
		if !evt.ServerInitiated {
			t.Error("ServerInitiated should be true")
		}
		if evt.EResult != 6 {
			t.Errorf("EResult = %d, want 6", evt.EResult)
		}
		if evt.Err != nil {
			t.Errorf("Err = %v, want nil", evt.Err)
		}
	case <-time.After(asyncTimeout):
		t.Fatalf("OnDisconnect was not called within %v", asyncTimeout)
	}
}

func TestReconnectAfterFailedConnect(t *testing.T) {
	// Simulate a client with an active connection whose Reconnect fails
	// (e.g. TLS timeout during Steam outage). A second Reconnect must not
	// panic with "close of closed channel".
	mc := &mockConn{writeCh: make(chan []byte, 1)}
	c := New(WithHTTPClient(&http.Client{
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("connect timeout")
		}),
	}))
	c.conn = mc
	c.done = make(chan struct{})

	ctx := context.Background()

	// First Reconnect: Connect fails because DiscoverServers can't reach Steam.
	if err := c.Reconnect(ctx); err == nil {
		t.Fatal("expected Reconnect to fail")
	}

	// Second Reconnect: must not panic.
	if err := c.Reconnect(ctx); err == nil {
		t.Fatal("expected second Reconnect to fail")
	}
}

// roundTripFunc adapts a function to http.RoundTripper.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestAwaitPacketReturnsOnDone(t *testing.T) {
	c := New()
	c.done = make(chan struct{})

	ch := make(chan *Packet, 1)
	close(c.done) // simulate disconnect

	pkt, err := c.awaitPacket(context.Background(), ch)
	if pkt != nil {
		t.Errorf("pkt = %v, want nil", pkt)
	}
	if err != ErrDisconnected {
		t.Errorf("err = %v, want %v", err, ErrDisconnected)
	}
}
