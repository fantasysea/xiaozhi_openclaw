package store

import (
	"database/sql"
	"encoding/json"
	"time"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/model"
)

// StatsStore 统计存储
type StatsStore struct {
	db *sql.DB
}

// NewStatsStore 创建统计存储
func NewStatsStore(db *sql.DB) *StatsStore {
	return &StatsStore{db: db}
}

// IncrementHourly 增量更新小时级统计
func (s *StatsStore) IncrementHourly(hour time.Time, connections, disconnections, chats int64) error {
	// 截断到小时
	hour = hour.Truncate(time.Hour)

	_, err := s.db.Exec(`
		INSERT INTO stats_hourly (hour, connections, disconnections, chats)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(hour) DO UPDATE SET
			connections = connections + excluded.connections,
			disconnections = disconnections + excluded.disconnections,
			chats = chats + excluded.chats
	`, hour, connections, disconnections, chats)
	return err
}

// UpdateHourlyDevices 更新小时级独立设备数
func (s *StatsStore) UpdateHourlyDevices(hour time.Time, uniqueDevices int64) error {
	hour = hour.Truncate(time.Hour)
	_, err := s.db.Exec(`
		UPDATE stats_hourly SET unique_devices = ? WHERE hour = ?
	`, uniqueDevices, hour)
	return err
}

// GetHourlyStats 获取最近 N 小时的统计
func (s *StatsStore) GetHourlyStats(hours int) ([]*model.StatsHourly, error) {
	since := time.Now().Add(-time.Duration(hours) * time.Hour).Truncate(time.Hour)

	rows, err := s.db.Query(`
		SELECT id, hour, connections, disconnections, chats, unique_devices, created_at
		FROM stats_hourly
		WHERE hour >= ?
		ORDER BY hour DESC
	`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var stats []*model.StatsHourly
	for rows.Next() {
		st := &model.StatsHourly{}
		err := rows.Scan(&st.ID, &st.Hour, &st.Connections, &st.Disconnections,
			&st.Chats, &st.UniqueDevices, &st.CreatedAt)
		if err != nil {
			return nil, err
		}
		stats = append(stats, st)
	}
	return stats, rows.Err()
}

// IncrementDaily 增量更新日级统计
func (s *StatsStore) IncrementDaily(date time.Time, connections, disconnections, chats int64) error {
	// 截断到天
	date = time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, date.Location())

	_, err := s.db.Exec(`
		INSERT INTO stats_daily (date, connections, disconnections, chats)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(date) DO UPDATE SET
			connections = connections + excluded.connections,
			disconnections = disconnections + excluded.disconnections,
			chats = chats + excluded.chats
	`, date, connections, disconnections, chats)
	return err
}

// IncrementDailyChatStarted 增量更新日级对话开始统计
func (s *StatsStore) IncrementDailyChatStarted(date time.Time) error {
	date = time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, date.Location())

	_, err := s.db.Exec(`
		INSERT INTO stats_daily (date, chat_started)
		VALUES (?, 1)
		ON CONFLICT(date) DO UPDATE SET chat_started = chat_started + 1
	`, date)
	return err
}

// IncrementDailyChatFailed 增量更新日级对话失败统计
func (s *StatsStore) IncrementDailyChatFailed(date time.Time) error {
	date = time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, date.Location())

	_, err := s.db.Exec(`
		INSERT INTO stats_daily (date, chat_failed)
		VALUES (?, 1)
		ON CONFLICT(date) DO UPDATE SET chat_failed = chat_failed + 1
	`, date)
	return err
}

// UpdateDailyPeak 更新日级峰值并发
func (s *StatsStore) UpdateDailyPeak(date time.Time, peakConcurrent int64) error {
	date = time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, date.Location())
	_, err := s.db.Exec(`
		UPDATE stats_daily SET peak_concurrent = MAX(peak_concurrent, ?) WHERE date = ?
	`, peakConcurrent, date)
	return err
}

