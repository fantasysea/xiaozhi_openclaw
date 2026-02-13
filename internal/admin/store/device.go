package store

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/model"
)

// DeviceStore 设备存储
type DeviceStore struct {
	db *sql.DB
}

// NewDeviceStore 创建设备存储
func NewDeviceStore(db *sql.DB) *DeviceStore {
	ds := &DeviceStore{db: db}
	// 启动时将所有设备标记为离线（防止服务器重启导致的状态不一致）
	go func() {
		time.Sleep(100 * time.Millisecond) // 给数据库一些初始化时间
		_, err := db.Exec(`UPDATE devices SET is_online = 0`)
		if err != nil {
			// 记录错误但不影响启动
			fmt.Printf("failed to reset device online status: %v\n", err)
		}
	}()
	return ds
}

// GetOrCreate 获取或创建设备记录
func (s *DeviceStore) GetOrCreate(deviceID string) (*model.DeviceInfo, error) {
	// 先尝试获取
	device, err := s.Get(deviceID)
	if err == nil {
		return device, nil
	}

	if err != sql.ErrNoRows {
		return nil, err
	}

	// 不存在则创建
	now := time.Now()
	_, err = s.db.Exec(`
		INSERT INTO devices (device_id, is_online, connection_count, chat_count,
			failed_chats, total_duration, last_seen_at, created_at, updated_at)
		VALUES (?, 1, 1, 0, 0, 0, ?, ?, ?)
	`, deviceID, now, now, now)

	if err != nil {
		return nil, err
	}

	return s.Get(deviceID)
}

// Get 获取设备信息
func (s *DeviceStore) Get(deviceID string) (*model.DeviceInfo, error) {
	device := &model.DeviceInfo{}
	err := s.db.QueryRow(`
		SELECT device_id, is_online, connection_count, chat_count, failed_chats,
			total_duration, last_seen_at, last_chat_at, created_at, updated_at
		FROM devices WHERE device_id = ?
	`, deviceID).Scan(
		&device.DeviceID,
		&device.IsOnline,
		&device.ConnectionCount,
		&device.ChatCount,
		&device.FailedChats,
		&device.TotalDuration,
		&device.LastSeenAt,
		&device.LastChatAt,
		&device.CreatedAt,
		&device.UpdatedAt,
	)

	return device, err
}

// List 获取设备列表
func (s *DeviceStore) List(offset, limit int, onlineOnly bool) ([]*model.DeviceInfo, int64, error) {
	// 获取总数
	var total int64
	err := s.db.QueryRow(`
		SELECT COUNT(*) FROM devices
	`).Scan(&total)
	if err != nil {
		return nil, 0, err
	}

	// 获取列表
	query := `
		SELECT device_id, is_online, connection_count, chat_count, failed_chats,
			total_duration, last_seen_at, last_chat_at, created_at, updated_at
		FROM devices
	`
	args := []interface{}{}

	if onlineOnly {
		query += " WHERE is_online = 1"
	}

	query += " ORDER BY last_seen_at DESC LIMIT ? OFFSET ?"
	args = append(args, limit, offset)

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var devices []*model.DeviceInfo
	for rows.Next() {
		device := &model.DeviceInfo{}
		err := rows.Scan(
			&device.DeviceID,
			&device.IsOnline,
			&device.ConnectionCount,
			&device.ChatCount,
			&device.FailedChats,
			&device.TotalDuration,
			&device.LastSeenAt,
			&device.LastChatAt,
			&device.CreatedAt,
			&device.UpdatedAt,
		)
		if err != nil {
			return nil, 0, err
		}
		devices = append(devices, device)
	}

	return devices, total, rows.Err()
}

// UpdateOnlineStatus 更新在线状态
func (s *DeviceStore) UpdateOnlineStatus(deviceID string, isOnline bool) error {
	_, err := s.db.Exec(`
		INSERT INTO devices (device_id, is_online, connection_count, chat_count,
			failed_chats, total_duration, last_seen_at, created_at, updated_at)
		VALUES (?, ?, 1, 0, 0, 0, ?, ?, ?)
		ON CONFLICT(device_id) DO UPDATE SET
			is_online = excluded.is_online,
			last_seen_at = excluded.last_seen_at,
			updated_at = excluded.updated_at
	`, deviceID, map[bool]int{true: 1, false: 0}[isOnline],
		time.Now(), time.Now(), time.Now())
	return err
}

