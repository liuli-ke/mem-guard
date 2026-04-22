# Memory Guard

Memory Guard 是一个用于 Linux 服务器的智能内存监控与自动重启守护程序。当节点内存使用率超过设定阈值，并且在允许的时间窗口内，同时满足集群半数以上节点在线时，程序将通过 Redis 分布式锁协调，安全地执行系统重启，避免多节点同时重启导致的服务中断。

## 功能特性

- **内存监控**：实时采集系统内存使用率，支持自定义阈值。
- **时间窗口约束**：仅允许在指定时段内（如夜间 22:00～次日 06:00）执行重启。
- **分布式锁协调**：基于 Redis 实现分布式锁，确保同一时刻仅有一台服务器重启。
- **半数以上节点在线检查**：重启前检查在线节点数是否超过半数，防止网络分区下的误操作。
- **Prometheus 指标导出**：提供 `/metrics` 端点，暴露内存使用率、最后重启时间、Redis 健康状态及锁持有状态等监控数据。
- **结构化日志**：使用 `zap` + `lumberjack` 实现日志轮转、压缩与分级控制。
- **灵活的配置管理**：支持命令行参数 `--config`、环境变量 `MEMGUARD_CONFIG`、系统目录 `/etc/mem-guard/` 及当前目录等多种配置加载方式。
- **systemd 集成**：提供标准 systemd 服务单元，便于部署与管理。

## 架构概览

```text
┌─────────────┐      ┌─────────────┐      ┌─────────────┐
│   Node 1    │      │   Node 2    │      │   Node 3    │
│ (mem-guard) │◄────►│ (mem-guard) │◄────►│ (mem-guard) │
└──────┬──────┘      └──────┬──────┘      └──────┬──────┘
       │                    │                    │
       │    心跳 & 锁        │                    │
       └───────────┬────────┴────────────────────┘
                   │
              ┌────▼────┐
              │  Redis  │  (分布式锁 / 节点注册)
              └─────────┘
                   │
              ┌────▼────┐
              │Prometheus│  (拉取 /metrics)
              └──────────┘
```

- 每个节点定期向 Redis 写入心跳键（带 TTL），表示自身在线。
- 重启条件触发后，先检查在线节点数 ≥ 总节点数/2 + 1，再尝试获取分布式锁。
- 获取锁成功则执行系统重启，否则等待下一次检查周期。

------

## 快速开始

### 前置要求

- Linux 操作系统（需 `/sbin/reboot` 命令）
- Redis 服务（用于分布式锁与节点在线状态存储）
- Go 1.20+（如需从源码编译）

### 1. 获取代码并编译

```bash
git clone https://github.com/liuli-ke/mem-guard.git
cd mem-guard
go mod tidy
go build -o mem-guard .
```

### 2. 配置文件

编辑 `config.yaml`（可放置于程序同级目录、`/etc/mem-guard/` 或通过 `--config` 指定），配置文件内已包含详细中文注释，请根据实际环境修改。

主要配置项：

- `memory_threshold`：内存阈值百分比
- `time_window`：允许重启的时间窗口（支持跨天）
- `lock.redis`：Redis 连接信息及锁过期时间
- `node_registry.total_nodes`：**必须填写正确的集群节点总数**
- `exporter`：Prometheus 指标导出开关及端口

### 3. 部署 systemd服务

```bash
# 创建部署目录
sudo mkdir -p /opt/mem-guard

# 拷贝文件
sudo cp mem-guard config.yaml /opt/mem-guard/
sudo cp systemd/mem-guard.service /etc/systemd/system/

# 启动服务
sudo systemctl daemon-reload
sudo systemctl enable mem-guard
sudo systemctl start mem-guard

# 查看状态与日志
sudo systemctl status mem-guard
sudo journalctl -u mem-guard -f
```

### 4. 验证 Prometheus 指标

访问 `http://<节点IP>:9100/metrics`，应看到类似以下指标：

```text
# HELP node_last_reboot_timestamp_seconds Unix timestamp of the last system reboot
# TYPE node_last_reboot_timestamp_seconds gauge
node_last_reboot_timestamp_seconds{node="server01"} 1.712345678e+09

# HELP node_memory_usage_ratio Current memory usage ratio (0.0 - 1.0)
# TYPE node_memory_usage_ratio gauge
node_memory_usage_ratio{node="server01"} 0.82

# HELP node_redis_health_status Whether Redis registration is healthy (1 = healthy, 0 = unhealthy)
# TYPE node_redis_health_status gauge
node_redis_health_status{node="server01"} 1

# HELP node_lock_held Whether this node currently holds the reboot lock (1 = held, 0 = not held)
# TYPE node_lock_held gauge
node_lock_held{node="server01"} 0
```

