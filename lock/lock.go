package lock

import "context"

// DistributedLock 分布式锁接口
type DistributedLock interface {
	TryLock(ctx context.Context) (bool, error)
	Unlock(ctx context.Context) error
}

// NodeRegistry 节点注册接口，用于半数以上在线检查
type NodeRegistry interface {
	RegisterNode(ctx context.Context, nodeID string) error
	GetOnlineNodes(ctx context.Context) ([]string, error)
}