// IncrementConnection 增加连接次数
func (s *DeviceStore) IncrementConnection(deviceID string) error {
	_, err := s.db.Exec(`
		INSERT INTO devices (device_id, is_online, connection_count, chat_count,
			failed_chats, total_duration, last_seen_at, created_at, updated_at)
		VALUES (?, 1, 1, 0, 0, 0, ?, ?, ?)
		ON CONFLICT(device_id) DO UPDATE SET
			connection_count = connection_count + 1,
			is_online = 1,
			last_seen_at = excluded.last_seen_at,
			updated_at = excluded.updated_at
	`, deviceID, time.Now(), time.Now(), time.Now())
	return err
}

// IncrementChat 增加对话次数
func (s *DeviceStore) IncrementChat(deviceID string, success bool) error {
	if success {
		_, err := s.db.Exec(`
			INSERT INTO devices (device_id, is_online, connection_count, chat_count,
				failed_chats, total_duration, last_seen_at, last_chat_at, created_at, updated_at)
			VALUES (?, 1, 0, 1, 0, 0, ?, ?, ?, ?)
			ON CONFLICT(device_id) DO UPDATE SET
				chat_count = chat_count + 1,
				last_chat_at = excluded.last_chat_at,
				updated_at = excluded.updated_at
		`, deviceID, time.Now(), time.Now(), time.Now(), time.Now())
		return err
	} else {
		_, err := s.db.Exec(`
			INSERT INTO devices (device_id, is_online, connection_count, chat_count,
				failed_chats, total_duration, last_seen_at, created_at, updated_at)
			VALUES (?, 1, 0, 0, 1, 0, ?, ?, ?)
			ON CONFLICT(device_id) DO UPDATE SET
				failed_chats = failed_chats + 1,
				updated_at = excluded.updated_at
		`, deviceID, time.Now(), time.Now(), time.Now())
		return err
	}
}

// AddDuration 增加使用时长
func (s *DeviceStore) AddDuration(deviceID string, seconds int64) error {
	_, err := s.db.Exec(`
		UPDATE devices SET total_duration = total_duration + ?, updated_at = ?
		WHERE device_id = ?
	`, seconds, time.Now(), deviceID)
	return err
}

// GetOnlineCount 获取在线设备数
func (s *DeviceStore) GetOnlineCount() (int64, error) {
	var count int64
	err := s.db.QueryRow(`SELECT COUNT(*) FROM devices WHERE is_online = 1`).Scan(&count)
	return count, err
}

// GetStats 获取设备全局统计
func (s *DeviceStore) GetStats() (*model.DeviceStats, error) {
	stats := &model.DeviceStats{}

	// 获取总设备数和在线设备数
	err := s.db.QueryRow(`
		SELECT
			COUNT(*) as total,
			COUNT(CASE WHEN is_online = 1 THEN 1 END) as online,
			COALESCE(SUM(chat_count), 0) as total_chats,
			COALESCE(SUM(total_duration), 0) as total_duration
		FROM devices
	`).Scan(&stats.TotalDevices, &stats.OnlineDevices, &stats.TotalChats, &stats.TotalDuration)

	if err != nil {
		return nil, err
	}

	// 获取今日对话数（从 stats_daily 表，更准确）
	// 使用本地时间日期进行匹配
	var todayChats int64
	err = s.db.QueryRow(`
		SELECT COALESCE(chats, 0) FROM stats_daily WHERE DATE(date, 'localtime') = DATE('now', 'localtime')
	`).Scan(&todayChats)
	if err == nil {
		// 使用今日对话数（更准确的数据源）
		stats.TotalChats = todayChats
	}

	return stats, nil
}

// CleanupInactiveDevices 清理长时间不活跃的设备（保留最近活跃的）
func (s *DeviceStore) CleanupInactiveDevices(days int) error {
	threshold := time.Now().AddDate(0, 0, -days)
	_, err := s.db.Exec(`DELETE FROM devices WHERE last_seen_at < ? AND is_online = 0`, threshold)
	return err
}

// UpdateDeviceOnlineStatus 批量更新设备在线状态
func (s *DeviceStore) UpdateDeviceOnlineStatus(deviceID string, isOnline bool) error {
	_, err := s.db.Exec(`
		UPDATE devices SET
			is_online = ?,
			updated_at = ?
		WHERE device_id = ?
	`, map[bool]int{true: 1, false: 0}[isOnline], time.Now(), deviceID)
	return err
}
