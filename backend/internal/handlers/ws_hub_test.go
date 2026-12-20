package handlers

import (
	"encoding/json"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// fakeConn records what the hub writes. When blocked is set, writes park until
// released, which lets a test simulate a stalled browser.
type fakeConn struct {
	mu       sync.Mutex
	messages [][]byte
	closed   bool
	block    chan struct{}
	writeErr error
}

func newFakeConn() *fakeConn { return &fakeConn{} }

func (f *fakeConn) WriteMessage(_ int, data []byte) error {
	if f.block != nil {
		<-f.block
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.writeErr != nil {
		return f.writeErr
	}
	f.messages = append(f.messages, append([]byte(nil), data...))
	return nil
}

func (f *fakeConn) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return nil
}

func (f *fakeConn) received() [][]byte {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]byte(nil), f.messages...)
}

// waitForMessages polls until the client's writer goroutine has delivered n
// messages, or the deadline passes.
func waitForMessages(t *testing.T, conn *fakeConn, n int) [][]byte {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if got := conn.received(); len(got) >= n {
			return got
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("timed out waiting for %d messages, got %d", n, len(conn.received()))
	return nil
}

func TestPublishDeliversToSubscribers(t *testing.T) {
	hub := NewHub(testLogger())
	conn := newFakeConn()
	unsub := hub.Subscribe("sub:1", conn)
	defer unsub()

	hub.Publish("sub:1", map[string]any{"type": "grading-end"})

	got := waitForMessages(t, conn, 1)
	var payload map[string]any
	if err := json.Unmarshal(got[0], &payload); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if payload["type"] != "grading-end" {
		t.Errorf("type = %v, want grading-end", payload["type"])
	}
}

func TestPublishIgnoresOtherTopics(t *testing.T) {
	hub := NewHub(testLogger())
	sub1 := newFakeConn()
	sub2 := newFakeConn()
	defer hub.Subscribe("sub:1", sub1)()
	defer hub.Subscribe("sub:2", sub2)()

	hub.Publish("sub:1", map[string]any{"type": "test-case"})
	waitForMessages(t, sub1, 1)

	if got := sub2.received(); len(got) != 0 {
		t.Errorf("sub:2 received %d messages, want 0", len(got))
	}
}

func TestBroadcastJudgeUpdateHitsBothTopics(t *testing.T) {
	hub := NewHub(testLogger())
	perSub := newFakeConn()
	global := newFakeConn()
	defer hub.Subscribe(TopicSubmission(42), perSub)()
	defer hub.Subscribe(TopicAllSubmissions, global)()

	hub.BroadcastJudgeUpdate(42, map[string]any{"type": "grading-begin"})

	waitForMessages(t, perSub, 1)
	waitForMessages(t, global, 1)
}

func TestUnsubscribeStopsDelivery(t *testing.T) {
	hub := NewHub(testLogger())
	conn := newFakeConn()
	unsub := hub.Subscribe("sub:1", conn)

	if hub.SubscriberCount("sub:1") != 1 {
		t.Fatalf("SubscriberCount = %d, want 1", hub.SubscriberCount("sub:1"))
	}
	unsub()
	if hub.SubscriberCount("sub:1") != 0 {
		t.Errorf("SubscriberCount after unsubscribe = %d, want 0", hub.SubscriberCount("sub:1"))
	}

	hub.Publish("sub:1", map[string]any{"type": "ignored"})
	time.Sleep(20 * time.Millisecond)
	if got := conn.received(); len(got) != 0 {
		t.Errorf("received %d messages after unsubscribe, want 0", len(got))
	}

	// Unsubscribing twice must not panic on a closed channel.
	unsub()
}

// TestSlowClientDropped is the regression test for the blocking-broadcast bug:
// a client that never drains must be evicted rather than stall the publisher.
func TestSlowClientDropped(t *testing.T) {
	hub := NewHub(testLogger())

	slow := newFakeConn()
	slow.block = make(chan struct{})
	defer close(slow.block)
	defer hub.Subscribe("sub:1", slow)()

	// Overflow the buffer. Publish must return promptly every time even though
	// the client's writer is parked.
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < sendBuffer*2; i++ {
			hub.Publish("sub:1", map[string]any{"seq": i})
		}
	}()

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Publish blocked on a stalled client")
	}

	if n := hub.SubscriberCount("sub:1"); n != 0 {
		t.Errorf("SubscriberCount = %d, want 0 (slow client should be dropped)", n)
	}
	slow.mu.Lock()
	closed := slow.closed
	slow.mu.Unlock()
	if !closed {
		t.Error("expected evicted slow client connection to be closed immediately")
	}
}

// TestFastClientUnaffectedBySlowPeer checks that evicting a stalled client
// does not cost a healthy subscriber on the same topic its messages.
func TestFastClientUnaffectedBySlowPeer(t *testing.T) {
	hub := NewHub(testLogger())

	slow := newFakeConn()
	slow.block = make(chan struct{})
	defer close(slow.block)

	fast := newFakeConn()
	defer hub.Subscribe("sub:1", slow)()
	defer hub.Subscribe("sub:1", fast)()

	// Publish slowly enough that the healthy client's writer keeps up, but
	// long enough to overflow the parked one.
	for i := 0; i < sendBuffer+10; i++ {
		hub.Publish("sub:1", map[string]any{"seq": i})
		time.Sleep(time.Millisecond)
	}

	if n := hub.SubscriberCount("sub:1"); n != 1 {
		t.Errorf("SubscriberCount = %d, want 1 (only the slow client dropped)", n)
	}
	if len(fast.received()) == 0 {
		t.Error("fast client received nothing")
	}
}

// TestConcurrentPublishAndSubscribe exercises the hub under -race.
func TestConcurrentPublishAndSubscribe(t *testing.T) {
	hub := NewHub(testLogger())

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			conn := newFakeConn()
			unsub := hub.Subscribe(TopicSubmission(n%3), conn)
			for j := 0; j < 20; j++ {
				hub.Publish(TopicSubmission(j%3), map[string]any{"n": n, "j": j})
			}
			unsub()
		}(i)
	}
	wg.Wait()

	for i := 0; i < 3; i++ {
		if n := hub.SubscriberCount(TopicSubmission(i)); n != 0 {
			t.Errorf("topic %d still has %d subscribers", i, n)
		}
	}
}

func TestTopicNames(t *testing.T) {
	if got := TopicSubmission(7); got != "sub:7" {
		t.Errorf("TopicSubmission(7) = %q, want sub:7", got)
	}
	if got := TopicContest(3); got != "contest:3" {
		t.Errorf("TopicContest(3) = %q, want contest:3", got)
	}
}
