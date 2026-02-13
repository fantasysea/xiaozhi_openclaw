package handler

import (
	"encoding/json"
	"net/http"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/service"
)

// StatsProvider 统计数据提供者
type StatsProvider interface {
	GetCurrentConnections() int64
	GetMaxConnections() int64
	GetUniqueIPCount() int
}

// StatsHandler 统计处理器
type StatsHandler struct {
	statsSvc *service.StatsService
	provider StatsProvider
}

// NewStatsHandler 创建统计处理器
func NewStatsHandler(statsSvc *service.StatsService, provider StatsProvider) *StatsHandler {
	return &StatsHandler{
		statsSvc: statsSvc,
		provider: provider,
	}
}

// Realtime 获取实时统计
func (h *StatsHandler) Realtime(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	stats := h.statsSvc.GetRealtimeStats(
		h.provider.GetMaxConnections(),
		int64(h.provider.GetUniqueIPCount()),
	)

	json.NewEncoder(w).Encode(stats)
}

// Hourly 获取小时级统计
func (h *StatsHandler) Hourly(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	data, err := h.statsSvc.GetHourlyStats()
	if err != nil {
		http.Error(w, `{"error":"internal server error"}`, http.StatusInternalServerError)
		return
	}

	json.NewEncoder(w).Encode(map[string]interface{}{"data": data})
}

// Daily 获取日级统计
func (h *StatsHandler) Daily(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	data, err := h.statsSvc.GetDailyStats()
	if err != nil {
		http.Error(w, `{"error":"internal server error"}`, http.StatusInternalServerError)
		return
	}

	json.NewEncoder(w).Encode(map[string]interface{}{"data": data})
}
