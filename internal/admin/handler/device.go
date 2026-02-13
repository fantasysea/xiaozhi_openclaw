package handler

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/service"
)

// DeviceHandler 设备处理器
type DeviceHandler struct {
	deviceSvc *service.DeviceService
}

// NewDeviceHandler 创建设备处理器
func NewDeviceHandler(deviceSvc *service.DeviceService) *DeviceHandler {
	return &DeviceHandler{deviceSvc: deviceSvc}
}

// List 获取设备列表
func (h *DeviceHandler) List(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	// 解析分页参数
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit < 1 || limit > 100 {
		limit = 20
	}

	// 解析筛选参数
	onlineOnly := r.URL.Query().Get("online") == "true"

	response, err := h.deviceSvc.List(page, limit, onlineOnly)
	if err != nil {
		http.Error(w, `{"error":"internal server error"}`, http.StatusInternalServerError)
		return
	}

	json.NewEncoder(w).Encode(response)
}

// Get 获取设备详情
func (h *DeviceHandler) Get(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	deviceID := extractDeviceID(r.URL.Path)
	if deviceID == "" {
		http.Error(w, `{"error":"device id required"}`, http.StatusBadRequest)
		return
	}

	device, err := h.deviceSvc.Get(deviceID)
	if err != nil {
		http.Error(w, `{"error":"device not found"}`, http.StatusNotFound)
		return
	}

	json.NewEncoder(w).Encode(device)
}

// GetStats 获取设备统计
func (h *DeviceHandler) GetStats(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	onlineCount, err := h.deviceSvc.GetOnlineCount()
	if err != nil {
		http.Error(w, `{"error":"internal server error"}`, http.StatusInternalServerError)
		return
	}

	json.NewEncoder(w).Encode(map[string]interface{}{
		"online_devices": onlineCount,
	})
}

// UpdateOnlineStatus 更新设备在线状态
func (h *DeviceHandler) UpdateOnlineStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		DeviceID string `json:"device_id"`
		IsOnline bool   `json:"is_online"`
	}

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid request body"}`, http.StatusBadRequest)
		return
	}

	if req.DeviceID == "" {
		http.Error(w, `{"error":"device_id required"}`, http.StatusBadRequest)
		return
	}

	if err := h.deviceSvc.UpdateOnlineStatus(req.DeviceID, req.IsOnline); err != nil {
		http.Error(w, `{"error":"internal server error"}`, http.StatusInternalServerError)
		return
	}

	json.NewEncoder(w).Encode(map[string]string{"message": "status updated"})
}

// extractDeviceID 从路径提取设备ID
func extractDeviceID(path string) string {
	// /admin/devices/{id}
	path = trimPrefix(path, "/admin/devices/")
	path = trimSuffix(path, "/")
	return path
}

func trimPrefix(s, prefix string) string {
	if len(s) >= len(prefix) && s[:len(prefix)] == prefix {
		return s[len(prefix):]
	}
	return s
}

func trimSuffix(s, suffix string) string {
	if len(s) >= len(suffix) && s[len(s)-len(suffix):] == suffix {
		return s[:len(s)-len(suffix)]
	}
	return s
}
