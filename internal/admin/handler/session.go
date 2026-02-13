package handler

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/middleware"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/model"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/store"
)

// SessionProvider 会话数据提供者接口
type SessionProvider interface {
	GetAllSessions() []model.SessionInfo
	GetSession(sessionID string) (*model.SessionInfo, bool)
	DisconnectSession(sessionID string) error
}

// SessionHandler 会话处理器
type SessionHandler struct {
	provider   SessionProvider
	auditStore *store.AuditStore
}

// NewSessionHandler 创建会话处理器
func NewSessionHandler(provider SessionProvider, auditStore *store.AuditStore) *SessionHandler {
	return &SessionHandler{
		provider:   provider,
		auditStore: auditStore,
	}
}

// List 获取会话列表
func (h *SessionHandler) List(w http.ResponseWriter, r *http.Request) {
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
	deviceID := r.URL.Query().Get("device_id")

	// 获取所有会话
	sessions := h.provider.GetAllSessions()

	// 过滤
	if deviceID != "" {
		filtered := make([]model.SessionInfo, 0)
		for _, s := range sessions {
			if s.DeviceID == deviceID {
				filtered = append(filtered, s)
			}
		}
		sessions = filtered
	}

	// 计算空闲时间
	now := time.Now()
	for i := range sessions {
		sessions[i].IdleSeconds = int64(now.Sub(sessions[i].LastActiveAt).Seconds())
	}

	// 分页
	total := int64(len(sessions))
	start := (page - 1) * limit
	end := start + limit
	if start > len(sessions) {
		start = len(sessions)
	}
	if end > len(sessions) {
		end = len(sessions)
	}

	json.NewEncoder(w).Encode(model.SessionListResponse{
		Total:    total,
		Page:     page,
		Limit:    limit,
		Sessions: sessions[start:end],
	})
}

// Get 获取会话详情
func (h *SessionHandler) Get(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	sessionID := extractSessionID(r.URL.Path)
	if sessionID == "" {
		http.Error(w, `{"error":"session id required"}`, http.StatusBadRequest)
		return
	}

	session, ok := h.provider.GetSession(sessionID)
	if !ok {
		http.Error(w, `{"error":"session not found"}`, http.StatusNotFound)
		return
	}

	session.IdleSeconds = int64(time.Since(session.LastActiveAt).Seconds())
	json.NewEncoder(w).Encode(session)
}

// Disconnect 断开会话
func (h *SessionHandler) Disconnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	// 从路径提取 session ID: /admin/sessions/{id}/disconnect
	path := r.URL.Path
	path = strings.TrimPrefix(path, "/admin/sessions/")
	path = strings.TrimSuffix(path, "/disconnect")
	sessionID := path

	if sessionID == "" {
		http.Error(w, `{"error":"session id required"}`, http.StatusBadRequest)
		return
	}

	if err := h.provider.DisconnectSession(sessionID); err != nil {
		http.Error(w, `{"error":"session not found"}`, http.StatusNotFound)
		return
	}

	// 记录审计日志
	ctx := r.Context()
	userID := middleware.GetUserID(ctx)
	username := middleware.GetUsername(ctx)
	clientIP := getClientIP(r)
	h.auditStore.Log(userID, username, model.AuditActionDisconnectSession, sessionID, "", clientIP)

	json.NewEncoder(w).Encode(map[string]string{"message": "session disconnected"})
}

// extractSessionID 从路径提取 session ID
func extractSessionID(path string) string {
	// /admin/sessions/{id}
	path = strings.TrimPrefix(path, "/admin/sessions/")
	path = strings.TrimSuffix(path, "/")
	return path
}
