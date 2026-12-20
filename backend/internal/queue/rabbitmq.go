package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
)

const (
	defaultPrefetch         = 64
	defaultResubscribeDelay = 250 * time.Millisecond
)

// Queue names
const (
	SubmissionQueue   = "submission_tasks"
	RejudgeQueue      = "rejudge_tasks"
	NotificationQueue = "notification_tasks"
)

// Task types
type SubmissionTask struct {
	SubmissionID int    `json:"submission_id"`
	ProblemCode  string `json:"problem_code"`
	LanguageKey  string `json:"language_key"`
	Source       string `json:"source"`
	JudgeID      string `json:"judge_id,omitempty"` // specific judge, empty = any
	Priority     int    `json:"priority"`           // 0 = normal, 1-3 = rejudge priorities
	IsRejudge    bool   `json:"is_rejudge"`
}

type RejudgeTask struct {
	SubmissionID int `json:"submission_id"`
	Priority     int `json:"priority"`
}

type NotificationTask struct {
	OwnerID  int    `json:"owner_id"`
	AuthorID int    `json:"author_id"`
	Category string `json:"category"`
	HTMLLink string `json:"html_link"`
	Body     string `json:"body"`
}

type amqpChannel interface {
	Qos(prefetchCount, prefetchSize int, global bool) error
	QueueDeclare(name string, durable, autoDelete, exclusive, noWait bool, args amqp.Table) (amqp.Queue, error)
	PublishWithContext(ctx context.Context, exchange, key string, mandatory, immediate bool, msg amqp.Publishing) error
	Consume(queue, consumer string, autoAck, exclusive, noLocal, noWait bool, args amqp.Table) (<-chan amqp.Delivery, error)
	NotifyClose(c chan *amqp.Error) chan *amqp.Error
	IsClosed() bool
	Close() error
}

type amqpConn interface {
	Channel() (amqpChannel, error)
	NotifyClose(c chan *amqp.Error) chan *amqp.Error
	IsClosed() bool
	Close() error
}

type amqpDialer func(uri string) (amqpConn, error)

type realAmqpConn struct {
	conn *amqp.Connection
}

func (r *realAmqpConn) Channel() (amqpChannel, error) {
	return r.conn.Channel()
}

func (r *realAmqpConn) NotifyClose(c chan *amqp.Error) chan *amqp.Error {
	return r.conn.NotifyClose(c)
}

func (r *realAmqpConn) IsClosed() bool {
	return r.conn.IsClosed()
}

func (r *realAmqpConn) Close() error {
	return r.conn.Close()
}

func defaultAMQPDialer(uri string) (amqpConn, error) {
	conn, err := amqp.Dial(uri)
	if err != nil {
		return nil, err
	}
	return &realAmqpConn{conn: conn}, nil
}

var declaredQueues = []string{
	SubmissionQueue,
	RejudgeQueue,
	NotificationQueue,
	PolygonQueue,
	PlagiarismQueueName,
}

// RabbitMQ manages the connection to RabbitMQ with auto-reconnect
type RabbitMQ struct {
	uri    string
	logger *slog.Logger
	dial   amqpDialer

	conn    amqpConn
	channel amqpChannel
	mu      sync.RWMutex
	// recoverMu serializes reconnect and channel-reopen operations (always
	// acquired before mu; network I/O runs outside mu).
	recoverMu sync.Mutex

	// Reconnect settings
	reconnectDelay    time.Duration
	maxReconnectDelay time.Duration
	resubscribeDelay  time.Duration

	// Lifecycle
	done          chan struct{}
	closed        bool
	consumerAlive atomic.Bool
}

func NewRabbitMQ(uri string, logger *slog.Logger) (*RabbitMQ, error) {
	return newRabbitMQWithDialer(uri, logger, defaultAMQPDialer, 1*time.Second, 30*time.Second, defaultResubscribeDelay)
}

