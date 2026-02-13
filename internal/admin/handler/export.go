package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/model"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/service"
)

// ExportHandler 导出处理器
type ExportHandler struct {
	exportSvc *service.ExportService
	exportDir string
}

// NewExportHandler 创建导出处理器
func NewExportHandler(exportSvc *service.ExportService, exportDir string) *ExportHandler {
	return &ExportHandler{
		exportSvc: exportSvc,
		exportDir: exportDir,
	}
}

// Export 触发数据导出
func (h *ExportHandler) Export(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	var req model.ExportRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid request body"}`, http.StatusBadRequest)
		return
	}

	// 验证导出类型和格式
	if req.Type == "" || req.Format == "" {
		http.Error(w, `{"error":"type and format are required"}`, http.StatusBadRequest)
		return
	}

	// 执行导出
	response, err := h.exportSvc.Export(&req)
	if err != nil {
		http.Error(w, fmt.Sprintf(`{"error":"%s"}`, err.Error()), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}

// Download 下载导出文件
func (h *ExportHandler) Download(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	// 从URL路径提取文件名
	pathParts := strings.Split(r.URL.Path, "/")
	if len(pathParts) < 5 {
		http.Error(w, `{"error":"invalid path"}`, http.StatusBadRequest)
		return
	}

	filename := pathParts[4] // /admin/export/download/{filename}

	// 验证文件名（防止路径遍历攻击）
	if strings.Contains(filename, "..") || strings.Contains(filename, "/") {
		http.Error(w, `{"error":"invalid filename"}`, http.StatusBadRequest)
		return
	}

	// 构建完整路径
	filepath := filepath.Join(h.exportDir, filename)

	// 检查文件是否存在
	info, err := os.Stat(filepath)
	if os.IsNotExist(err) {
		http.Error(w, `{"error":"file not found"}`, http.StatusNotFound)
		return
	}

	if err != nil {
		http.Error(w, `{"error":"internal server error"}`, http.StatusInternalServerError)
		return
	}

	// 检查是否为文件（而不是目录）
	if info.IsDir() {
		http.Error(w, `{"error":"not a file"}`, http.StatusBadRequest)
		return
	}

	// 设置响应头
	w.Header().Set("Content-Type", getContentType(filename))
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s\"", filename))
	w.Header().Set("Content-Length", fmt.Sprintf("%d", info.Size()))

	// 发送文件
	http.ServeFile(w, r, filepath)
}

// getContentType 根据文件扩展名获取内容类型
func getContentType(filename string) string {
	ext := strings.ToLower(filepath.Ext(filename))
	switch ext {
	case ".csv":
		return "text/csv"
	case ".json":
		return "application/json"
	case ".pdf":
		return "application/pdf"
	default:
		return "application/octet-stream"
	}
}