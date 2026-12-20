package cache

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"

	"vnoj-refresh/pkg/config"
)

// KeyPrefix namespaces every key this app writes.
const KeyPrefix = "vnoj:"

type Redis struct {
	client *redis.Client
}

func NewRedis(cfg config.RedisConfig) (*Redis, error) {
	client := redis.NewClient(&redis.Options{
		Addr:     cfg.Addr(),
		Password: cfg.Password,
		DB:       cfg.DB,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Ping(ctx).Err(); err != nil {
		return nil, err
	}
	return &Redis{client: client}, nil
}

func (r *Redis) Close() error { return r.client.Close() }

func (r *Redis) Client() *redis.Client { return r.client }

func (r *Redis) Ping(ctx context.Context) error { return r.client.Ping(ctx).Err() }

func key(k string) string { return KeyPrefix + k }

func (r *Redis) Get(ctx context.Context, k string) (string, error) {
	return r.client.Get(ctx, key(k)).Result()
}

func (r *Redis) Set(ctx context.Context, k, v string, ttl time.Duration) error {
	return r.client.Set(ctx, key(k), v, ttl).Err()
}

func (r *Redis) Del(ctx context.Context, k string) error {
	return r.client.Del(ctx, key(k)).Err()
}

func (r *Redis) Expire(ctx context.Context, k string, ttl time.Duration) error {
	return r.client.Expire(ctx, key(k), ttl).Err()
}

// IsNil reports whether err is redis' "key not found" sentinel.
func IsNil(err error) bool { return err == redis.Nil }
