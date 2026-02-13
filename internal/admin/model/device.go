package model

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"time"
)

// NullTime 可空时间类型，用于JSON序列化
type NullTime struct {
	Time  time.Time
	Valid bool
}

// MarshalJSON 实现 JSON 序列化
func (nt NullTime) MarshalJSON() ([]byte, error) {
	if !nt.Valid {
		return []byte("null"), nil
	}
	return json.Marshal(nt.Time)
}

// UnmarshalJSON 实现 JSON 反序列化
func (nt *NullTime) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		nt.Valid = false
		return nil
	}
	var t time.Time
	if err := json.Unmarshal(data, &t); err != nil {
		return err
	}
	nt.Time = t
	nt.Valid = true
	return nil
}

// Scan 实现 sql.Scanner 接口
func (nt *NullTime) Scan(value interface{}) error {
	if value == nil {
		nt.Time, nt.Valid = time.Time{}, false
		return nil
	}
	nt.Valid = true
	switch v := value.(type) {
	case time.Time:
		nt.Time = v
		return nil
	case []byte:
		return nt.Time.UnmarshalBinary(v)
	case string:
		return nt.Time.UnmarshalText([]byte(v))
	default:
		return fmt.Errorf("cannot scan %T into NullTime", value)
	}
}

// Value 实现 driver.Valuer 接口
func (nt NullTime) Value() (driver.Value, error) {
	if !nt.Valid {
		return nil, nil
	}
	return nt.Time, nil
}

// DeviceInfo 设备信息
type DeviceInfo struct {
	DeviceID        string   `json:"device_id"`
	IsOnline        bool     `json:"is_online"`          // 是否在线
	ConnectionCount int64    `json:"connection_count"`    // 连接次数
	ChatCount       int64    `json:"chat_count"`          // 对话次数
	FailedChats     int64    `json:"failed_chats"`        // 失败对话次数
	TotalDuration   int64    `json:"total_duration"`      // 总使用时长（秒）
	LastSeenAt      NullTime `json:"last_seen_at"`        // 最后活跃时间
	LastChatAt      NullTime `json:"last_chat_at"`        // 最后对话时间
	CreatedAt       NullTime `json:"created_at"`          // 首次发现时间
	UpdatedAt       NullTime `json:"updated_at"`          // 更新时间
}

// DeviceListResponse 设备列表响应
type DeviceListResponse struct {
	Total   int64        `json:"total"`
	Page    int          `json:"page"`
	Limit   int          `json:"limit"`
	Devices []DeviceInfo `json:"devices"`
	Stats   *DeviceStats `json:"stats,omitempty"` // 全局统计
}

// DeviceStats 设备统计信息
type DeviceStats struct {
	TotalDevices        int64 `json:"total_devices"`         // 总设备数
	OnlineDevices       int64 `json:"online_devices"`        // 数据库中的在线设备数
	CurrentConnections  int64 `json:"current_connections"`   // 当前实时连接数（与仪表盘一致）
	TotalChats          int64 `json:"total_chats"`           // 总对话次数
	TotalDuration       int64 `json:"total_duration"`        // 总使用时长（秒）
}

// DeviceStatsRequest 设备统计请求
type DeviceStatsRequest struct {
	DeviceID  string `json:"device_id"`
	Increment int    `json:"increment"` // 增量值
}

// DeviceSessionRequest 设备会话请求（连接/断开）
type DeviceSessionRequest struct {
	DeviceID string    `json:"device_id"`
	ClientIP string    `json:"client_ip"`
	Action   string    `json:"action"` // "connect" or "disconnect"
}

// DeviceChatRequest 设备对话请求
type DeviceChatRequest struct {
	DeviceID string `json:"device_id"`
	Success  bool   `json:"success"` // true=成功, false=失败
}
