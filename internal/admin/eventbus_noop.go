package admin

// NoopEventBus 空实现的事件总线（ADMIN_ENABLED=false 时使用）
type NoopEventBus struct{}

// NewNoopEventBus 创建空事件总线
func NewNoopEventBus() *NoopEventBus {
	return &NoopEventBus{}
}

// Publish 发布事件（空实现，什么都不做）
func (n *NoopEventBus) Publish(event Event) {}

// Subscribe 订阅事件（空实现，返回空函数）
func (n *NoopEventBus) Subscribe(handler EventHandler) func() {
	return func() {}
}

// Close 关闭（空实现）
func (n *NoopEventBus) Close() {}