func newRabbitMQWithDialer(uri string, logger *slog.Logger, dial amqpDialer, reconnectDelay, maxReconnectDelay, resubscribeDelay time.Duration) (*RabbitMQ, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if dial == nil {
		dial = defaultAMQPDialer
	}
	if reconnectDelay <= 0 {
		reconnectDelay = 1 * time.Second
	}
	if maxReconnectDelay < reconnectDelay {
		maxReconnectDelay = reconnectDelay
	}
	if resubscribeDelay <= 0 {
		resubscribeDelay = defaultResubscribeDelay
	}

	rmq := &RabbitMQ{
		uri:               uri,
		logger:            logger,
		dial:              dial,
		reconnectDelay:    reconnectDelay,
		maxReconnectDelay: maxReconnectDelay,
		resubscribeDelay:  resubscribeDelay,
		done:              make(chan struct{}),
	}

	if err := rmq.connect(); err != nil {
		return nil, fmt.Errorf("initial RabbitMQ connection failed: %w", err)
	}

	// Start reconnection watcher
	go rmq.watchConnection()

	return rmq, nil
}

func setupChannel(conn amqpConn) (amqpChannel, error) {
	ch, err := conn.Channel()
	if err != nil {
		return nil, fmt.Errorf("failed to open channel: %w", err)
	}

	// Bound in-flight unacked deliveries so an idle-judge backlog stays in RabbitMQ.
	if err := ch.Qos(defaultPrefetch, 0, false); err != nil {
		_ = ch.Close()
		return nil, fmt.Errorf("failed to set channel QoS: %w", err)
	}

	for _, queueName := range declaredQueues {
		if _, err = ch.QueueDeclare(
			queueName,
			true,  // durable
			false, // delete when unused
			false, // exclusive
			false, // no-wait
			nil,
		); err != nil {
			_ = ch.Close()
			return nil, fmt.Errorf("failed to declare queue %s: %w", queueName, err)
		}
	}

	return ch, nil
}

func (q *RabbitMQ) connect() error {
	q.recoverMu.Lock()
	defer q.recoverMu.Unlock()
	return q.connectLocked()
}

func (q *RabbitMQ) connectLocked() error {
	q.mu.RLock()
	closed := q.closed
	dial := q.dial
	q.mu.RUnlock()
	if closed {
		return fmt.Errorf("RabbitMQ client is closed")
	}
	if dial == nil {
		dial = defaultAMQPDialer
	}

	conn, err := dial(q.uri)
	if err != nil {
		return fmt.Errorf("failed to connect to RabbitMQ: %w", err)
	}

	ch, err := setupChannel(conn)
	if err != nil {
		_ = conn.Close()
		return err
	}

	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		_ = ch.Close()
		_ = conn.Close()
		return fmt.Errorf("RabbitMQ client is closed")
	}
	oldCh := q.channel
	oldConn := q.conn
	q.conn = conn
	q.channel = ch
	q.mu.Unlock()

	if oldCh != nil && oldCh != ch && !oldCh.IsClosed() {
		_ = oldCh.Close()
	}
	if oldConn != nil && oldConn != conn && !oldConn.IsClosed() {
		_ = oldConn.Close()
	}

	q.logger.Info("RabbitMQ connected successfully")
	return nil
}

func (q *RabbitMQ) watchConnection() {
	var watchedConn amqpConn
	var connClose <-chan *amqp.Error
	var watchedCh amqpChannel
	var chClose <-chan *amqp.Error

	for {
		select {
		case <-q.done:
			return
		default:
		}

		q.mu.RLock()
		conn := q.conn
		ch := q.channel
		closed := q.closed
		q.mu.RUnlock()

		if closed {
			return
		}

		if conn == nil || conn.IsClosed() {
			watchedConn = nil
			connClose = nil
			watchedCh = nil
			chClose = nil
			q.reconnect()
			continue
		}

		if ch == nil || ch.IsClosed() {
			watchedCh = nil
			chClose = nil
			q.reopenChannel()
			continue
		}

		if conn != watchedConn {
			watchedConn = conn
			connClose = conn.NotifyClose(make(chan *amqp.Error, 1))
		}
		if ch != watchedCh {
			watchedCh = ch
			chClose = ch.NotifyClose(make(chan *amqp.Error, 1))
		}

		select {
		case err, ok := <-connClose:
			if err != nil {
				q.logger.Warn("RabbitMQ connection lost", "error", err)
			} else if ok {
				q.logger.Warn("RabbitMQ connection closed")
			} else {
				q.logger.Warn("RabbitMQ connection notify channel closed")
			}
			watchedConn = nil
			connClose = nil
			watchedCh = nil
			chClose = nil
			q.reconnect()
		case err, ok := <-chClose:
			if err != nil {
				q.logger.Warn("RabbitMQ channel lost", "error", err)
			} else if ok {
				q.logger.Warn("RabbitMQ channel closed")
			} else {
				q.logger.Warn("RabbitMQ channel notify channel closed")
			}
			watchedCh = nil
			chClose = nil
			q.reopenChannel()
		case <-q.done:
			return
		}
	}
}

