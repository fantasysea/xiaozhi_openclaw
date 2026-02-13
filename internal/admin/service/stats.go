package service

import (
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/model"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/store"
)

// StatsService 统计服务
type StatsService struct {
	statsStore *store.StatsStore
	logger     *zap.Logger

	// 实时计数器
	currentConnections int64
	todayConnections   int64
	todayChats         int64

	// 新增的统计指标
	currentCoze     int64 // 当前活跃 Coze 连接数
	todayChatStarted int64 // 今日开始的对话数
	todayChatFailed  int64 // 今日失败的对话数

	// 设备去重
	todayDevices   map[string]struct{}
	todayDevicesMu sync.Mutex

	// 峰值并发
	peakConcurrent int64

	// 上次重置日期
	lastResetDate string

	// 上次同步时间（用于定期同步到数据库）
	lastSyncTime time.Time

	// 停止信号
	stopCh chan struct{}
}

// persistedState 持久化的服务状态
type persistedState struct {
	LastResetDate string  `json:"last_reset_date"`
	PeakConcurrent int64   `json:"peak_concurrent"`
	LastSyncTime  string  `json:"last_sync_time"`
}

// NewStatsService 创建统计服务
func NewStatsService(statsStore *store.StatsStore, logger *zap.Logger) *StatsService {
	s := &StatsService{
		statsStore:    statsStore,
		logger:        logger,
		todayDevices:  make(map[string]struct{}),
		stopCh:        make(chan struct{}),
		lastSyncTime:  time.Now(),
	}

	// 从数据库恢复状态
	s.restoreFromDatabase()

	// 启动定时任务
	go s.periodicTasks()

	return s
}

// restoreFromDatabase 从数据库恢复统计状态
func (s *StatsService) restoreFromDatabase() {
	today := time.Now().Format("2006-01-02")
	s.lastResetDate = today

	// 加载持久化的状态
	var state persistedState
	if err := s.statsStore.LoadState("stats_service", &state); err == nil {
		// 检查是否是同一天
		if state.LastResetDate == today {
			s.lastResetDate = state.LastResetDate
			s.lastSyncTime, _ = time.Parse(time.RFC3339, state.LastSyncTime)

			// 从数据库加载今日统计
			todayStats, err := s.statsStore.GetTodayStats()
			if err == nil {
				atomic.StoreInt64(&s.todayConnections, todayStats.Connections)
				atomic.StoreInt64(&s.todayChats, todayStats.Chats)
				atomic.StoreInt64(&s.todayChatStarted, todayStats.ChatStarted)
				atomic.StoreInt64(&s.todayChatFailed, todayStats.ChatFailed)
				atomic.StoreInt64(&s.peakConcurrent, todayStats.PeakConcurrent)
			}

			// 加载今日设备列表
			todayDate := time.Now()
			devices, err := s.statsStore.GetTodayDevices(todayDate)
			if err == nil {
				s.todayDevicesMu.Lock()
				for _, deviceID := range devices {
					s.todayDevices[deviceID] = struct{}{}
				}
				s.todayDevicesMu.Unlock()
			}

			if s.logger != nil {
				s.logger.Info("restored stats from database",
					zap.Int64("connections", atomic.LoadInt64(&s.todayConnections)),
					zap.Int64("chats", atomic.LoadInt64(&s.todayChats)),
					zap.Int64("devices", int64(len(s.todayDevices))),
				)
			}
		}
	}
}

// EventType 事件类型（与 admin.EventType 对应）
type EventType string

const (
	// 设备事件
	EventDeviceConnected    EventType = "device.connected"
	EventDeviceDisconnected EventType = "device.disconnected"

	// Coze 事件
	EventCozeConnected    EventType = "coze.connected"
	EventCozeDisconnected EventType = "coze.disconnected"

	// 对话事件
	EventChatStarted   EventType = "chat.started"
	EventChatCompleted EventType = "chat.completed"
	EventChatFailed    EventType = "chat.failed"
)

// Event 事件结构（与 admin.Event 对应）
type Event struct {
	Type      EventType
	Timestamp time.Time
	SessionID string
	DeviceID  string
	ClientIP  string
}

// HandleEvent 处理事件（由外部调用）
func (s *StatsService) HandleEvent(eventType EventType, timestamp time.Time, deviceID string) {
	s.checkDateReset()

	switch eventType {
	case EventDeviceConnected:
		atomic.AddInt64(&s.currentConnections, 1)
		atomic.AddInt64(&s.todayConnections, 1)

		// 更新峰值
		current := atomic.LoadInt64(&s.currentConnections)
		for {
			peak := atomic.LoadInt64(&s.peakConcurrent)
			if current <= peak {
				break
			}
			if atomic.CompareAndSwapInt64(&s.peakConcurrent, peak, current) {
				break
			}
		}

		// 记录设备（同时持久化到数据库）
		if deviceID != "" {
			s.todayDevicesMu.Lock()
			_, exists := s.todayDevices[deviceID]
			s.todayDevices[deviceID] = struct{}{}
			s.todayDevicesMu.Unlock()

			// 如果是新设备，持久化到数据库
			if !exists {
				go s.statsStore.AddTodayDevice(timestamp, deviceID)
			}
		}

		// 增量更新数据库
		s.statsStore.IncrementHourly(timestamp, 1, 0, 0)
		s.statsStore.IncrementDaily(timestamp, 1, 0, 0)

	case EventDeviceDisconnected:
		atomic.AddInt64(&s.currentConnections, -1)
		s.statsStore.IncrementHourly(timestamp, 0, 1, 0)
		s.statsStore.IncrementDaily(timestamp, 0, 1, 0)

	case EventCozeConnected:
		atomic.AddInt64(&s.currentCoze, 1)

	case EventCozeDisconnected:
		atomic.AddInt64(&s.currentCoze, -1)

	case EventChatStarted:
		atomic.AddInt64(&s.todayChatStarted, 1)
		// 持久化到数据库
		go s.statsStore.IncrementDailyChatStarted(timestamp)

	case EventChatCompleted:
		atomic.AddInt64(&s.todayChats, 1)
		s.statsStore.IncrementHourly(timestamp, 0, 0, 1)
		s.statsStore.IncrementDaily(timestamp, 0, 0, 1)

	case EventChatFailed:
		atomic.AddInt64(&s.todayChatFailed, 1)
		// 持久化到数据库
		go s.statsStore.IncrementDailyChatFailed(timestamp)
	}
}