------

## 配置说明

配置文件使用 YAML 格式，所有字段均已在 `config.yaml` 中以中文注释详细说明。配置加载优先级如下：

1. 命令行参数 `--config` 指定的路径（最高）
2. 环境变量 `MEMGUARD_CONFIG` 指定的路径
3. `/etc/mem-guard/config.yaml`
4. 当前工作目录下的 `./config.yaml`

------

## 工作原理

### 1. 内存监控循环

程序以 `check_interval_seconds` 为周期获取系统内存使用率。

### 2. 重启条件判断

当满足以下**全部**条件时，程序将执行重启：

1. 内存使用率 ≥ `memory_threshold`
2. 当前时间处于 `time_window.start` 至 `time_window.end` 区间内
3. （如果启用 `node_registry`）Redis 中记录的在线节点数 ≥ `total_nodes/2 + 1`
4. 成功获取 Redis 分布式锁（`SET NX EX`）

### 3. 节点在线状态维护

每个节点以 `node_registry.key_prefix + <hostname>` 为键，定期向 Redis 写入带 TTL 的心跳数据。TTL 与锁超时时间相同，确保节点意外离线后能及时从在线列表中移除。

### 4. 重启执行与锁释放

- 程序调用 `/sbin/reboot` 执行系统重启。
- 若重启命令执行失败，立即释放分布式锁，以便其他节点可以继续尝试。
- 锁设有 30 分钟自动过期时间，防止程序异常退出导致死锁。

### 5. Prometheus 指标

|               指标名称               |                    说明                     |
| :----------------------------------: | :-----------------------------------------: |
| `node_last_reboot_timestamp_seconds` |       系统最后一次启动的 Unix 时间戳        |
|      `node_memory_usage_ratio`       |          当前内存使用率（0.0~1.0）          |
|      `node_redis_health_status`      |   Redis 心跳是否成功（1 健康 / 0 不健康）   |
|           `node_lock_held`           | 当前节点是否持有重启锁（1 持有 / 0 未持有） |

## 注意事项

1. **权限要求**：程序需要 root 权限才能执行 `/sbin/reboot`。systemd 服务文件中已配置 `User=root`。
2. **Redis 依赖**：Redis 服务必须可靠运行。若 Redis 不可用，节点将无法获取锁、无法更新心跳，导致半数以上在线检查失败，程序将放弃重启。
3. **总节点数配置**：`node_registry.total_nodes` 必须准确填写集群中所有部署此程序的节点数量，否则在线检查可能错误。
4. **锁超时时间**：建议设置为 1800 秒（30 分钟），应大于系统重启所需最大时间。
5. **时间窗口**：支持跨天设置，例如 `22:00` 至 `06:00` 表示当晚 22 点至次日凌晨 6 点。
6. **安全加固**：若需在不使用 root 的情况下运行，可配置 sudo 允许无密码执行 `/sbin/reboot`，并修改代码中的命令路径。

## 故障排查

### 查看日志

```bash
journalctl -u mem-guard -f
```

或直接查看日志文件（位于 `log.output_dir` 下）。

### 常见问题

| 现象                  | 可能原因                                               | 解决方法                                            |
| :-------------------- | :----------------------------------------------------- | :-------------------------------------------------- |
| 内存超阈值但不重启    | 不在时间窗口内 / 在线节点数不足半数 / 锁被其他节点持有 | 检查日志中的时间窗口、在线节点数、锁获取信息        |
| Redis 健康状态为 0    | Redis 连接失败或心跳写入错误                           | 确认 Redis 服务状态、网络连通性、密码配置           |
| Prometheus 指标无数据 | exporter 未启用或端口被占用                            | 检查 `exporter.enabled` 配置及端口监听状态          |
| 重启后锁未释放        | 程序被 `kill -9` 强制终止                              | 锁将在 `timeout_seconds` 后自动过期，不影响后续操作 |

## 开发与扩展

### 添加其他分布式锁后端

1. 实现 `lock/lock.go` 中的 `DistributedLock` 与 `NodeRegistry` 接口。
2. 在 `main.go` 中增加对应的初始化分支。

### 自定义重启命令

修改 `monitor/monitor.go` 中的 `reboot()` 方法，替换为所需命令（如 `systemctl reboot` 或调用云厂商 API）。