func (q *RabbitMQ) reconnect() {
	q.recoverMu.Lock()
	defer q.recoverMu.Unlock()
	q.reconnectLocked()
}

func (q *RabbitMQ) reconnectLocked() {
	delay := q.reconnectDelay
	if delay <= 0 {
		delay = 1 * time.Second
	}
	maxDelay := q.maxReconnectDelay
	if maxDelay < delay {
		maxDelay = delay
	}

	for {
		select {
		case <-q.done:
			return
		default:
		}

		q.mu.RLock()
		healthy := !q.closed && q.conn != nil && !q.conn.IsClosed() && q.channel != nil && !q.channel.IsClosed()
		q.mu.RUnlock()
		if healthy {
			return
		}

		q.logger.Info("Attempting RabbitMQ reconnect", "delay", delay)
		timer := time.NewTimer(delay)
		select {
		case <-q.done:
			timer.Stop()
			return
		case <-timer.C:
		}

		if err := q.connectLocked(); err != nil {
			q.logger.Error("RabbitMQ reconnect failed", "error", err)
			delay *= 2
			if delay > maxDelay {
				delay = maxDelay
			}
			continue
		}

		q.logger.Info("RabbitMQ reconnected successfully")
		return
	}
}

func (q *RabbitMQ) reopenChannel() {
	q.recoverMu.Lock()
	defer q.recoverMu.Unlock()

	delay := q.reconnectDelay
	if delay <= 0 {
		delay = 1 * time.Second
	}
	maxDelay := q.maxReconnectDelay
	if maxDelay < delay {
		maxDelay = delay
	}

	firstAttempt := true
	for {
		select {
		case <-q.done:
			return
		default:
		}

		q.mu.RLock()
		closed := q.closed
		conn := q.conn
		ch := q.channel
		q.mu.RUnlock()

		if closed {
			return
		}
		if conn == nil || conn.IsClosed() {
			q.reconnectLocked()
			return
		}
		if ch != nil && !ch.IsClosed() {
			return
		}

		if !firstAttempt {
			timer := time.NewTimer(delay)
			select {
			case <-q.done:
				timer.Stop()
				return
			case <-timer.C:
			}
			delay *= 2
			if delay > maxDelay {
				delay = maxDelay
			}
			if conn.IsClosed() {
				q.reconnectLocked()
				return
			}
		}
		firstAttempt = false

		newCh, err := setupChannel(conn)
		if err != nil {
			q.logger.Error("RabbitMQ channel reopen failed", "error", err)
			if conn.IsClosed() {
				q.reconnectLocked()
				return
			}
			continue
		}

		q.mu.Lock()
		if q.closed {
			q.mu.Unlock()
			_ = newCh.Close()
			return
		}
		if q.conn != conn || conn.IsClosed() {
			q.mu.Unlock()
			_ = newCh.Close()
			continue
		}
		oldCh := q.channel
		q.channel = newCh
		q.mu.Unlock()

		if oldCh != nil && oldCh != newCh && !oldCh.IsClosed() {
			_ = oldCh.Close()
		}
		q.logger.Info("RabbitMQ channel reopened successfully")
		return
	}
}

