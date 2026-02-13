package service

import (
	"bytes"
	"encoding/json"
	"net/http"
	"time"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/config"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/pkg/logger"

	"go.uber.org/zap"
)

// ChatReporter 聊天日志上报服务
type ChatReporter struct {
	enabled        bool
	baseURL        string
	path           string
	saveMemoryPath string
	client         *http.Client
}

// ChatReportRequest 聊天日志上报请求
type ChatReportRequest struct {
	MacAddress string `json:"macAddress"` // 设备MAC地址
	SessionID  string `json:"sessionId"`  // 会话ID
	ChatType   int    `json:"chatType"`   // 消息类型：1-用户消息，2-智能体回复
	Content    string `json:"content"`    // 聊天内容
	ReportTime int64  `json:"reportTime"` // 上报时间戳（秒级）
}

// SaveMemoryRequest 会话结束保存请求
type SaveMemoryRequest struct {
	SummaryMemory string `json:"summaryMemory"` // 会话摘要（暂时为空）
}

// NewChatReporter 创建聊天日志上报服务
func NewChatReporter(cfg config.ChatReportConfig) *ChatReporter {
	return &ChatReporter{
		enabled:        cfg.Enabled,
		baseURL:        cfg.BaseURL,
		path:           cfg.Path,
		saveMemoryPath: cfg.SaveMemoryPath,
		client: &http.Client{
			Timeout: cfg.Timeout,
		},
	}
}

// Report 上报聊天日志
// role: "user" 或 "assistant"
func (r *ChatReporter) Report(macAddress, sessionID, role, content string) {
	if !r.enabled {
		return
	}

	if r.baseURL == "" {
		logger.Warn("chat report base URL not configured")
		return
	}

	// 转换角色为 chatType
	chatType := 1 // 默认用户消息
	if role == "assistant" {
		chatType = 2 // 智能体回复
	}

	req := ChatReportRequest{
		MacAddress: macAddress,
		SessionID:  sessionID,
		ChatType:   chatType,
		Content:    content,
		ReportTime: time.Now().Unix(),
	}

	// 异步上报，不阻塞主流程
	go r.doReport(req)
}

func (r *ChatReporter) doReport(req ChatReportRequest) {
	url := r.baseURL + r.path

	body, err := json.Marshal(req)
	if err != nil {
		logger.Error("failed to marshal chat report request",
			zap.Error(err))
		return
	}

	httpReq, err := http.NewRequest("POST", url, bytes.NewReader(body))
	if err != nil {
		logger.Error("failed to create chat report request",
			zap.Error(err))
		return
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := r.client.Do(httpReq)
	if err != nil {
		logger.Error("failed to send chat report",
			zap.String("url", url),
			zap.Error(err))
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		logger.Warn("chat report response not OK",
			zap.String("url", url),
			zap.Int("status_code", resp.StatusCode))
		return
	}

	logger.Debug("chat report sent successfully",
		zap.String("mac_address", req.MacAddress),
		zap.String("session_id", req.SessionID),
		zap.Int("chat_type", req.ChatType),
		zap.String("content_preview", truncateString(req.Content, 50)))
}

// truncateString 截断字符串
func truncateString(s string, maxLen int) string {
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return string(runes[:maxLen]) + "..."
}

// SaveMemory 会话结束时调用 saveMemory 接口
// deviceID: 设备MAC地址
func (r *ChatReporter) SaveMemory(deviceID string) {
	if !r.enabled {
		return
	}

	if r.baseURL == "" {
		logger.Warn("chat report base URL not configured")
		return
	}

	req := SaveMemoryRequest{
		SummaryMemory: "", // 暂时为空
	}

	// 异步上报，不阻塞主流程
	go r.doSaveMemory(deviceID, req)
}

func (r *ChatReporter) doSaveMemory(deviceID string, req SaveMemoryRequest) {
	// PUT /xiaozhi/agent/saveMemory/{device_id}
	url := r.baseURL + r.saveMemoryPath + deviceID

	body, err := json.Marshal(req)
	if err != nil {
		logger.Error("failed to marshal save memory request",
			zap.Error(err))
		return
	}

	httpReq, err := http.NewRequest("PUT", url, bytes.NewReader(body))
	if err != nil {
		logger.Error("failed to create save memory request",
			zap.Error(err))
		return
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := r.client.Do(httpReq)
	if err != nil {
		logger.Error("failed to send save memory request",
			zap.String("url", url),
			zap.Error(err))
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		logger.Warn("save memory response not OK",
			zap.String("url", url),
			zap.Int("status_code", resp.StatusCode))
		return
	}

	logger.Info("save memory request sent successfully",
		zap.String("device_id", deviceID),
		zap.String("url", url))
}
