package handler

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/store"
)

// AuditHandler 审计日志处理器
type AuditHandler struct {
	auditStore *store.AuditStore
}

// NewAuditHandler 创建审计日志处理器
func NewAuditHandler(auditStore *store.AuditStore) *AuditHandler {
	return &AuditHandler{auditStore: auditStore}
}

// List 获取审计日志列表
func (h *AuditHandler) List(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		w.Write([]byte(`{"error":"method not allowed"}`))
		return
	}

	// 解析分页参数
	query := r.URL.Query()
	page := parseInt(query.Get("page"), 1)
	limit := parseInt(query.Get("limit"), 20)
	if page <= 0 {
		page = 1
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}

	logs, total, err := h.auditStore.List(page, limit)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte(`{"error":"internal server error"}`))
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"logs":  logs,
		"total": total,
		"page":  page,
		"limit": limit,
	})
}

func parseInt(s string, def int) int {
	if s == "" {
		return def
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return v
}
