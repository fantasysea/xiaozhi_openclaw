package middleware

import (
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/pkg/logger"
)

// ConnectionMonitor 连接数监控器
type ConnectionMonitor struct {
	maxConnections     int64              // 最大连接数
	currentConnections int64              // 当前连接数
	alertThreshold     float64            // 告警阈值（0.8 = 80%）
	alertCallback      func(int64, int64) // 告警回调(当前连接数, 最大连接数)

	// 统计数据
	totalConnections    int64 // 累计连接数
	rejectedConnections int64 // 拒绝的连接数

	// IP 统计
	ipConnections map[string]int64
	ipMu          sync.RWMutex

	// 告警状态（防止重复告警）
	isAlerting    bool
	alertMu       sync.Mutex
	lastAlertTime time.Time
	alertCooldown time.Duration // 告警冷却时间
}

// NewConnectionMonitor 创建连接监控器
func NewConnectionMonitor(maxConnections int, alertThreshold float64) *ConnectionMonitor {
	m := &ConnectionMonitor{
		maxConnections: int64(maxConnections),
		alertThreshold: alertThreshold,
		ipConnections:  make(map[string]int64),
		alertCooldown:  time.Minute, // 默认1分钟告警冷却
	}

	// 启动监控协程
	// go m.monitorLoop()

	return m
}

// SetAlertCallback 设置告警回调
func (m *ConnectionMonitor) SetAlertCallback(callback func(int64, int64)) {
	m.alertCallback = callback
}

// OnConnect 连接建立时调用
func (m *ConnectionMonitor) OnConnect(clientIP string) bool {
	current := atomic.AddInt64(&m.currentConnections, 1)
	atomic.AddInt64(&m.totalConnections, 1)

	// 更新IP统计
	m.ipMu.Lock()
	m.ipConnections[clientIP]++
	ipCount := m.ipConnections[clientIP]
	m.ipMu.Unlock()

	// 检查是否超过最大连接数
	if current > m.maxConnections {
		atomic.AddInt64(&m.currentConnections, -1)
		atomic.AddInt64(&m.rejectedConnections, 1)

		m.ipMu.Lock()
		m.ipConnections[clientIP]--
		m.ipMu.Unlock()

		logger.Warn("connection rejected: max connections reached",
			zap.Int64("current", current),
			zap.Int64("max", m.maxConnections),
			zap.String("client_ip", clientIP))
		return false
	}

	// 检查是否需要告警
	threshold := int64(float64(m.maxConnections) * m.alertThreshold)
	if current >= threshold {
		m.triggerAlert(current)
	}

	logger.Debug("connection established",
		zap.Int64("current_connections", current),
		zap.String("client_ip", clientIP),
		zap.Int64("ip_connections", ipCount))

	return true
}

// OnDisconnect 连接断开时调用
func (m *ConnectionMonitor) OnDisconnect(clientIP string) {
	current := atomic.AddInt64(&m.currentConnections, -1)

	// 更新IP统计
	m.ipMu.Lock()
	if count, ok := m.ipConnections[clientIP]; ok && count > 0 {
		m.ipConnections[clientIP]--
		if m.ipConnections[clientIP] == 0 {
			delete(m.ipConnections, clientIP)
		}
	}
	m.ipMu.Unlock()

	// 如果连接数降到阈值以下，重置告警状态
	threshold := int64(float64(m.maxConnections) * m.alertThreshold)
	if current < threshold {
		m.alertMu.Lock()
		m.isAlerting = false
		m.alertMu.Unlock()
	}

	logger.Debug("connection closed",
		zap.Int64("current_connections", current),
		zap.String("client_ip", clientIP))
}

// triggerAlert 触发告警
func (m *ConnectionMonitor) triggerAlert(current int64) {
	m.alertMu.Lock()
	defer m.alertMu.Unlock()

	// 检查冷却时间
	if m.isAlerting && time.Since(m.lastAlertTime) < m.alertCooldown {
		return
	}

	m.isAlerting = true
	m.lastAlertTime = time.Now()

	percentage := float64(current) / float64(m.maxConnections) * 100

	logger.Warn("⚠️ CONNECTION ALERT: High connection count",
		zap.Int64("current", current),
		zap.Int64("max", m.maxConnections),
		zap.Float64("percentage", percentage),
		zap.Int64("rejected_total", atomic.LoadInt64(&m.rejectedConnections)))

	// 调用告警回调
	if m.alertCallback != nil {
		go m.alertCallback(current, m.maxConnections)
	}
}

// monitorLoop 定期打印统计信息
func (m *ConnectionMonitor) monitorLoop() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for range ticker.C {
		current := atomic.LoadInt64(&m.currentConnections)
		total := atomic.LoadInt64(&m.totalConnections)
		rejected := atomic.LoadInt64(&m.rejectedConnections)

		// 只有在有连接时才打印
		if current > 0 || rejected > 0 {
			logger.NewSampledLogger(1000).Debug("📊 Connection stats",
				zap.Int64("current", current),
				zap.Int64("max", m.maxConnections),
				zap.Int64("total_served", total),
				zap.Int64("rejected", rejected),
				zap.Int("unique_ips", m.GetUniqueIPCount()))
		}
	}
}

// GetStats 获取统计信息
func (m *ConnectionMonitor) GetStats() map[string]int64 {
	m.ipMu.RLock()
	defer m.ipMu.RUnlock()

	return map[string]int64{
		"current":    atomic.LoadInt64(&m.currentConnections),
		"max":        m.maxConnections,
		"total":      atomic.LoadInt64(&m.totalConnections),
		"rejected":   atomic.LoadInt64(&m.rejectedConnections),
		"unique_ips": int64(len(m.ipConnections)),
	}
}

// GetCurrentConnections 获取当前连接数
func (m *ConnectionMonitor) GetCurrentConnections() int64 {
	return atomic.LoadInt64(&m.currentConnections)
}

// GetUniqueIPCount 获取唯一IP数量
func (m *ConnectionMonitor) GetUniqueIPCount() int {
	m.ipMu.RLock()
	defer m.ipMu.RUnlock()
	return len(m.ipConnections)
}

// GetIPConnections 获取指定IP的连接数
func (m *ConnectionMonitor) GetIPConnections(ip string) int64 {
	m.ipMu.RLock()
	defer m.ipMu.RUnlock()
	return m.ipConnections[ip]
}

// GetTopIPs 获取连接数最多的IP（用于调试）
func (m *ConnectionMonitor) GetTopIPs(n int) map[string]int64 {
	m.ipMu.RLock()
	defer m.ipMu.RUnlock()

	// 简单实现，生产环境可以用堆排序
	result := make(map[string]int64)
	for ip, count := range m.ipConnections {
		if len(result) < n {
			result[ip] = count
		}
	}
	return result
}
