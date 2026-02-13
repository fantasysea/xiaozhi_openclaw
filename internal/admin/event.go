package admin

import "time"

// EventType 事件类型
type EventType string

const (
	// 设备连接事件
	EventDeviceConnected    EventType = "device.connected"
	EventDeviceDisconnected EventType = "device.disconnected"

	// 会话事件
	EventSessionCreated EventType = "session.created"
	EventSessionEnded   EventType = "session.ended"

	// LLM 连接事件
	EventCozeConnected    EventType = "coze.connected"    // 保持兼容，实际代表 LLM 连接
	EventCozeDisconnected EventType = "coze.disconnected" // 保持兼容，实际代表 LLM 断开

	// 对话事件
	EventChatStarted   EventType = "chat.started"
	EventChatCompleted EventType = "chat.completed"
	EventChatFailed    EventType = "chat.failed"
)

// Event 事件结构
type Event struct {
	Type      EventType              `json:"type"`
	Timestamp time.Time              `json:"timestamp"`
	SessionID string                 `json:"session_id,omitempty"`
	DeviceID  string                 `json:"device_id,omitempty"`
	ClientIP  string                 `json:"client_ip,omitempty"`
	Data      map[string]interface{} `json:"data,omitempty"`
}

// NewEvent 创建新事件
func NewEvent(eventType EventType) Event {
	return Event{
		Type:      eventType,
		Timestamp: time.Now(),
	}
}

// WithSession 设置会话信息
func (e Event) WithSession(sessionID, deviceID string) Event {
	e.SessionID = sessionID
	e.DeviceID = deviceID
	return e
}

// WithClientIP 设置客户端IP
func (e Event) WithClientIP(ip string) Event {
	e.ClientIP = ip
	return e
}

// WithData 设置附加数据
func (e Event) WithData(data map[string]interface{}) Event {
	e.Data = data
	return e
}
