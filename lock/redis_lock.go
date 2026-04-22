package lock

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

type RedisLock struct {
	client    *redis.Client
	keyPrefix string
	lockKey   string
	timeout   time.Duration
}

type RedisConfig struct {
	Addr          string
	Password      string
	DB            int
	LockKey       string
	LockTimeout   time.Duration
	NodeKeyPrefix string
}

func NewRedisLock(cfg RedisConfig) (*RedisLock, error) {
	client := redis.NewClient(&redis.Options{
		Addr:     cfg.Addr,
		Password: cfg.Password,
		DB:       cfg.DB,
	})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	if err := client.Ping(ctx).Err(); err != nil {
		return nil, fmt.Errorf("Redis 连接失败: %w", err)
	}

	return &RedisLock{
		client:    client,
		keyPrefix: cfg.NodeKeyPrefix,
		lockKey:   cfg.LockKey,
		timeout:   cfg.LockTimeout,
	}, nil
}

// TryLock 尝试获取分布式锁
func (r *RedisLock) TryLock(ctx context.Context) (bool, error) {
	ok, err := r.client.SetNX(ctx, r.lockKey, "locked", r.timeout).Result()
	if err != nil {
		return false, err
	}
	return ok, nil
}

// Unlock 释放锁
func (r *RedisLock) Unlock(ctx context.Context) error {
	return r.client.Del(ctx, r.lockKey).Err()
}

// RegisterNode 向 Redis 写入当前节点的在线状态，带 TTL
func (r *RedisLock) RegisterNode(ctx context.Context, nodeID string) error {
	key := r.nodeKey(nodeID)
	return r.client.Set(ctx, key, time.Now().Unix(), r.timeout).Err()
}

// GetOnlineNodes 获取所有在线的节点 ID 列表
func (r *RedisLock) GetOnlineNodes(ctx context.Context) ([]string, error) {
	pattern := r.nodeKey("*")
	keys, err := r.client.Keys(ctx, pattern).Result()
	if err != nil {
		return nil, err
	}
	nodeIDs := make([]string, 0, len(keys))
	prefix := r.nodeKey("")
	for _, k := range keys {
		nodeIDs = append(nodeIDs, strings.TrimPrefix(k, prefix))
	}
	return nodeIDs, nil
}

// HeartbeatLoop 后台心跳协程，定期注册并报告健康状态
func (r *RedisLock) HeartbeatLoop(ctx context.Context, nodeID string, interval time.Duration, healthCh chan<- bool) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			err := r.RegisterNode(ctx, nodeID)
			healthy := (err == nil)
			select {
			case healthCh <- healthy:
			default:
			}
		}
	}
}

func (r *RedisLock) nodeKey(nodeID string) string {
	return r.keyPrefix + nodeID
}
