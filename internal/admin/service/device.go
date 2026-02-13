package service

import (
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/model"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/store"
)

// ConnectionStatsProvider 连接统计提供者（用于获取实时连接数）
type ConnectionStatsProvider interface {
	GetCurrentConnections() int64
}

// DeviceService 设备服务
type DeviceService struct {
	deviceStore *store.DeviceStore
	logger      *zap.Logger

	// 内存缓存：设备连接时间
	deviceConnectTime map[string]time.Time
	deviceConnectMu    sync.RWMutex

	// 实时连接统计提供者
	connStatsProvider ConnectionStatsProvider
}

// NewDeviceService 创建设备服务
func NewDeviceService(deviceStore *store.DeviceStore, logger *zap.Logger) *DeviceService {
	return &DeviceService{
		deviceStore:       deviceStore,
		logger:            logger,
		deviceConnectTime: make(map[string]time.Time),
	}
}

// SetConnectionStatsProvider 设置连接统计提供者
func (s *DeviceService) SetConnectionStatsProvider(provider ConnectionStatsProvider) {
	s.connStatsProvider = provider
	if s.logger != nil {
		if provider == nil {
			s.logger.Debug("SetConnectionStatsProvider called with nil provider")
		} else {
			s.logger.Debug("SetConnectionStatsProvider called successfully")
		}
	}
}

// getCurrentConnections 获取当前实时连接数
func (s *DeviceService) getCurrentConnections() int64 {
	if s.connStatsProvider == nil {
		if s.logger != nil {
			s.logger.Debug("connStatsProvider is nil")
		}
		return 0
	}
	conns := s.connStatsProvider.GetCurrentConnections()
	if s.logger != nil {
		s.logger.Debug("getCurrentConnections", zap.Int64("connections", conns))
	}
	return conns
}

// List 获取设备列表
func (s *DeviceService) List(page, limit int, onlineOnly bool) (*model.DeviceListResponse, error) {
	offset := (page - 1) * limit
	devices, total, err := s.deviceStore.List(offset, limit, onlineOnly)
	if err != nil {
		return nil, err
	}

	// 转换为非指针类型
	result := make([]model.DeviceInfo, len(devices))
	for i, d := range devices {
		result[i] = *d
	}

	// 获取全局统计（不管是否筛选，都返回全部设备的统计）
	stats, err := s.deviceStore.GetStats()
	if err != nil {
		// 统计失败不影响列表返回，只记录日志
		if s.logger != nil {
			s.logger.Warn("failed to get device stats", zap.Error(err))
		}
		return &model.DeviceListResponse{
			Total:   total,
			Page:    page,
			Limit:   limit,
			Devices: result,
		}, nil
	}

	// 添加实时连接数（与仪表盘一致）
	stats.CurrentConnections = s.getCurrentConnections()

	return &model.DeviceListResponse{
		Total:   total,
		Page:    page,
		Limit:   limit,
		Devices: result,
		Stats:   stats,
	}, nil
}

// Get 获取设备信息
func (s *DeviceService) Get(deviceID string) (*model.DeviceInfo, error) {
	return s.deviceStore.Get(deviceID)
}

// HandleDeviceConnect 处理设备连接
func (s *DeviceService) HandleDeviceConnect(deviceID string) {
	s.deviceConnectMu.Lock()
	s.deviceConnectTime[deviceID] = time.Now()
	s.deviceConnectMu.Unlock()

	if err := s.deviceStore.IncrementConnection(deviceID); err != nil && s.logger != nil {
		s.logger.Error("failed to increment device connection",
			zap.String("device_id", deviceID),
			zap.Error(err))
	}
}

// HandleDeviceDisconnect 处理设备断开
func (s *DeviceService) HandleDeviceDisconnect(deviceID string) {
	s.deviceConnectMu.Lock()
	if connectTime, exists := s.deviceConnectTime[deviceID]; exists {
		duration := int64(time.Since(connectTime).Seconds())
		delete(s.deviceConnectTime, deviceID)
		s.deviceConnectMu.Unlock()

		// 更新使用时长
		if err := s.deviceStore.AddDuration(deviceID, duration); err != nil && s.logger != nil {
			s.logger.Error("failed to add device duration",
				zap.String("device_id", deviceID),
				zap.Error(err))
		}
	} else {
		s.deviceConnectMu.Unlock()
	}

	// 更新离线状态
	if err := s.deviceStore.UpdateOnlineStatus(deviceID, false); err != nil && s.logger != nil {
		s.logger.Error("failed to update device offline",
			zap.String("device_id", deviceID),
			zap.Error(err))
	}
}

// HandleChat 处理对话事件
func (s *DeviceService) HandleChat(deviceID string, success bool) {
	if err := s.deviceStore.IncrementChat(deviceID, success); err != nil && s.logger != nil {
		s.logger.Error("failed to increment device chat",
			zap.String("device_id", deviceID),
			zap.Bool("success", success),
			zap.Error(err))
	}
}

// UpdateOnlineStatus 更新在线状态（用于同步）
func (s *DeviceService) UpdateOnlineStatus(deviceID string, isOnline bool) error {
	return s.deviceStore.UpdateOnlineStatus(deviceID, isOnline)
}

// GetOnlineCount 获取在线设备数
func (s *DeviceService) GetOnlineCount() (int64, error) {
	return s.deviceStore.GetOnlineCount()
}

// GetStats 获取设备统计信息
func (s *DeviceService) GetStats() (map[string]int64, error) {
	online, err := s.deviceStore.GetOnlineCount()
	if err != nil {
		return nil, err
	}

	// 获取总设备数
	_, total, err := s.deviceStore.List(0, 1, false)
	if err != nil {
		return nil, err
	}

	return map[string]int64{
		"online_devices": online,
		"total_devices":  total,
	}, nil
}
