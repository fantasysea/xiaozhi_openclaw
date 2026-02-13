package logger

import (
	"os"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"gopkg.in/natefinch/lumberjack.v2"
)

var log *zap.Logger
var sugar *zap.SugaredLogger

// Init 初始化日志 (兼容旧版本 API)
func Init(level, format, output string) error {
	cfg := Config{
		Level:        level,
		Format:       format,
		OutputPath:   output,
		EnableRotate: output != "stdout" && output != "",
		Rotate:       DefaultConfig().Rotate,
		Sampling:     DefaultConfig().Sampling,
	}
	return InitWithConfig(cfg)
}

// InitWithConfig 使用完整配置初始化日志
func InitWithConfig(cfg Config) error {
	// 解析日志级别
	zapLevel := parseLevel(cfg.Level)

	// 创建 encoder
	encoder := createEncoder(cfg.Format)

	// 创建 writeSyncer
	writeSyncer := createWriteSyncer(cfg)

	// 创建 core
	core := zapcore.NewCore(encoder, writeSyncer, zapLevel)

	// 如果启用采样，包装 core
	if cfg.Sampling.Enabled {
		tick := cfg.Sampling.Tick
		if tick == 0 {
			tick = time.Second
		}
		initial := cfg.Sampling.Initial
		if initial == 0 {
			initial = 100
		}
		thereafter := cfg.Sampling.Thereafter
		if thereafter == 0 {
			thereafter = 10
		}
		core = zapcore.NewSamplerWithOptions(core, tick, initial, thereafter)
	}

	// 创建 logger
	log = zap.New(core, zap.AddCaller(), zap.AddCallerSkip(1))
	sugar = log.Sugar()

	return nil
}

// parseLevel 解析日志级别
func parseLevel(level string) zapcore.Level {
	switch level {
	case "debug":
		return zapcore.DebugLevel
	case "info":
		return zapcore.InfoLevel
	case "warn":
		return zapcore.WarnLevel
	case "error":
		return zapcore.ErrorLevel
	default:
		return zapcore.InfoLevel
	}
}

// createEncoder 创建日志编码器
func createEncoder(format string) zapcore.Encoder {
	encoderConfig := zapcore.EncoderConfig{
		TimeKey:        "time",
		LevelKey:       "level",
		NameKey:        "logger",
		CallerKey:      "caller",
		FunctionKey:    zapcore.OmitKey,
		MessageKey:     "msg",
		StacktraceKey:  "stacktrace",
		LineEnding:     zapcore.DefaultLineEnding,
		EncodeLevel:    zapcore.LowercaseLevelEncoder,
		EncodeTime:     zapcore.ISO8601TimeEncoder,
		EncodeDuration: zapcore.SecondsDurationEncoder,
		EncodeCaller:   zapcore.ShortCallerEncoder,
	}

	if format == "json" {
		return zapcore.NewJSONEncoder(encoderConfig)
	}
	return zapcore.NewConsoleEncoder(encoderConfig)
}

// createWriteSyncer 创建写入器
func createWriteSyncer(cfg Config) zapcore.WriteSyncer {
	// 标准输出
	if cfg.OutputPath == "stdout" || cfg.OutputPath == "" {
		return zapcore.AddSync(os.Stdout)
	}

	// 文件输出
	var fileWriter zapcore.WriteSyncer
	if cfg.EnableRotate {
		// 使用 lumberjack 实现日志轮转
		fileWriter = zapcore.AddSync(&lumberjack.Logger{
			Filename:   cfg.OutputPath,
			MaxSize:    cfg.Rotate.MaxSize,    // MB
			MaxBackups: cfg.Rotate.MaxBackups, // 文件数
			MaxAge:     cfg.Rotate.MaxAge,     // 天数
			Compress:   cfg.Rotate.Compress,   // 压缩
		})
	} else {
		// 不轮转，直接写文件
		file, err := os.OpenFile(cfg.OutputPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
		if err != nil {
			// 回退到标准输出
			return zapcore.AddSync(os.Stdout)
		}
		fileWriter = zapcore.AddSync(file)
	}

	// 如果配置了同时输出到控制台，使用 MultiWriteSyncer
	if cfg.AlsoToStdout {
		return zapcore.NewMultiWriteSyncer(fileWriter, zapcore.AddSync(os.Stdout))
	}

	return fileWriter
}

// Debug 调试日志
func Debug(msg string, fields ...zap.Field) {
	log.Debug(msg, fields...)
}

// Info 信息日志
func Info(msg string, fields ...zap.Field) {
	log.Info(msg, fields...)
}

// Warn 警告日志
func Warn(msg string, fields ...zap.Field) {
	log.Warn(msg, fields...)
}

// Error 错误日志
func Error(msg string, fields ...zap.Field) {
	log.Error(msg, fields...)
}

// Fatal 致命错误日志
func Fatal(msg string, fields ...zap.Field) {
	log.Fatal(msg, fields...)
}

// With 创建带字段的logger
func With(fields ...zap.Field) *zap.Logger {
	return log.With(fields...)
}

// Debugf 格式化调试日志
func Debugf(template string, args ...interface{}) {
	sugar.Debugf(template, args...)
}

// Infof 格式化信息日志
func Infof(template string, args ...interface{}) {
	sugar.Infof(template, args...)
}

// Warnf 格式化警告日志
func Warnf(template string, args ...interface{}) {
	sugar.Warnf(template, args...)
}

// Errorf 格式化错误日志
func Errorf(template string, args ...interface{}) {
	sugar.Errorf(template, args...)
}

// Sync 同步日志
func Sync() error {
	return log.Sync()
}

// GetLogger 获取原始 zap.Logger
func GetLogger() *zap.Logger {
	return log
}
