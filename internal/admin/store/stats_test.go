package store

import (
	"testing"
	"time"
)

func TestStatsStore_IncrementHourly(t *testing.T) {
	s, cleanup := setupTestStore(t)
	defer cleanup()

	statsStore := NewStatsStore(s.DB())
	now := time.Now()

	// 第一次增加
	err := statsStore.IncrementHourly(now, 1, 0, 5)
	if err != nil {
		t.Fatal(err)
	}

	// 验证
	stats, err := statsStore.GetHourlyStats(1)
	if err != nil {
		t.Fatal(err)
	}
	if len(stats) != 1 {
		t.Fatal("expected 1 record")
	}
	if stats[0].Connections != 1 || stats[0].Chats != 5 {
		t.Errorf("expected 1 connection and 5 chats, got %d and %d", stats[0].Connections, stats[0].Chats)
	}

	// 第二次增加 (Update)
	err = statsStore.IncrementHourly(now, 2, 1, 3)
	if err != nil {
		t.Fatal(err)
	}

	// 验证累加结果
	stats, err = statsStore.GetHourlyStats(1)
	if err != nil {
		t.Fatal(err)
	}
	if stats[0].Connections != 3 { // 1 + 2
		t.Errorf("expected 3 connections, got %d", stats[0].Connections)
	}
	if stats[0].Disconnections != 1 { // 0 + 1
		t.Errorf("expected 1 disconnection, got %d", stats[0].Disconnections)
	}
	if stats[0].Chats != 8 { // 5 + 3
		t.Errorf("expected 8 chats, got %d", stats[0].Chats)
	}
}

func TestStatsStore_UpdateHourlyDevices(t *testing.T) {
	s, cleanup := setupTestStore(t)
	defer cleanup()

	statsStore := NewStatsStore(s.DB())
	now := time.Now()

	// 先创建记录
	err := statsStore.IncrementHourly(now, 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}

	// 更新设备数
	err = statsStore.UpdateHourlyDevices(now, 100)
	if err != nil {
		t.Fatal(err)
	}

	// 验证
	stats, err := statsStore.GetHourlyStats(1)
	if err != nil {
		t.Fatal(err)
	}
	if stats[0].UniqueDevices != 100 {
		t.Errorf("expected 100 devices, got %d", stats[0].UniqueDevices)
	}
}

func TestStatsStore_IncrementDaily(t *testing.T) {
	s, cleanup := setupTestStore(t)
	defer cleanup()

	statsStore := NewStatsStore(s.DB())
	today := time.Now()

	// 第一次增加
	err := statsStore.IncrementDaily(today, 10, 5, 50)
	if err != nil {
		t.Fatal(err)
	}

	// 验证
	stats, err := statsStore.GetDailyStats(1)
	if err != nil {
		t.Fatal(err)
	}
	if len(stats) != 1 {
		t.Fatal("expected 1 record")
	}
	if stats[0].Connections != 10 || stats[0].Chats != 50 {
		t.Errorf("expected 10 connections and 50 chats, got %d and %d", stats[0].Connections, stats[0].Chats)
	}

	// 第二次增加
	err = statsStore.IncrementDaily(today, 5, 2, 10)
	if err != nil {
		t.Fatal(err)
	}

	// 验证累加结果
	stats, err = statsStore.GetDailyStats(1)
	if err != nil {
		t.Fatal(err)
	}
	if stats[0].Connections != 15 {
		t.Errorf("expected 15 connections, got %d", stats[0].Connections)
	}
}

func TestStatsStore_UpdateDailyPeak(t *testing.T) {
	s, cleanup := setupTestStore(t)
	defer cleanup()

	statsStore := NewStatsStore(s.DB())
	today := time.Now()

	// 先创建记录
	err := statsStore.IncrementDaily(today, 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}

	// 更新峰值
	err = statsStore.UpdateDailyPeak(today, 50)
	if err != nil {
		t.Fatal(err)
	}

	// 再次更新（应该取最大值）
	err = statsStore.UpdateDailyPeak(today, 30) // 比 50 小，应该忽略
	if err != nil {
		t.Fatal(err)
	}

	err = statsStore.UpdateDailyPeak(today, 80) // 比 50 大，应该更新
	if err != nil {
		t.Fatal(err)
	}

	// 验证
	stats, err := statsStore.GetDailyStats(1)
	if err != nil {
		t.Fatal(err)
	}
	if stats[0].PeakConcurrent != 80 {
		t.Errorf("expected peak concurrent 80, got %d", stats[0].PeakConcurrent)
	}
}

func TestStatsStore_GetTodayStats(t *testing.T) {
	s, cleanup := setupTestStore(t)
	defer cleanup()

	statsStore := NewStatsStore(s.DB())
	today := time.Now()

	// 增加一些数据
	err := statsStore.IncrementDaily(today, 100, 50, 200)
	if err != nil {
		t.Fatal(err)
	}

	// 获取今日统计
	stats, err := statsStore.GetTodayStats()
	if err != nil {
		t.Fatal(err)
	}

	if stats.Connections != 100 {
		t.Errorf("expected 100 connections, got %d", stats.Connections)
	}
	if stats.Chats != 200 {
		t.Errorf("expected 200 chats, got %d", stats.Chats)
	}
}

func TestStatsStore_CleanupOldStats(t *testing.T) {
	s, cleanup := setupTestStore(t)
	defer cleanup()

	statsStore := NewStatsStore(s.DB())

	// 插入旧数据 (25 小时前)
	oldHour := time.Now().Add(-25 * time.Hour)
	err := statsStore.IncrementHourly(oldHour, 1, 1, 1)
	if err != nil {
		t.Fatal(err)
	}

	// 插入新数据
	newHour := time.Now()
	err = statsStore.IncrementHourly(newHour, 1, 1, 1)
	if err != nil {
		t.Fatal(err)
	}

	// 清理 24 小时前的数据
	err = statsStore.CleanupOldStats(24, 7)
	if err != nil {
		t.Fatal(err)
	}

	// 验证
	stats, err := statsStore.GetHourlyStats(48) // 取最近 48 小时
	if err != nil {
		t.Fatal(err)
	}

	// 这里要注意 GetHourlyStats 的实现是 WHERE hour >= ?
	// 所以如果旧数据被删除了，它肯定查不到。如果没被删除且我们在时间范围内查，它应该在。
	// 但 Cleanup 删除的是 hour < threshold。

	// 我们用 GetHourlyStats(48) 会查到所有保留下来的且在48小时内的数据
	// 期望只有 1 条 (newHour)
	if len(stats) != 1 {
		t.Errorf("expected 1 record after cleanup, got %d", len(stats))
	}
}