// checkDateReset 检查是否需要重置今日统计
func (s *StatsService) checkDateReset() {
	today := time.Now().Format("2006-01-02")
	if s.lastResetDate != today {
		s.lastResetDate = today
		atomic.StoreInt64(&s.todayConnections, 0)
		atomic.StoreInt64(&s.todayChats, 0)
		atomic.StoreInt64(&s.todayChatStarted, 0)
		atomic.StoreInt64(&s.todayChatFailed, 0)
		atomic.StoreInt64(&s.peakConcurrent, atomic.LoadInt64(&s.currentConnections))

		s.todayDevicesMu.Lock()
		s.todayDevices = make(map[string]struct{})
		s.todayDevicesMu.Unlock()
	}
}

// GetRealtimeStats 获取实时统计
func (s *StatsService) GetRealtimeStats(maxConnections int64, uniqueIPs int64) *model.RealtimeStats {
	s.checkDateReset()

	s.todayDevicesMu.Lock()
	uniqueDevices := int64(len(s.todayDevices))
	s.todayDevicesMu.Unlock()

	return &model.RealtimeStats{
		CurrentConnections: atomic.LoadInt64(&s.currentConnections),
		MaxConnections:     maxConnections,
		UniqueIPs:          uniqueIPs,
		Today: model.TodayStats{
			Connections:    atomic.LoadInt64(&s.todayConnections),
			Chats:          atomic.LoadInt64(&s.todayChats),
			UniqueDevices:  uniqueDevices,
			PeakConcurrent: atomic.LoadInt64(&s.peakConcurrent),
			ChatStarted:    atomic.LoadInt64(&s.todayChatStarted),
			ChatFailed:     atomic.LoadInt64(&s.todayChatFailed),
			ActiveCoze:     atomic.LoadInt64(&s.currentCoze),
		},
	}
}

// GetHourlyStats 获取小时级统计
func (s *StatsService) GetHourlyStats() ([]*model.StatsHourly, error) {
	return s.statsStore.GetHourlyStats(24)
}

// GetDailyStats 获取日级统计
func (s *StatsService) GetDailyStats() ([]*model.StatsDaily, error) {
	return s.statsStore.GetDailyStats(30)
}

// periodicTasks 定时任务
func (s *StatsService) periodicTasks() {
	// 使用更短的间隔进行状态同步（每5分钟）
	syncTicker := time.NewTicker(5 * time.Minute)
	defer syncTicker.Stop()

	// 每小时执行一次的任务
	hourlyTicker := time.NewTicker(time.Hour)
	defer hourlyTicker.Stop()

	for {
		select {
		case <-s.stopCh:
			// 停止前保存状态
			s.saveState()
			return

		case <-syncTicker.C:
			// 定期同步状态到数据库
			s.saveState()
			// 同步今日设备数
			s.statsStore.SyncTodayDevices(time.Now())

		case <-hourlyTicker.C:
			// 更新峰值并发到数据库
			peak := atomic.LoadInt64(&s.peakConcurrent)
			s.statsStore.UpdateDailyPeak(time.Now(), peak)

			// 清理旧数据
			if err := s.statsStore.CleanupOldStats(24, 30); err != nil {
				if s.logger != nil {
					s.logger.Error("failed to cleanup old stats", zap.Error(err))
				}
			}
		}
	}
}

// saveState 保存服务状态到数据库
func (s *StatsService) saveState() {
	s.todayDevicesMu.Lock()
	uniqueDevices := len(s.todayDevices)
	s.todayDevicesMu.Unlock()

	state := persistedState{
		LastResetDate: s.lastResetDate,
		PeakConcurrent: atomic.LoadInt64(&s.peakConcurrent),
		LastSyncTime:  time.Now().Format(time.RFC3339),
	}

	if err := s.statsStore.SaveState("stats_service", state); err != nil {
		if s.logger != nil {
			s.logger.Error("failed to save stats state", zap.Error(err))
		}
	} else if s.logger != nil {
		s.logger.Debug("saved stats state",
			zap.Int("devices", uniqueDevices),
			zap.Int64("connections", atomic.LoadInt64(&s.todayConnections)),
		)
	}
}

// Stop 停止服务
func (s *StatsService) Stop() {
	close(s.stopCh)
}

// SetCurrentConnections 设置当前连接数（用于初始化）
func (s *StatsService) SetCurrentConnections(count int64) {
	atomic.StoreInt64(&s.currentConnections, count)
}
