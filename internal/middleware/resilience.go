package middleware

import (
	"context"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/pkg/logger"
)

// Reconnector 重连器
type Reconnector struct {
	maxRetries     int
	initialBackoff time.Duration
	maxBackoff     time.Duration
	multiplier     float64
	
	mu       sync.Mutex
	attempts int
	lastErr  error
}

// NewReconnector 创建重连器
func NewReconnector(maxRetries int, initialBackoff, maxBackoff time.Duration) *Reconnector {
	return &Reconnector{
		maxRetries:     maxRetries,
		initialBackoff: initialBackoff,
		maxBackoff:     maxBackoff,
		multiplier:     2.0,
	}
}

// Reconnect 执行重连
func (r *Reconnector) Reconnect(ctx context.Context, name string, connectFn func() error) error {
	r.mu.Lock()
	r.attempts = 0
	r.mu.Unlock()

	backoff := r.initialBackoff

	for {
		r.mu.Lock()
		r.attempts++
		attempt := r.attempts
		r.mu.Unlock()

		if r.maxRetries > 0 && attempt > r.maxRetries {
			logger.Error("max reconnect attempts reached",
				zap.String("name", name),
				zap.Int("attempts", attempt-1))
			return r.lastErr
		}

		logger.Info("attempting to reconnect",
			zap.String("name", name),
			zap.Int("attempt", attempt))

		err := connectFn()
		if err == nil {
			logger.Info("reconnect successful",
				zap.String("name", name),
				zap.Int("attempts", attempt))
			return nil
		}

		r.mu.Lock()
		r.lastErr = err
		r.mu.Unlock()

		logger.Warn("reconnect failed",
			zap.String("name", name),
			zap.Int("attempt", attempt),
			zap.Error(err))

		// 等待重试
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}

		// 指数退避
		backoff = time.Duration(float64(backoff) * r.multiplier)
		if backoff > r.maxBackoff {
			backoff = r.maxBackoff
		}
	}
}

// Reset 重置重连器
func (r *Reconnector) Reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.attempts = 0
	r.lastErr = nil
}

// CircuitBreaker 熔断器
type CircuitBreaker struct {
	name          string
	maxFailures   int
	resetTimeout  time.Duration
	halfOpenMax   int
	
	mu           sync.RWMutex
	failures     int
	state        CircuitState
	lastFailure  time.Time
	halfOpenReqs int
}

// CircuitState 熔断器状态
type CircuitState int

const (
	CircuitClosed   CircuitState = iota // 正常
	CircuitOpen                          // 熔断
	CircuitHalfOpen                      // 半开
)

// NewCircuitBreaker 创建熔断器
func NewCircuitBreaker(name string, maxFailures int, resetTimeout time.Duration) *CircuitBreaker {
	return &CircuitBreaker{
		name:         name,
		maxFailures:  maxFailures,
		resetTimeout: resetTimeout,
		halfOpenMax:  3,
		state:        CircuitClosed,
	}
}

// Execute 执行操作
func (cb *CircuitBreaker) Execute(fn func() error) error {
	if !cb.allowRequest() {
		return &CircuitOpenError{Name: cb.name}
	}

	err := fn()
	cb.recordResult(err)
	return err
}

// allowRequest 检查是否允许请求
func (cb *CircuitBreaker) allowRequest() bool {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	switch cb.state {
	case CircuitClosed:
		return true
	case CircuitOpen:
		if time.Since(cb.lastFailure) > cb.resetTimeout {
			cb.state = CircuitHalfOpen
			cb.halfOpenReqs = 0
			logger.Info("circuit breaker entering half-open state",
				zap.String("name", cb.name))
			return true
		}
		return false
	case CircuitHalfOpen:
		if cb.halfOpenReqs >= cb.halfOpenMax {
			return false
		}
		cb.halfOpenReqs++
		return true
	}
	return false
}

// recordResult 记录结果
func (cb *CircuitBreaker) recordResult(err error) {
	cb.mu.Lock()
	defer cb.mu.Unlock()

	if err != nil {
		cb.failures++
		cb.lastFailure = time.Now()

		if cb.state == CircuitHalfOpen {
			cb.state = CircuitOpen
			logger.Warn("circuit breaker opened (from half-open)",
				zap.String("name", cb.name))
		} else if cb.failures >= cb.maxFailures {
			cb.state = CircuitOpen
			logger.Warn("circuit breaker opened",
				zap.String("name", cb.name),
				zap.Int("failures", cb.failures))
		}
	} else {
		if cb.state == CircuitHalfOpen {
			cb.state = CircuitClosed
			cb.failures = 0
			logger.Info("circuit breaker closed",
				zap.String("name", cb.name))
		}
	}
}

// CircuitOpenError 熔断器打开错误
type CircuitOpenError struct {
	Name string
}

func (e *CircuitOpenError) Error() string {
	return "circuit breaker is open: " + e.Name
}
