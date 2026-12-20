package cache

import (
	"context"
	"encoding/json"
	"time"

	"github.com/redis/go-redis/v9"
)

// Store is the subset of Redis the application actually needs. Handlers and
// services depend on this rather than *Redis so a test can supply a fake, and
// so a nil store degrades to "no caching" instead of panicking.
type Store interface {
	Get(ctx context.Context, k string) (string, error)
	Set(ctx context.Context, k, v string, ttl time.Duration) error
	Del(ctx context.Context, k string) error
	// SlidingWindow counts events in the trailing window and reports whether
	// this one is allowed.
	SlidingWindow(ctx context.Context, k string, limit int64, window time.Duration) (allowed bool, count int64, err error)
	// DelByPrefix removes every key under a prefix. Uses SCAN, never KEYS.
	DelByPrefix(ctx context.Context, prefix string) error
}

// Compile-time check that the real client satisfies the interface.
var _ Store = (*Redis)(nil)

// slidingWindowScript keeps a sorted set of event timestamps per key.
//
// It replaces a SQL `COUNT(*) WHERE date > now() - interval`, so it has to be a
// true sliding window — a fixed-window INCR would let a user submit 2x the
// limit across a window boundary. Running it as one script makes the
// trim/count/insert sequence atomic, which matters under concurrent submits
// from the same account.
//
// KEYS[1] = key, ARGV[1] = now (unix micros), ARGV[2] = window (micros),
// ARGV[3] = limit, ARGV[4] = ttl seconds
// Returns {allowed, count}.
var slidingWindowScript = redis.NewScript(`
local now    = tonumber(ARGV[1])
local window = tonumber(ARGV[2])
local limit  = tonumber(ARGV[3])
local ttl    = tonumber(ARGV[4])

redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', now - window)
local count = redis.call('ZCARD', KEYS[1])
if count >= limit then
  return {0, count}
end
redis.call('ZADD', KEYS[1], now, now)
redis.call('EXPIRE', KEYS[1], ttl)
return {1, count + 1}
`)

func (r *Redis) SlidingWindow(ctx context.Context, k string, limit int64, window time.Duration) (bool, int64, error) {
	now := time.Now().UnixMicro()
	// One extra second of TTL so a key cannot expire mid-window.
	ttl := int64(window.Seconds()) + 1

	res, err := slidingWindowScript.Run(ctx, r.client,
		[]string{key(k)}, now, window.Microseconds(), limit, ttl).Result()
	if err != nil {
		return false, 0, err
	}

	vals, ok := res.([]any)
	if !ok || len(vals) != 2 {
		return false, 0, nil
	}
	allowed, _ := vals[0].(int64)
	count, _ := vals[1].(int64)
	return allowed == 1, count, nil
}

func (r *Redis) DelByPrefix(ctx context.Context, prefix string) error {
	pattern := key(prefix) + "*"
	var cursor uint64
	for {
		keys, next, err := r.client.Scan(ctx, cursor, pattern, 256).Result()
		if err != nil {
			return err
		}
		if len(keys) > 0 {
			// Keys from SCAN are already prefixed, so delete them directly.
			if err := r.client.Del(ctx, keys...).Err(); err != nil {
				return err
			}
		}
		if next == 0 {
			return nil
		}
		cursor = next
	}
}

// GetJSON reads and decodes a cached value. A miss, a decode failure, or a
// dead Redis all report false so the caller falls through to its source of
// truth — caching must never turn into an outage.
func GetJSON[T any](ctx context.Context, s Store, k string) (T, bool) {
	var zero T
	if s == nil {
		return zero, false
	}
	raw, err := s.Get(ctx, k)
	if err != nil || raw == "" {
		return zero, false
	}
	var out T
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return zero, false
	}
	return out, true
}

// SetJSON caches a value, ignoring failures for the same reason as GetJSON.
func SetJSON(ctx context.Context, s Store, k string, v any, ttl time.Duration) {
	if s == nil {
		return
	}
	payload, err := json.Marshal(v)
	if err != nil {
		return
	}
	_ = s.Set(ctx, k, string(payload), ttl)
}

// Invalidate drops a key, ignoring failures.
func Invalidate(ctx context.Context, s Store, k string) {
	if s == nil {
		return
	}
	_ = s.Del(ctx, k)
}

// InvalidatePrefix drops a whole namespace, ignoring failures.
func InvalidatePrefix(ctx context.Context, s Store, prefix string) {
	if s == nil {
		return
	}
	_ = s.DelByPrefix(ctx, prefix)
}
