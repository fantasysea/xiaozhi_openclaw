package admin

import (
	"time"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/model"
)

// SessionProvider 会话数据提供者接口
type SessionProvider interface {
	GetAllSessions() []model.SessionInfo
	GetSession(sessionID string) (*model.SessionInfo, bool)
	DisconnectSession(sessionID string) error
}

// StatsProvider 统计数据提供者接口
type StatsProvider interface {
	GetCurrentConnections() int64
	GetMaxConnections() int64
	GetUniqueIPCount() int
}

// SessionDetail 会话详细信息（用于适配器回调）
type SessionDetail struct {
	ID              string
	DeviceID        string
	ClientID        string
	ClientIP        string
	State           string
	CreatedAt       time.Time
	LastActiveAt    time.Time
	CozeConnected   bool
	CozeConnectedAt time.Time
	ChatCount       int
	FailedChats     int
	LastChatAt      time.Time
}

// SessionManagerAdapter 会话管理器适配器
type SessionManagerAdapter struct {
	getRangeFunc      func(f func(detail SessionDetail) bool)
	getSessionFunc    func(sessionID string) (SessionDetail, bool)
	disconnectFunc    func(sessionID string) error
}

// NewSessionManagerAdapter 创建会话管理器适配器
func NewSessionManagerAdapter(
	getRangeFunc func(f func(detail SessionDetail) bool),
	getSessionFunc func(sessionID string) (SessionDetail, bool),
	disconnectFunc func(sessionID string) error,
) *SessionManagerAdapter {
	return &SessionManagerAdapter{
		getRangeFunc:   getRangeFunc,
		getSessionFunc: getSessionFunc,
		disconnectFunc: disconnectFunc,
	}
}

// GetAllSessions 获取所有会话
func (a *SessionManagerAdapter) GetAllSessions() []model.SessionInfo {
	var sessions []model.SessionInfo
	a.getRangeFunc(func(detail SessionDetail) bool {
		sessions = append(sessions, model.SessionInfo{
			ID:              detail.ID,
			DeviceID:        detail.DeviceID,
			ClientID:        detail.ClientID,
			ClientIP:        detail.ClientIP,
			State:           detail.State,
			CreatedAt:       detail.CreatedAt,
			LastActiveAt:    detail.LastActiveAt,
			DeviceConnected: true, // 如果在列表中，设备肯定已连接
			CozeConnected:   detail.CozeConnected,
			CozeConnectedAt: detail.CozeConnectedAt,
			ChatCount:       detail.ChatCount,
			FailedChats:     detail.FailedChats,
			LastChatAt:      detail.LastChatAt,
		})
		return true
	})
	return sessions
}

// GetSession 获取指定会话
func (a *SessionManagerAdapter) GetSession(sessionID string) (*model.SessionInfo, bool) {
	detail, ok := a.getSessionFunc(sessionID)
	if !ok {
		return nil, false
	}
	return &model.SessionInfo{
		ID:              detail.ID,
		DeviceID:        detail.DeviceID,
		ClientID:        detail.ClientID,
		ClientIP:        detail.ClientIP,
		State:           detail.State,
		CreatedAt:       detail.CreatedAt,
		LastActiveAt:    detail.LastActiveAt,
		DeviceConnected: true,
		CozeConnected:   detail.CozeConnected,
		CozeConnectedAt: detail.CozeConnectedAt,
		ChatCount:       detail.ChatCount,
		FailedChats:     detail.FailedChats,
		LastChatAt:      detail.LastChatAt,
	}, true
}

// DisconnectSession 断开会话
func (a *SessionManagerAdapter) DisconnectSession(sessionID string) error {
	return a.disconnectFunc(sessionID)
}

// ConnectionMonitorAdapter 连接监控适配器
type ConnectionMonitorAdapter struct {
	getCurrentFunc func() int64
	getMaxFunc     func() int64
	getIPCountFunc func() int
}

// NewConnectionMonitorAdapter 创建连接监控适配器
func NewConnectionMonitorAdapter(
	getCurrentFunc func() int64,
	getMaxFunc func() int64,
	getIPCountFunc func() int,
) *ConnectionMonitorAdapter {
	return &ConnectionMonitorAdapter{
		getCurrentFunc: getCurrentFunc,
		getMaxFunc:     getMaxFunc,
		getIPCountFunc: getIPCountFunc,
	}
}

// GetCurrentConnections 获取当前连接数
func (a *ConnectionMonitorAdapter) GetCurrentConnections() int64 {
	return a.getCurrentFunc()
}

// GetMaxConnections 获取最大连接数
func (a *ConnectionMonitorAdapter) GetMaxConnections() int64 {
	return a.getMaxFunc()
}

// GetUniqueIPCount 获取唯一 IP 数
func (a *ConnectionMonitorAdapter) GetUniqueIPCount() int {
	return a.getIPCountFunc()
}