// GetDailyStats 获取最近 N 天的统计
func (s *StatsStore) GetDailyStats(days int) ([]*model.StatsDaily, error) {
	since := time.Now().AddDate(0, 0, -days)
	since = time.Date(since.Year(), since.Month(), since.Day(), 0, 0, 0, 0, since.Location())

	rows, err := s.db.Query(`
		SELECT id, date, connections, disconnections, chats, chat_started, chat_failed, unique_devices, peak_concurrent, created_at
		FROM stats_daily
		WHERE date >= ?
		ORDER BY date DESC
	`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var stats []*model.StatsDaily
	for rows.Next() {
		st := &model.StatsDaily{}
		err := rows.Scan(&st.ID, &st.Date, &st.Connections, &st.Disconnections,
			&st.Chats, &st.ChatStarted, &st.ChatFailed, &st.UniqueDevices, &st.PeakConcurrent, &st.CreatedAt)
		if err != nil {
			return nil, err
		}
		stats = append(stats, st)
	}
	return stats, rows.Err()
}

// GetTodayStats 获取完整的今日统计（从数据库）
func (s *StatsStore) GetTodayStats() (*model.TodayStats, error) {
	today := time.Now()
	todayDate := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, today.Location())

	stats := &model.TodayStats{}
	err := s.db.QueryRow(`
		SELECT
			COALESCE(connections, 0),
			COALESCE(chats, 0),
			COALESCE(chat_started, 0),
			COALESCE(chat_failed, 0),
			COALESCE(unique_devices, 0),
			COALESCE(peak_concurrent, 0)
		FROM stats_daily WHERE date = ?
	`, todayDate).Scan(
		&stats.Connections,
		&stats.Chats,
		&stats.ChatStarted,
		&stats.ChatFailed,
		&stats.UniqueDevices,
		&stats.PeakConcurrent,
	)

	if err == sql.ErrNoRows {
		return stats, nil
	}
	return stats, err
}

// AddTodayDevice 添加今日设备（去重）
func (s *StatsStore) AddTodayDevice(date time.Time, deviceID string) error {
	date = time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, date.Location())
	_, err := s.db.Exec(`
		INSERT OR IGNORE INTO stats_today_devices (date, device_id) VALUES (?, ?)
	`, date, deviceID)
	return err
}

// GetTodayDevices 获取今日设备列表
func (s *StatsStore) GetTodayDevices(date time.Time) ([]string, error) {
	date = time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, date.Location())

	rows, err := s.db.Query(`
		SELECT device_id FROM stats_today_devices WHERE date = ?
	`, date)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var devices []string
	for rows.Next() {
		var deviceID string
		if err := rows.Scan(&deviceID); err != nil {
			return nil, err
		}
		devices = append(devices, deviceID)
	}
	return devices, rows.Err()
}

// SyncTodayDevices 同步今日设备数到 stats_daily
func (s *StatsStore) SyncTodayDevices(date time.Time) error {
	date = time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, date.Location())

	_, err := s.db.Exec(`
		INSERT INTO stats_daily (date, unique_devices)
		VALUES (?, (SELECT COUNT(DISTINCT device_id) FROM stats_today_devices WHERE date = ?))
		ON CONFLICT(date) DO UPDATE SET unique_devices = excluded.unique_devices
	`, date, date)
	return err
}

// SaveState 保存服务状态
func (s *StatsStore) SaveState(key string, value interface{}) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}

	_, err = s.db.Exec(`
		INSERT INTO stats_state (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = CURRENT_TIMESTAMP
	`, key, string(data))
	return err
}

// LoadState 加载服务状态
func (s *StatsStore) LoadState(key string, dest interface{}) error {
	var data string
	err := s.db.QueryRow(`SELECT value FROM stats_state WHERE key = ?`, key).Scan(&data)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil // 没有找到数据，不算错误
		}
		return err
	}
	return json.Unmarshal([]byte(data), dest)
}

// CleanupOldStats 清理旧统计数据
func (s *StatsStore) CleanupOldStats(hourlyRetention, dailyRetention int) error {
	// 清理小时级数据
	hourlyThreshold := time.Now().Add(-time.Duration(hourlyRetention) * time.Hour)
	if _, err := s.db.Exec("DELETE FROM stats_hourly WHERE hour < ?", hourlyThreshold); err != nil {
		return err
	}

	// 清理日级数据
	dailyThreshold := time.Now().AddDate(0, 0, -dailyRetention)
	_, err := s.db.Exec("DELETE FROM stats_daily WHERE date < ?", dailyThreshold)
	if err != nil {
		return err
	}

	// 清理设备去重数据（保留30天）
	deviceThreshold := time.Now().AddDate(0, 0, -30)
	_, err = s.db.Exec("DELETE FROM stats_today_devices WHERE date < ?", deviceThreshold)
	return err
}
