package config

import (
	"flag"
	"fmt"
	"github.com/spf13/viper"
	"os"
)

type Config struct {
	MemoryThreshold      int                `mapstructure:"memory_threshold"`
	CheckIntervalSeconds int                `mapstructure:"check_interval_seconds"`
	TimeWindow           TimeWindow         `mapstructure:"time_window"`
	Lock                 LockConfig         `mapstructure:"lock"`
	NodeRegistry         NodeRegistryConfig `mapstructure:"node_registry"`
	Exporter             ExporterConfig     `mapstructure:"exporter"`
	Log                  LogConfig          `mapstructure:"log"`
}

type TimeWindow struct {
	Start string `mapstructure:"start"`
	End   string `mapstructure:"end"`
}

type LockConfig struct {
	Type  string      `mapstructure:"type"`
	Redis RedisConfig `mapstructure:"redis"`
}

type RedisConfig struct {
	Addr           string `mapstructure:"addr"`
	Password       string `mapstructure:"password"`
	DB             int    `mapstructure:"db"`
	Key            string `mapstructure:"key"`
	TimeoutSeconds int    `mapstructure:"timeout_seconds"`
}

type NodeRegistryConfig struct {
	Enabled           bool   `mapstructure:"enabled"`
	HeartbeatInterval int    `mapstructure:"heartbeat_interval_seconds"`
	KeyPrefix         string `mapstructure:"key_prefix"`
	TotalNodes        int    `mapstructure:"total_nodes"`
}

type ExporterConfig struct {
	Enabled bool `mapstructure:"enabled"`
	Port    int  `mapstructure:"port"`
}

type LogConfig struct {
	Level      string `mapstructure:"level"`
	OutputDir  string `mapstructure:"output_dir"`
	MaxSizeMB  int    `mapstructure:"max_size_mb"`
	MaxBackups int    `mapstructure:"max_backups"`
	MaxAgeDays int    `mapstructure:"max_age_days"`
}

// Load 加载配置，优先级：命令行 --config > 环境变量 MEMGUARD_CONFIG > /etc/mem-guard/config.yaml > ./config.yaml
func Load() (*Config, error) {
	var configPath string

	// 1. 解析命令行参数
	flag.StringVar(&configPath, "config", "", "配置文件路径")
	flag.Parse()

	// 2. 若命令行未指定，尝试从环境变量获取
	if configPath == "" {
		configPath = os.Getenv("MEMGUARD_CONFIG")
	}

	// 3. 若指定了配置文件路径，则直接使用该文件
	if configPath != "" {
		viper.SetConfigFile(configPath)
	} else {
		// 4. 否则按默认搜索路径加载
		viper.SetConfigName("config")
		viper.SetConfigType("yaml")
		viper.AddConfigPath("/etc/mem-guard") // 系统级配置目录
		viper.AddConfigPath(".")              // 当前工作目录
		viper.AddConfigPath("./config")       // 子目录 config
	}

	// 读取配置文件
	if err := viper.ReadInConfig(); err != nil {
		return nil, fmt.Errorf("读取配置文件失败: %w", err)
	}

	var cfg Config
	if err := viper.Unmarshal(&cfg); err != nil {
		return nil, fmt.Errorf("解析配置文件失败: %w", err)
	}

	// 设置默认值
	if cfg.CheckIntervalSeconds <= 0 {
		cfg.CheckIntervalSeconds = 30
	}
	if cfg.Lock.Redis.TimeoutSeconds <= 0 {
		cfg.Lock.Redis.TimeoutSeconds = 1800
	}
	if cfg.NodeRegistry.HeartbeatInterval <= 0 {
		cfg.NodeRegistry.HeartbeatInterval = 10
	}
	if cfg.NodeRegistry.KeyPrefix == "" {
		cfg.NodeRegistry.KeyPrefix = "mem-guard:nodes:"
	}
	if cfg.Exporter.Port <= 0 {
		cfg.Exporter.Port = 9100
	}

	return &cfg, nil
}

// GetConfigFileUsed 返回实际使用的配置文件路径（用于日志）
func GetConfigFileUsed() string {
	return viper.ConfigFileUsed()
}