func (q *RabbitMQ) ensureChannel() error {
	q.recoverMu.Lock()
	defer q.recoverMu.Unlock()

	q.mu.RLock()
	closed := q.closed
	conn := q.conn
	ch := q.channel
	q.mu.RUnlock()

	if closed {
		return fmt.Errorf("RabbitMQ client is closed")
	}
	if conn != nil && !conn.IsClosed() && ch != nil && !ch.IsClosed() {
		return nil
	}
	if conn == nil || conn.IsClosed() {
		return q.connectLocked()
	}

	newCh, err := setupChannel(conn)
	if err != nil {
		return err
	}

	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		_ = newCh.Close()
		return fmt.Errorf("RabbitMQ client is closed")
	}
	if q.conn != conn || conn.IsClosed() {
		q.mu.Unlock()
		_ = newCh.Close()
		return fmt.Errorf("RabbitMQ connection closed during channel recovery")
	}
	oldCh := q.channel
	q.channel = newCh
	q.mu.Unlock()

	if oldCh != nil && oldCh != newCh && !oldCh.IsClosed() {
		_ = oldCh.Close()
	}
	q.logger.Info("RabbitMQ channel reopened successfully")
	return nil
}

func (q *RabbitMQ) getOpenChannel() (amqpChannel, error) {
	q.mu.RLock()
	closed := q.closed
	conn := q.conn
	ch := q.channel
	q.mu.RUnlock()

	if closed {
		return nil, fmt.Errorf("RabbitMQ client is closed")
	}
	if conn != nil && !conn.IsClosed() && ch != nil && !ch.IsClosed() {
		return ch, nil
	}
	if err := q.ensureChannel(); err != nil {
		return nil, err
	}
	q.mu.RLock()
	ch = q.channel
	q.mu.RUnlock()
	if ch == nil || ch.IsClosed() {
		return nil, fmt.Errorf("RabbitMQ channel is not available")
	}
	return ch, nil
}

// Publish publishes a message to the specified queue
func (q *RabbitMQ) Publish(ctx context.Context, queueName string, body interface{}) error {
	data, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("failed to marshal message: %w", err)
	}

	ch, err := q.getOpenChannel()
	if err != nil {
		return err
	}

	pubMsg := amqp.Publishing{
		ContentType:  "application/json",
		DeliveryMode: amqp.Persistent,
		Body:         data,
	}

	err = ch.PublishWithContext(ctx,
		"",        // default exchange
		queueName, // routing key = queue name
		false,     // mandatory
		false,     // immediate
		pubMsg,
	)
	if err != nil && (ch.IsClosed() || errors.Is(err, amqp.ErrClosed)) {
		if recErr := q.ensureChannel(); recErr == nil {
			q.mu.RLock()
			retryCh := q.channel
			q.mu.RUnlock()
			if retryCh != nil && !retryCh.IsClosed() {
				err = retryCh.PublishWithContext(ctx, "", queueName, false, false, pubMsg)
			}
		}
	}
	if err != nil {
		return fmt.Errorf("failed to publish to %s: %w", queueName, err)
	}

	q.logger.Debug("Published message", "queue", queueName)
	return nil
}

// PublishSubmission publishes a submission task
func (q *RabbitMQ) PublishSubmission(ctx context.Context, task SubmissionTask) error {
	q.logger.Info("Publishing submission task", "submission_id", task.SubmissionID, "problem", task.ProblemCode)
	return q.Publish(ctx, SubmissionQueue, task)
}

// PublishRejudge publishes a rejudge task
func (q *RabbitMQ) PublishRejudge(ctx context.Context, task RejudgeTask) error {
	q.logger.Info("Publishing rejudge task", "submission_id", task.SubmissionID)
	return q.Publish(ctx, RejudgeQueue, task)
}

// PublishNotification publishes a notification task
func (q *RabbitMQ) PublishNotification(ctx context.Context, task NotificationTask) error {
	return q.Publish(ctx, NotificationQueue, task)
}

