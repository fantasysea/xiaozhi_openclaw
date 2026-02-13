package admin

import (
	"sync"

	"go.uber.org/zap"
)

// EventHandler 事件处理函数
type EventHandler func(event Event)

// EventBus 事件总线接口
type EventBus interface {
	Publish(event Event)
	Subscribe(handler EventHandler) func()
	Close()
}

// DefaultEventBus 默认事件总线实现
type DefaultEventBus struct {
	handlers []EventHandler
	mu       sync.RWMutex
	eventCh  chan Event
	closed   bool
	closeCh  chan struct{}
	logger   *zap.Logger
}

// NewEventBus 创建事件总线
func NewEventBus(logger *zap.Logger) *DefaultEventBus {
	eb := &DefaultEventBus{
		handlers: make([]EventHandler, 0),
		eventCh:  make(chan Event, 1000), // 缓冲 1000 个事件
		closeCh:  make(chan struct{}),
		logger:   logger,
	}
	go eb.loop()
	return eb
}

// loop 事件处理循环
func (eb *DefaultEventBus) loop() {
	for {
		select {
		case event := <-eb.eventCh:
			eb.dispatch(event)
		case <-eb.closeCh:
			return
		}
	}
}

// dispatch 分发事件到所有处理器
func (eb *DefaultEventBus) dispatch(event Event) {
	eb.mu.RLock()
	handlers := make([]EventHandler, len(eb.handlers))
	copy(handlers, eb.handlers)
	eb.mu.RUnlock()

	for _, handler := range handlers {
		func() {
			defer func() {
				if r := recover(); r != nil {
					if eb.logger != nil {
						eb.logger.Error("event handler panic",
							zap.Any("recover", r),
							zap.String("event_type", string(event.Type)))
					}
				}
			}()
			handler(event)
		}()
	}
}

// Publish 发布事件（非阻塞）
func (eb *DefaultEventBus) Publish(event Event) {
	eb.mu.RLock()
	if eb.closed {
		eb.mu.RUnlock()
		return
	}
	eb.mu.RUnlock()

	select {
	case eb.eventCh <- event:
		// 成功发送
	default:
		// channel 满，丢弃事件
		if eb.logger != nil {
			eb.logger.Warn("event bus full, dropping event",
				zap.String("event_type", string(event.Type)))
		}
	}
}

// Subscribe 订阅事件，返回取消订阅函数
func (eb *DefaultEventBus) Subscribe(handler EventHandler) func() {
	eb.mu.Lock()
	eb.handlers = append(eb.handlers, handler)
	index := len(eb.handlers) - 1
	eb.mu.Unlock()

	// 返回取消订阅函数
	return func() {
		eb.mu.Lock()
		defer eb.mu.Unlock()
		if index < len(eb.handlers) {
			eb.handlers = append(eb.handlers[:index], eb.handlers[index+1:]...)
		}
	}
}

// Close 关闭事件总线
func (eb *DefaultEventBus) Close() {
	eb.mu.Lock()
	if eb.closed {
		eb.mu.Unlock()
		return
	}
	eb.closed = true
	eb.mu.Unlock()
	close(eb.closeCh)
}
