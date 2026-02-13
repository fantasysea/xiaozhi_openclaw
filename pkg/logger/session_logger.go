package logger

import (
	"context"
	"sync/atomic"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// contextKey 用于 context 存储的 key 类型
type contextKey string

const (
	traceIDKey   contextKey = "trace_id"
	sessionIDKey contextKey = "session_id"
	deviceIDKey  contextKey = "device_id"
)

// SessionLogger 会话级别日志器
// 自动携带 session_id, device_id, trace_id
type SessionLogger struct {
	base          *zap.Logger
	sessionID     string
	deviceID      string
	traceID       string
	sampleCounter int64 // 采样计数器
}

// NewSessionLogger 创建会话级别日志器
func NewSessionLogger(sessionID, deviceID string) *SessionLogger {
	traceID := uuid.New().String()[:8] // 使用短格式 trace_id
	return &SessionLogger{
		base: log.With(
			zap.String("session_id", sessionID),
			zap.String("device_id", deviceID),
			zap.String("trace_id", traceID),
		),
		sessionID: sessionID,
		deviceID:  deviceID,
		traceID:   traceID,
	}
}

// NewSessionLoggerWithTrace 创建带指定 trace_id 的会话日志器
func NewSessionLoggerWithTrace(sessionID, deviceID, traceID string) *SessionLogger {
	return &SessionLogger{
		base: log.With(
			zap.String("session_id", sessionID),
			zap.String("device_id", deviceID),
			zap.String("trace_id", traceID),
		),
		sessionID: sessionID,
		deviceID:  deviceID,
		traceID:   traceID,
	}
}

// TraceID 获取 trace_id
func (l *SessionLogger) TraceID() string {
	return l.traceID
}

// SessionID 获取 session_id
func (l *SessionLogger) SessionID() string {
	return l.sessionID
}

// DeviceID 获取 device_id
func (l *SessionLogger) DeviceID() string {
	return l.deviceID
}

// Debug 调试日志
func (l *SessionLogger) Debug(msg string, fields ...zap.Field) {
	l.base.Debug(msg, fields...)
}

// Info 信息日志
func (l *SessionLogger) Info(msg string, fields ...zap.Field) {
	l.base.Info(msg, fields...)
}

// Warn 警告日志
func (l *SessionLogger) Warn(msg string, fields ...zap.Field) {
	l.base.Warn(msg, fields...)
}

// Error 错误日志
func (l *SessionLogger) Error(msg string, fields ...zap.Field) {
	l.base.Error(msg, fields...)
}

// SampledDebug 采样调试日志 - 每 rate 次调用记录一次
func (l *SessionLogger) SampledDebug(rate int64, msg string, fields ...zap.Field) {
	if atomic.AddInt64(&l.sampleCounter, 1)%rate == 0 {
		l.base.Debug(msg, append(fields, zap.Int64("sampled_count", l.sampleCounter))...)
	}
}

// SampledInfo 采样信息日志 - 每 rate 次调用记录一次
func (l *SessionLogger) SampledInfo(rate int64, msg string, fields ...zap.Field) {
	if atomic.AddInt64(&l.sampleCounter, 1)%rate == 0 {
		l.base.Info(msg, append(fields, zap.Int64("sampled_count", l.sampleCounter))...)
	}
}

// With 创建带额外字段的日志器
func (l *SessionLogger) With(fields ...zap.Field) *SessionLogger {
	return &SessionLogger{
		base:      l.base.With(fields...),
		sessionID: l.sessionID,
		deviceID:  l.deviceID,
		traceID:   l.traceID,
	}
}

// Context 方法 - 将日志信息存入 context
func (l *SessionLogger) Context(ctx context.Context) context.Context {
	ctx = context.WithValue(ctx, traceIDKey, l.traceID)
	ctx = context.WithValue(ctx, sessionIDKey, l.sessionID)
	ctx = context.WithValue(ctx, deviceIDKey, l.deviceID)
	return ctx
}

// FromContext 从 context 中提取日志信息并创建 SessionLogger
func FromContext(ctx context.Context) *SessionLogger {
	traceID, _ := ctx.Value(traceIDKey).(string)
	sessionID, _ := ctx.Value(sessionIDKey).(string)
	deviceID, _ := ctx.Value(deviceIDKey).(string)

	if traceID == "" {
		traceID = uuid.New().String()[:8]
	}

	return NewSessionLoggerWithTrace(sessionID, deviceID, traceID)
}

// SampledLogger 采样日志器 - 用于高频日志
type SampledLogger struct {
	base    *zap.Logger
	counter int64
	rate    int64 // 采样率，如 100 表示每 100 条记录 1 条
}

// NewSampledLogger 创建采样日志器
// rate: 采样率，如 100 表示每 100 条记录 1 条
func NewSampledLogger(rate int64) *SampledLogger {
	return &SampledLogger{
		base: log,
		rate: rate,
	}
}

// NewSampledLoggerFromSession 从 SessionLogger 创建采样日志器
func NewSampledLoggerFromSession(sl *SessionLogger, rate int64) *SampledLogger {
	return &SampledLogger{
		base: sl.base,
		rate: rate,
	}
}

// Debug 采样调试日志
func (l *SampledLogger) Debug(msg string, fields ...zap.Field) {
	if atomic.AddInt64(&l.counter, 1)%l.rate == 0 {
		l.base.Debug(msg, append(fields, zap.Int64("sampled_count", l.counter))...)
	}
}

// Info 采样信息日志
func (l *SampledLogger) Info(msg string, fields ...zap.Field) {
	if atomic.AddInt64(&l.counter, 1)%l.rate == 0 {
		l.base.Info(msg, append(fields, zap.Int64("sampled_count", l.counter))...)
	}
}

// Count 获取当前计数
func (l *SampledLogger) Count() int64 {
	return atomic.LoadInt64(&l.counter)
}

// Reset 重置计数器
func (l *SampledLogger) Reset() {
	atomic.StoreInt64(&l.counter, 0)
}