// Consume returns a channel of deliveries for the specified queue
func (q *RabbitMQ) Consume(queueName string, consumerTag string) (<-chan amqp.Delivery, error) {
	ch, err := q.getOpenChannel()
	if err != nil {
		return nil, err
	}

	msgs, err := ch.Consume(
		queueName,
		consumerTag,
		false, // auto-ack = false, manual ack
		false, // exclusive
		false, // no-local
		false, // no-wait
		nil,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to consume from %s: %w", queueName, err)
	}

	return msgs, nil
}

// ConsumeSubmissions is a convenience method for consuming submission tasks
func (q *RabbitMQ) ConsumeSubmissions() (<-chan amqp.Delivery, error) {
	return q.Consume(SubmissionQueue, "bridge-consumer")
}

// ConsumePersistent opens a consumer and transparently re-subscribes across
// RabbitMQ channel or connection drops until ctx is cancelled or Close is called.
func (q *RabbitMQ) ConsumePersistent(ctx context.Context, queueName, consumerTag string, trackHealth bool) (<-chan amqp.Delivery, error) {
	msgs, err := q.Consume(queueName, consumerTag)
	if err != nil {
		return nil, err
	}

	out := make(chan amqp.Delivery)
	if trackHealth {
		q.consumerAlive.Store(true)
	}

	go func() {
		defer close(out)
		if trackHealth {
			defer q.consumerAlive.Store(false)
		}

		cur := msgs
		for {
			if cur != nil {
				for {
					select {
					case <-ctx.Done():
						return
					case <-q.done:
						return
					case d, ok := <-cur:
						if !ok {
							cur = nil
							if trackHealth {
								q.consumerAlive.Store(false)
							}
							q.logger.Warn("RabbitMQ consumer stream closed, waiting to resubscribe", "queue", queueName)
							goto resubscribe
						}
						select {
						case out <- d:
						case <-ctx.Done():
							return
						case <-q.done:
							return
						}
					}
				}
			}

		resubscribe:
			delay := q.resubscribeDelay
			if delay <= 0 {
				delay = defaultResubscribeDelay
			}
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-q.done:
				timer.Stop()
				return
			case <-timer.C:
			}

			if !q.IsHealthy() {
				continue
			}
			next, err := q.Consume(queueName, consumerTag)
			if err != nil {
				q.logger.Warn("RabbitMQ resubscribe failed", "queue", queueName, "error", err)
				continue
			}
			cur = next
			if trackHealth {
				q.consumerAlive.Store(true)
			}
			q.logger.Info("RabbitMQ consumer resubscribed", "queue", queueName)
		}
	}()

	return out, nil
}

// ConsumeSubmissionsPersistent returns a reconnect-resilient submission delivery stream.
func (q *RabbitMQ) ConsumeSubmissionsPersistent(ctx context.Context) (<-chan amqp.Delivery, error) {
	return q.ConsumePersistent(ctx, SubmissionQueue, "bridge-consumer", true)
}

// ConsumeRejudgePersistent returns a reconnect-resilient rejudge delivery stream.
func (q *RabbitMQ) ConsumeRejudgePersistent(ctx context.Context) (<-chan amqp.Delivery, error) {
	return q.ConsumePersistent(ctx, RejudgeQueue, "rejudge-consumer", false)
}

// IsConsumerHealthy reports whether the persistent submission consumer is active.
func (q *RabbitMQ) IsConsumerHealthy() bool {
	return q.consumerAlive.Load()
}

// IsHealthy checks if the RabbitMQ connection is healthy
func (q *RabbitMQ) IsHealthy() bool {
	q.mu.RLock()
	defer q.mu.RUnlock()
	return !q.closed && q.conn != nil && !q.conn.IsClosed() && q.channel != nil && !q.channel.IsClosed()
}

// Close gracefully closes the RabbitMQ connection
func (q *RabbitMQ) Close() {
	q.mu.Lock()
	defer q.mu.Unlock()

	if q.closed {
		return
	}
	q.closed = true
	close(q.done)

	if q.channel != nil {
		q.channel.Close()
	}
	if q.conn != nil {
		q.conn.Close()
	}
	q.logger.Info("RabbitMQ connection closed")
}
