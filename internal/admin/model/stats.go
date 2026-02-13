package model

import "time"

// StatsHourly 小时级统计
type StatsHourly struct {
	ID            int64     `json:"id"`
	Hour          time.Time `json:"hour"`
	Connections   int64     `json:"connections"`
	Disconnections int64    `json:"disconnections"`
	Chats         int64     `json:"chats"`
	UniqueDevices int64     `json:"unique_devices"`
	CreatedAt     time.Time `json:"created_at"`
}

// StatsDaily 日级统计
type StatsDaily struct {
	ID             int64     `json:"id"`
	Date           time.Time `json:"date"`
	Connections    int64     `json:"connections"`
	Disconnections int64     `json:"disconnections"`
	Chats          int64     `json:"chats"`
	ChatStarted    int64     `json:"chat_started"`    // 今日开始的对话数
	ChatFailed     int64     `json:"chat_failed"`     // 今日失败的对话数
	UniqueDevices  int64     `json:"unique_devices"`
	PeakConcurrent int64     `json:"peak_concurrent"`
	CreatedAt      time.Time `json:"created_at"`
}

// RealtimeStats 实时统计
type RealtimeStats struct {
	CurrentConnections int64      `json:"current_connections"`
	MaxConnections     int64      `json:"max_connections"`
	UniqueIPs          int64      `json:"unique_ips"`
	Today              TodayStats `json:"today"`
}

// TodayStats 今日统计
type TodayStats struct {
	Connections    int64 `json:"connections"`
	Chats          int64 `json:"chats"`
	UniqueDevices  int64 `json:"unique_devices"`
	PeakConcurrent int64 `json:"peak_concurrent"`
	ChatStarted    int64 `json:"chat_started"`    // 今日开始的对话数
	ChatFailed     int64 `json:"chat_failed"`     // 今日失败的对话数
	ActiveCoze     int64 `json:"active_coze"`     // 当前活跃 Coze 连接数
}

// SessionInfo 会话信息（用于管理系统展示）
type SessionInfo struct {
	ID           string    `json:"id"`
	DeviceID     string    `json:"device_id"`
	ClientID     string    `json:"client_id"`
	ClientIP     string    `json:"client_ip"`
	State        string    `json:"state"`
	CreatedAt    time.Time `json:"created_at"`
	LastActiveAt time.Time `json:"last_active_at"`
	IdleSeconds  int64     `json:"idle_seconds"`

	// 双 WebSocket 状态
	DeviceConnected bool      `json:"device_connected"`         // 设备 WebSocket 连接状态
	CozeConnected   bool      `json:"coze_connected"`            // Coze WebSocket 连接状态
	CozeConnectedAt time.Time `json:"coze_connected_at,omitempty"` // Coze 连接时间

	// 对话统计
	ChatCount   int       `json:"chat_count"`              // 对话次数
	FailedChats int       `json:"failed_chats"`            // 失败对话次数
	LastChatAt  time.Time `json:"last_chat_at,omitempty"` // 最后对话时间
}

// SessionListResponse 会话列表响应
type SessionListResponse struct {
	Total    int64         `json:"total"`
	Page     int           `json:"page"`
	Limit    int           `json:"limit"`
	Sessions []SessionInfo `json:"sessions"`
}
