package exporter

import (
	"context"
	"net/http"
	"strconv"
	"sync"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/shirou/gopsutil/v3/host"
	"github.com/shirou/gopsutil/v3/mem"
	"go.uber.org/zap"
)

type Metrics struct {
	lastRebootTime   prometheus.Gauge
	memoryUsageRatio prometheus.Gauge
	redisHealth      prometheus.Gauge
	lockHeld         prometheus.Gauge

	nodeID       string
	logger       *zap.Logger
	healthStatus bool
	mu           sync.RWMutex
}

func NewMetrics(nodeID string, logger *zap.Logger) *Metrics {
	m := &Metrics{
		lastRebootTime: prometheus.NewGauge(prometheus.GaugeOpts{
			Name:        "node_last_reboot_timestamp_seconds",
			Help:        "系统最后一次启动的 Unix 时间戳（秒）",
			ConstLabels: prometheus.Labels{"node": nodeID},
		}),
		memoryUsageRatio: prometheus.NewGauge(prometheus.GaugeOpts{
			Name:        "node_memory_usage_ratio",
			Help:        "当前内存使用率（0.0 - 1.0）",
			ConstLabels: prometheus.Labels{"node": nodeID},
		}),
		redisHealth: prometheus.NewGauge(prometheus.GaugeOpts{
			Name:        "node_redis_health_status",
			Help:        "Redis 注册是否健康（1 表示健康，0 表示不健康）",
			ConstLabels: prometheus.Labels{"node": nodeID},
		}),
		lockHeld: prometheus.NewGauge(prometheus.GaugeOpts{
			Name:        "node_lock_held",
			Help:        "当前节点是否持有重启锁（1 表示持有，0 表示未持有）",
			ConstLabels: prometheus.Labels{"node": nodeID},
		}),
		nodeID: nodeID,
		logger: logger,
	}
	prometheus.MustRegister(m.lastRebootTime)
	prometheus.MustRegister(m.memoryUsageRatio)
	prometheus.MustRegister(m.redisHealth)
	prometheus.MustRegister(m.lockHeld)
	return m
}

// Update 更新指标值
func (m *Metrics) Update(ctx context.Context, lockHeld bool) {
	// 内存使用率
	if vmem, err := mem.VirtualMemoryWithContext(ctx); err == nil {
		m.memoryUsageRatio.Set(vmem.UsedPercent / 100.0)
	}

	// 系统启动时间（最后重启时间）
	if bootTime, err := host.BootTimeWithContext(ctx); err == nil {
		m.lastRebootTime.Set(float64(bootTime))
	}

	// Redis 健康状态
	m.mu.RLock()
	health := m.healthStatus
	m.mu.RUnlock()
	if health {
		m.redisHealth.Set(1)
	} else {
		m.redisHealth.Set(0)
	}

	// 锁持有状态
	if lockHeld {
		m.lockHeld.Set(1)
	} else {
		m.lockHeld.Set(0)
	}
}

// SetRedisHealth 由心跳协程更新
func (m *Metrics) SetRedisHealth(healthy bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.healthStatus = healthy
}

// Handler 返回 /metrics 的 HTTP Handler
func (m *Metrics) Handler() http.Handler {
	return promhttp.Handler()
}

// StartServer 启动 HTTP 服务
func (m *Metrics) StartServer(port int) {
	http.Handle("/metrics", m.Handler())
	addr := ":" + strconv.Itoa(port)
	m.logger.Info("启动 Prometheus exporter", zap.String("地址", addr))
	if err := http.ListenAndServe(addr, nil); err != nil {
		m.logger.Error("exporter 服务启动失败", zap.Error(err))
	}
}
