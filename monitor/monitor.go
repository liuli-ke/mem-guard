package monitor

import (
	"context"
	"fmt"
	"os/exec"
	"time"

	"github.com/shirou/gopsutil/v3/mem"
	"go.uber.org/zap"

	"mem-guard/config"
	"mem-guard/exporter"
	"mem-guard/lock"
)

type Monitor struct {
	cfg      *config.Config
	logger   *zap.Logger
	lock     lock.DistributedLock
	registry lock.NodeRegistry // 可选
	metrics  *exporter.Metrics
	nodeID   string
	lockHeld bool // 记录当前是否持有锁
}

func New(cfg *config.Config, logger *zap.Logger, l lock.DistributedLock, reg lock.NodeRegistry, m *exporter.Metrics, nodeID string) *Monitor {
	return &Monitor{
		cfg:      cfg,
		logger:   logger,
		lock:     l,
		registry: reg,
		metrics:  m,
		nodeID:   nodeID,
	}
}

// Run 启动监控循环
func (m *Monitor) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Duration(m.cfg.CheckIntervalSeconds) * time.Second)
	defer ticker.Stop()

	m.logger.Info("内存监控守护程序已启动",
		zap.Int("内存阈值百分比", m.cfg.MemoryThreshold),
		zap.String("允许重启开始时间", m.cfg.TimeWindow.Start),
		zap.String("允许重启结束时间", m.cfg.TimeWindow.End),
		zap.String("节点标识", m.nodeID),
	)

	for {
		select {
		case <-ctx.Done():
			m.logger.Info("监控循环已停止")
			return
		case <-ticker.C:
			m.checkAndReboot(ctx)
			// 更新 Prometheus 指标
			if m.metrics != nil {
				m.metrics.Update(ctx, m.lockHeld)
			}
		}
	}
}

func (m *Monitor) checkAndReboot(ctx context.Context) {
	// 1. 获取内存使用率
	vmem, err := mem.VirtualMemory()
	if err != nil {
		m.logger.Error("获取内存信息失败", zap.Error(err))
		return
	}
	usedPercent := vmem.UsedPercent
	m.logger.Debug("当前内存使用率", zap.Float64("百分比", usedPercent))

	// 2. 判断是否超过阈值
	if usedPercent < float64(m.cfg.MemoryThreshold) {
		return
	}

	m.logger.Warn("内存使用率超过阈值",
		zap.Float64("当前使用率", usedPercent),
		zap.Int("阈值", m.cfg.MemoryThreshold),
	)

	// 3. 半数以上节点在线检查（如果启用）
	if m.cfg.NodeRegistry.Enabled && m.registry != nil {
		onlineEnough, err := m.checkHalfOnline(ctx)
		if err != nil {
			m.logger.Error("检查半数以上节点在线失败", zap.Error(err))
			return
		}
		if !onlineEnough {
			m.logger.Warn("在线节点数不足半数，跳过本次重启")
			return
		}
	}

	// 4. 判断是否在允许重启的时间窗口内
	if !m.inTimeWindow() {
		m.logger.Info("当前不在允许重启的时间窗口内，跳过重启")
		return
	}

	// 5. 尝试获取分布式锁
	acquired, err := m.lock.TryLock(ctx)
	if err != nil {
		m.logger.Error("尝试获取分布式锁失败", zap.Error(err))
		return
	}
	if !acquired {
		m.logger.Info("其他节点正在重启，未能获取到锁")
		return
	}

	m.lockHeld = true
	m.logger.Warn("已获取分布式锁，准备重启系统")

	// 6. 执行重启
	if err := m.reboot(); err != nil {
		m.logger.Error("执行重启命令失败", zap.Error(err))
		// 释放锁，避免阻塞其他节点
		if unlockErr := m.lock.Unlock(ctx); unlockErr != nil {
			m.logger.Error("重启失败后释放锁也失败", zap.Error(unlockErr))
		}
		m.lockHeld = false
		return
	}

	// reboot 命令正常情况下不会返回
}

// checkHalfOnline 检查在线节点数是否超过半数
func (m *Monitor) checkHalfOnline(ctx context.Context) (bool, error) {
	nodes, err := m.registry.GetOnlineNodes(ctx)
	if err != nil {
		return false, err
	}
	onlineCount := len(nodes)
	required := (m.cfg.NodeRegistry.TotalNodes / 2) + 1 // 半数以上
	m.logger.Info("半数以上节点在线检查",
		zap.Int("在线节点数", onlineCount),
		zap.Int("总节点数", m.cfg.NodeRegistry.TotalNodes),
		zap.Int("所需最小在线数", required),
		zap.Strings("在线节点列表", nodes),
	)
	return onlineCount >= required, nil
}

// inTimeWindow 判断当前时间是否在允许重启的时间窗口内
func (m *Monitor) inTimeWindow() bool {
	now := time.Now()
	start, err := time.Parse("15:04", m.cfg.TimeWindow.Start)
	if err != nil {
		m.logger.Error("解析时间窗口开始时间失败", zap.Error(err))
		return false
	}
	end, err := time.Parse("15:04", m.cfg.TimeWindow.End)
	if err != nil {
		m.logger.Error("解析时间窗口结束时间失败", zap.Error(err))
		return false
	}

	startTime := time.Date(now.Year(), now.Month(), now.Day(), start.Hour(), start.Minute(), 0, 0, now.Location())
	endTime := time.Date(now.Year(), now.Month(), now.Day(), end.Hour(), end.Minute(), 0, 0, now.Location())

	if startTime.Before(endTime) {
		// 不跨天，例如 09:00 - 17:00
		return now.After(startTime) && now.Before(endTime)
	} else {
		// 跨天，例如 22:00 - 06:00
		if now.After(startTime) || now.Before(endTime) {
			return true
		}
		return false
	}
}

func (m *Monitor) reboot() error {
	cmd := exec.Command("/sbin/reboot")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("reboot 执行失败: %w, 输出: %s", err, string(output))
	}
	return nil
}
