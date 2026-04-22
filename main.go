package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"mem-guard/config"
	"mem-guard/exporter"
	"mem-guard/lock"
	"mem-guard/logger"
	"mem-guard/monitor"

	"go.uber.org/zap"
)

func main() {
	// 加载配置
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("加载配置失败: %v", err)
	}

	// 初始化日志
	logCfg := logger.LogConfig{
		Level:      cfg.Log.Level,
		OutputDir:  cfg.Log.OutputDir,
		MaxSizeMB:  cfg.Log.MaxSizeMB,
		MaxBackups: cfg.Log.MaxBackups,
		MaxAgeDays: cfg.Log.MaxAgeDays,
	}
	zapLogger, err := logger.New(logCfg)
	if err != nil {
		log.Fatalf("初始化日志模块失败: %v", err)
	}
	defer zapLogger.Sync()

	zapLogger.Info("Memory Guard 正在启动...",
		zap.String("配置文件", config.GetConfigFileUsed()),
	)

	// 获取节点标识（主机名）
	hostname, _ := os.Hostname()
	nodeID := hostname

	// 初始化 Redis 锁（同时作为节点注册器）
	var distLock lock.DistributedLock
	var registry lock.NodeRegistry
	if cfg.Lock.Type == "redis" {
		redisLock, err := lock.NewRedisLock(lock.RedisConfig{
			Addr:          cfg.Lock.Redis.Addr,
			Password:      cfg.Lock.Redis.Password,
			DB:            cfg.Lock.Redis.DB,
			LockKey:       cfg.Lock.Redis.Key,
			LockTimeout:   time.Duration(cfg.Lock.Redis.TimeoutSeconds) * time.Second,
			NodeKeyPrefix: cfg.NodeRegistry.KeyPrefix,
		})
		if err != nil {
			zapLogger.Fatal("初始化 Redis 锁失败", zap.Error(err))
		}
		distLock = redisLock
		registry = redisLock
	} else {
		zapLogger.Fatal("不支持的锁类型", zap.String("类型", cfg.Lock.Type))
	}

	// 创建 Prometheus 指标收集器
	metrics := exporter.NewMetrics(nodeID, zapLogger)

	// 启动 exporter HTTP 服务
	if cfg.Exporter.Enabled {
		go metrics.StartServer(cfg.Exporter.Port)
	}

	// 创建根 Context，用于优雅退出
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// 启动心跳协程（如果启用节点注册）
	healthCh := make(chan bool, 1)
	if cfg.NodeRegistry.Enabled && registry != nil {
		// 类型断言，HeartbeatLoop 是 RedisLock 的方法
		if rl, ok := registry.(*lock.RedisLock); ok {
			go rl.HeartbeatLoop(ctx, nodeID, time.Duration(cfg.NodeRegistry.HeartbeatInterval)*time.Second, healthCh)
		}
	}

	// 处理心跳健康状态更新 metrics
	go func() {
		for healthy := range healthCh {
			metrics.SetRedisHealth(healthy)
		}
	}()

	// 创建监控器
	mon := monitor.New(cfg, zapLogger, distLock, registry, metrics, nodeID)

	// 捕获信号，优雅退出
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		sig := <-sigCh
		zapLogger.Info("收到退出信号，正在关闭", zap.String("信号", sig.String()))
		cancel()
	}()

	// 启动监控循环
	mon.Run(ctx)
}
