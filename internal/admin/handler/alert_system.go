package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/model"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/service"
)

// AlertHandler 告警处理器
type AlertHandler struct {
	alertSvc *service.AlertService
}

// NewAlertHandler 创建告警处理器
func NewAlertHandler(alertSvc *service.AlertService) *AlertHandler {
	return &AlertHandler{
		alertSvc: alertSvc,
	}
}

// List 获取告警列表
func (h *AlertHandler) List(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	page := 1
	if p := r.URL.Query().Get("page"); p != "" {
		if v, err := strconv.Atoi(p); err == nil && v > 0 {
			page = v
		}
	}

	limit := 20
	if l := r.URL.Query().Get("limit"); l != "" {
		if v, err := strconv.Atoi(l); err == nil && v > 0 {
			if v > 100 {
				v = 100 // 限制最大数量
			}
			limit = v
		}
	}

	var status, alertType, severity, target *string
	if s := r.URL.Query().Get("status"); s != "" {
		status = &s
	}
	if t := r.URL.Query().Get("type"); t != "" {
		alertType = &t
	}
	if s := r.URL.Query().Get("severity"); s != "" {
		severity = &s
	}
	if t := r.URL.Query().Get("target"); t != "" {
		target = &t
	}

	alerts, err := h.alertSvc.List(page, limit, status, alertType, severity, target)
	if err != nil {
		http.Error(w, `{"error":"internal server error"}`, http.StatusInternalServerError)
		return
	}

	// 获取总数用于分页信息
	counts, err := h.alertSvc.CountByStatus()
	if err != nil {
		http.Error(w, `{"error":"internal server error"}`, http.StatusInternalServerError)
		return
	}

	var total int64
	for _, count := range counts {
		total += count
	}

	response := map[string]interface{}{
		"alerts": alerts,
		"pagination": map[string]interface{}{
			"page":  page,
			"limit": limit,
			"total": total,
			"pages": (total + int64(limit) - 1) / int64(limit),
		},
		"counts": counts,
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}

// Get 获取单个告警
func (h *AlertHandler) Get(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	// 从URL路径提取ID
	var id int64
	_, _ = fmt.Sscanf(r.URL.Path, "/admin/alerts/%d", &id)

	alert, err := h.alertSvc.GetByID(id)
	if err != nil {
		http.Error(w, `{"error":"internal server error"}`, http.StatusInternalServerError)
		return
	}

	if alert == nil {
		http.Error(w, `{"error":"alert not found"}`, http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(alert)
}

// Update 更新告警状态
func (h *AlertHandler) Update(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut && r.Method != http.MethodPatch {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	// 从URL路径提取ID
	var id int64
	_, _ = fmt.Sscanf(r.URL.Path, "/admin/alerts/%d", &id)

	var req model.UpdateAlertRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid request body"}`, http.StatusBadRequest)
		return
	}

	if req.Status == nil {
		http.Error(w, `{"error":"status is required"}`, http.StatusBadRequest)
		return
	}

	if err := h.alertSvc.UpdateStatus(id, *req.Status); err != nil {
		http.Error(w, `{"error":"internal server error"}`, http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"message": "alert updated successfully"})
}

// SystemHandler 系统监控处理器
type SystemHandler struct {
	systemSvc *service.SystemService
}

// NewSystemHandler 创建系统监控处理器
func NewSystemHandler(systemSvc *service.SystemService) *SystemHandler {
	return &SystemHandler{
		systemSvc: systemSvc,
	}
}

// GetStats 获取系统统计信息
func (h *SystemHandler) GetStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	stats, err := h.systemSvc.GetSystemStats()
	if err != nil {
		http.Error(w, `{"error":"failed to get system stats"}`, http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(stats)
}

// GetHealth 获取系统健康状态
func (h *SystemHandler) GetHealth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	health := h.systemSvc.GetSystemHealth()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(health)
}

// ValidateResource 验证系统资源
func (h *SystemHandler) ValidateResource(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	err := h.systemSvc.ValidateSystemResource()
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"healthy": false,
			"error":   err.Error(),
		})
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"healthy": true,
		"message": "system resources are sufficient",
	})
}