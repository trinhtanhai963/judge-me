package handlers

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/contrib/websocket"

	"vnoj-refresh/internal/cache"
)

const wsWriteDeadline = 5 * time.Second

// sendBuffer is how many messages may queue for one client before it is
// considered too slow and dropped. A stalled browser must never block grading.
const sendBuffer = 64

// Topic names. Clients subscribe to one topic per connection.
func TopicSubmission(id int) string    { return fmt.Sprintf("sub:%d", id) }
func TopicContest(id int) string       { return fmt.Sprintf("contest:%d", id) }
func TopicPolygonTask(id int64) string { return fmt.Sprintf("polygon:%d", id) }

const TopicAllSubmissions = "submissions"

// wsConn is the slice of *websocket.Conn the hub actually uses. It exists so
// the fan-out and slow-client logic can be exercised without a real socket.
type wsConn interface {
	WriteMessage(messageType int, data []byte) error
	Close() error
}

// client owns the only goroutine that writes to its socket, so writes are
// serialized without a per-connection mutex.
type client struct {
	conn     wsConn
	send     chan []byte
	closeOne sync.Once
	done     chan struct{}
}

func newClient(conn wsConn) *client {
	return &client{
		conn: conn,
		send: make(chan []byte, sendBuffer),
		done: make(chan struct{}),
	}
}

// close stops the writer goroutine and closes the underlying connection so any
// blocked read or write returns promptly. Safe to call more than once.
func (c *client) close() {
	c.closeOne.Do(func() {
		close(c.done)
		_ = c.conn.Close()
	})
}

func (c *client) writeLoop(logger *slog.Logger) {
	defer c.conn.Close()
	deadliner, hasDeadline := c.conn.(interface{ SetWriteDeadline(time.Time) error })
	for {
		select {
		case <-c.done:
			return
		case msg := <-c.send:
			if hasDeadline {
				_ = deadliner.SetWriteDeadline(time.Now().Add(wsWriteDeadline))
			}
			if err := c.conn.WriteMessage(websocket.TextMessage, msg); err != nil {
				logger.Debug("WebSocket write failed, closing client", "error", err)
				return
			}
		}
	}
}

const redisWSPrefix = "vnoj:ws:channel:"

type Hub struct {
	mu     sync.RWMutex
	topics map[string]map[wsConn]*client
	logger *slog.Logger
	redis  *cache.Redis
	cancel context.CancelFunc
}

func NewHub(logger *slog.Logger) *Hub {
	return &Hub{
		topics: make(map[string]map[wsConn]*client),
		logger: logger,
	}
}

// EnableRedisPubSub connects the hub to Redis Pub/Sub for multi-instance scaling.
func (h *Hub) EnableRedisPubSub(r *cache.Redis) {
	if r == nil {
		return
	}
	h.redis = r
	ctx, cancel := context.WithCancel(context.Background())
	h.cancel = cancel

	go h.listenRedisPubSub(ctx)
}

func (h *Hub) listenRedisPubSub(ctx context.Context) {
	pubsub := h.redis.Client().PSubscribe(ctx, redisWSPrefix+"*")
	defer pubsub.Close()

	ch := pubsub.Channel()
	for {
		select {
		case <-ctx.Done():
			return
		case msg, ok := <-ch:
			if !ok {
				return
			}
			topic := strings.TrimPrefix(msg.Channel, redisWSPrefix)
			h.publishLocal(topic, []byte(msg.Payload))
		}
	}
}

// Subscribe registers conn under topic and starts its writer goroutine.
// It blocks until the caller invokes the returned unsubscribe function.
func (h *Hub) Subscribe(topic string, conn wsConn) func() {
	cl := newClient(conn)

	h.mu.Lock()
	if h.topics[topic] == nil {
		h.topics[topic] = make(map[wsConn]*client)
	}
	h.topics[topic][conn] = cl
	h.mu.Unlock()

	go cl.writeLoop(h.logger)
	h.logger.Debug("Client subscribed", "topic", topic)

	return func() { h.unsubscribe(topic, conn) }
}

func (h *Hub) unsubscribe(topic string, conn wsConn) {
	h.mu.Lock()
	cl, ok := h.topics[topic][conn]
	if ok {
		delete(h.topics[topic], conn)
		if len(h.topics[topic]) == 0 {
			delete(h.topics, topic)
		}
	}
	h.mu.Unlock()

	if ok {
		cl.close()
		h.logger.Debug("Client unsubscribed", "topic", topic)
	}
}

// Publish fans a payload out to every subscriber of a topic.
func (h *Hub) Publish(topic string, payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		h.logger.Error("Failed to marshal broadcast payload", "topic", topic, "error", err)
		return
	}

	if h.redis != nil {
		ctx, cancel := context.WithTimeout(context.Background(), wsWriteDeadline)
		err := h.redis.Client().Publish(ctx, redisWSPrefix+topic, data).Err()
		cancel()
		if err != nil {
			h.logger.Warn("Redis WS publish failed, falling back to local fan-out", "topic", topic, "error", err)
			h.publishLocal(topic, data)
		}
	} else {
		h.publishLocal(topic, data)
	}
}

func (h *Hub) publishLocal(topic string, data []byte) {
	h.mu.RLock()
	targets := make([]*client, 0, len(h.topics[topic]))
	for _, cl := range h.topics[topic] {
		targets = append(targets, cl)
	}
	h.mu.RUnlock()

	var slow []wsConn
	for _, cl := range targets {
		select {
		case cl.send <- data:
		default:
			slow = append(slow, cl.conn)
		}
	}

	for _, conn := range slow {
		h.logger.Warn("Dropping slow websocket client", "topic", topic)
		h.unsubscribe(topic, conn)
	}
}

// BroadcastJudgeUpdate satisfies bridge.Broadcaster: it pushes a submission
// event to that submission's subscribers and to the global stream.
func (h *Hub) BroadcastJudgeUpdate(submissionID int, payload any) {
	h.Publish(TopicSubmission(submissionID), payload)
	h.Publish(TopicAllSubmissions, payload)
}

// BroadcastContestUpdate notifies a contest's scoreboard watchers.
func (h *Hub) BroadcastContestUpdate(contestID int, payload any) {
	h.Publish(TopicContest(contestID), payload)
}

// BroadcastPolygonProgress notifies authorized watchers of a Polygon import/update job.
func (h *Hub) BroadcastPolygonProgress(taskID int64, payload any) {
	h.Publish(TopicPolygonTask(taskID), payload)
}

// ServeTopic subscribes conn to topic and blocks until the client
// disconnects, then cleans up. Intended as the body of a websocket handler.
func (h *Hub) ServeTopic(topic string, conn *websocket.Conn) {
	unsubscribe := h.Subscribe(topic, conn)
	defer unsubscribe()

	// The client is a pure listener; reading only detects disconnection.
	for {
		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
	}
}

// SubscriberCount reports subscribers on a topic (used by tests and metrics).
func (h *Hub) SubscriberCount(topic string) int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.topics[topic])
}
