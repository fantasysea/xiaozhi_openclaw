package logger

import "time"

// Config 日志配置
type Config struct {
	// Level 日志级别: debug, info, warn, error
	Level string `yaml:"level"`
	// Format 日志格式: json, console
	Format string `yaml:"format"`
	// OutputPath 输出路径: stdout 或文件路径
	OutputPath string `yaml:"output_path"`
	// AlsoToStdout 写文件时同时输出到控制台（开发环境建议开启）
	AlsoToStdout bool `yaml:"also_to_stdout"`
	// EnableRotate 是否启用日志轮转（仅文件输出时有效）
	EnableRotate bool `yaml:"enable_rotate"`
	// Rotate 日志轮转配置
	Rotate RotateConfig `yaml:"rotate"`
	// Sampling 采样配置
	Sampling SamplingConfig `yaml:"sampling"`
	// EnableTracing 是否启用分布式追踪
	EnableTracing bool `yaml:"enable_tracing"`
}

// RotateConfig 日志轮转配置
type RotateConfig struct {
	// MaxSize 单个日志文件最大大小（MB）
	MaxSize int `yaml:"max_size"`
	// MaxBackups 保留的旧日志文件数量
	MaxBackups int `yaml:"max_backups"`
	// MaxAge 保留的旧日志文件最大天数
	MaxAge int `yaml:"max_age"`
	// Compress 是否压缩旧日志文件
	Compress bool `yaml:"compress"`
}

// SamplingConfig 日志采样配置
type SamplingConfig struct {
	// Enabled 是否启用采样
	Enabled bool `yaml:"enabled"`
	// Initial 每秒首次记录的日志条数
	Initial int `yaml:"initial"`
	// Thereafter 之后每秒最多记录的日志条数
	Thereafter int `yaml:"thereafter"`
	// Tick 采样周期
	Tick time.Duration `yaml:"tick"`
}

// DefaultConfig 返回默认配置
func DefaultConfig() Config {
	return Config{
		Level:        "info",
		Format:       "json",
		OutputPath:   "stdout",
		EnableRotate: true,
		Rotate: RotateConfig{
			MaxSize:    100, // 100MB
			MaxBackups: 10,
			MaxAge:     30, // 30天
			Compress:   true,
		},
		Sampling: SamplingConfig{
			Enabled:    true,
			Initial:    100,
			Thereafter: 10,
			Tick:       time.Second,
		},
		EnableTracing: false,
	}
}
