package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gorilla/websocket"
	"go.uber.org/zap"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/audio"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/config"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/coze"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/mcp"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/middleware"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/openclaw"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/protocol"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/service"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/session"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/pkg/logger"
)

// Server WebSocket服务器
type Server struct {
	cfg            *config.Config
	upgrader       websocket.Upgrader
	sessionManager *session.Manager
	httpServer     *http.Server
	wg             sync.WaitGroup
	cleanupTicker  *time.Ticker  // 定时清理任务
	cleanupDone    chan struct{} // 清理任务停止信号

	// 中间件
	connMonitor *middleware.ConnectionMonitor // 连接数监控

	// 服务
	chatReporter  *service.ChatReporter // 聊天日志上报
	promptFetcher *service.PromptFetcher

	// Admin 系统
	adminPlugin   *admin.Plugin  // 管理系统插件
	adminEventBus admin.EventBus // 事件总线
}

// New 创建服务器
func New(cfg *config.Config) *Server {
	// 创建连接监控器
	alertThreshold := cfg.Server.ConnectionAlertThreshold
	if alertThreshold <= 0 {
		alertThreshold = 0.8 // 默认 80%
	}
	connMonitor := middleware.NewConnectionMonitor(cfg.Server.MaxConnections, alertThreshold)

	// 设置告警回调（可以发送到监控系统）
	connMonitor.SetAlertCallback(func(current, max int64) {
		logger.Error("🚨 CRITICAL: Connection count alert!",
			zap.Int64("current", current),
			zap.Int64("max", max),
			zap.Float64("percentage", float64(current)/float64(max)*100))
		// TODO: 可以在这里发送告警到监控系统（如 Prometheus, Slack, 钉钉等）
	})

	// 创建聊天日志上报服务
	chatReporter := service.NewChatReporter(cfg.ChatReport)
	if cfg.ChatReport.Enabled {
		logger.Info("📤 Chat reporter enabled",
			zap.String("base_url", cfg.ChatReport.BaseURL),
			zap.String("path", cfg.ChatReport.Path))
	}

	promptFetcher := service.NewPromptFetcher(cfg.Prompt)
	if cfg.Prompt.BaseURL != "" {
		logger.Info("🧩 Prompt fetcher enabled",
			zap.String("base_url", cfg.Prompt.BaseURL),
			zap.String("path", cfg.Prompt.Path))
	}

	s := &Server{
		cfg: cfg,
		upgrader: websocket.Upgrader{
			ReadBufferSize:  cfg.Server.ReadBufferSize,
			WriteBufferSize: cfg.Server.WriteBufferSize,
			CheckOrigin: func(r *http.Request) bool {
				return true // 允许所有来源
			},
		},
		sessionManager: session.NewManager(cfg),
		connMonitor:    connMonitor,
		chatReporter:   chatReporter,
		promptFetcher:  promptFetcher,
	}

	// 初始化 Admin 系统（如果启用）
	if cfg.Admin.Enabled {
		s.initAdmin()
	} else {
		// 使用空事件总线
		s.adminEventBus = admin.NewNoopEventBus()
	}

	return s
}

// Start 启动服务器
func (s *Server) Start() error {
	mux := http.NewServeMux()
	// WebSocket路由 - 支持多种路径
	mux.HandleFunc("/", s.handleWebSocket)
	mux.HandleFunc("/xiaozhi/v1/", s.handleWebSocket) // 兼容Web测试页面
	// OTA接口
	mux.HandleFunc("/xiaozhi/ota/", s.handleOTA)
	// 健康检查和指标
	mux.HandleFunc("/health", s.handleHealth)
	mux.HandleFunc("/metrics", s.handleMetrics)
	// 提醒触发接口
	mux.HandleFunc("/api/reminder/trigger", s.handleReminderTrigger)

	addr := fmt.Sprintf("%s:%d", s.cfg.Server.Host, s.cfg.Server.Port)
	s.httpServer = &http.Server{
		Addr:         addr,
		Handler:      corsMiddleware(mux), // 添加CORS支持
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 30 * time.Second,
	}

	// 启动定时清理任务
	s.cleanupDone = make(chan struct{})
	s.cleanupTicker = time.NewTicker(s.cfg.Server.CleanupInterval)
	go s.cleanupLoop()

	logger.Info("starting server",
		zap.String("addr", addr),
		zap.Duration("mic_auto_stop_timeout", s.cfg.Server.MicAutoStopTimeout),
		zap.Duration("coze_idle_timeout", s.cfg.Coze.IdleTimeout))
	return s.httpServer.ListenAndServe()
}

// cleanupLoop 定时清理不活跃会话和处理待执行的 SaveMemory
func (s *Server) cleanupLoop() {
	// 会话不活跃超时（从配置读取）
	inactiveTimeout := s.cfg.Server.SessionInactiveTimeout
	if inactiveTimeout <= 0 {
		inactiveTimeout = 2 * time.Minute // 默认 2 分钟
	}

	for {
		select {
		case <-s.cleanupDone:
			return
		case <-s.cleanupTicker.C:
			// 1. 清理不活跃会话
			before := s.sessionManager.Count()
			s.sessionManager.CleanupInactive(inactiveTimeout)
			after := s.sessionManager.Count()
			if before != after {
				logger.Info("cleaned up inactive sessions",
					zap.Int("before", before),
					zap.Int("after", after),
					zap.Int("cleaned", before-after))
			}

			// 2. 处理待执行的 SaveMemory 任务
			s.processPendingSaveMemory()
		}
	}
}

// processPendingSaveMemory 处理待执行的 SaveMemory 任务
func (s *Server) processPendingSaveMemory() {
	if s.chatReporter == nil {
		return
	}

	// 获取已超时的待处理任务
	expiredDevices := s.sessionManager.GetExpiredPendingSaveMemory()
	if len(expiredDevices) == 0 {
		return
	}

	logger.Info("found expired pending save memory tasks",
		zap.Int("count", len(expiredDevices)))

	// 处理每个超时任务
	processedDevices := make([]string, 0, len(expiredDevices))
	for _, deviceID := range expiredDevices {
		// 检查设备是否已重新连接
		if s.sessionManager.IsDeviceConnected(deviceID) {
			// 设备已重连，不需要执行 SaveMemory
			logger.Debug("device reconnected, skipping save memory",
				zap.String("device_id", deviceID))
			processedDevices = append(processedDevices, deviceID)
			continue
		}

		// 设备未重连，执行 SaveMemory
		logger.Info("executing delayed save memory for disconnected device",
			zap.String("device_id", deviceID))
		s.chatReporter.SaveMemory(deviceID)

		// 清除会话状态
		s.sessionManager.ClearConversation(deviceID)

		processedDevices = append(processedDevices, deviceID)
	}

	// 从队列中移除已处理的任务
	if len(processedDevices) > 0 {
		s.sessionManager.RemoveExpiredPendingSaveMemory(processedDevices)
	}
}

// Shutdown 优雅关闭服务器
func (s *Server) Shutdown(ctx context.Context) error {
	logger.Info("shutting down server")

	// 停止定时清理任务
	if s.cleanupTicker != nil {
		s.cleanupTicker.Stop()
		close(s.cleanupDone)
	}

	// 关闭 Admin 系统
	if s.adminPlugin != nil && s.adminPlugin.IsRunning() {
		if err := s.adminPlugin.Stop(ctx); err != nil {
			logger.Warn("failed to stop admin system", zap.Error(err))
		}
	}

	// 关闭所有会话
	s.sessionManager.Close()

	// 等待所有处理中的会话完成
	s.wg.Wait()

	return s.httpServer.Shutdown(ctx)
}

// handleHealth 健康检查
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"status":   "ok",
		"sessions": s.sessionManager.Count(),
	})
}

// handleMetrics 指标
func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	// 统计会话信息
	var sessions []map[string]interface{}
	var totalSessions int
	var activeSessions int // 5分钟内有活动的会话
	now := time.Now()

	s.sessionManager.Range(func(sess *session.Session) bool {
		totalSessions++
		if now.Sub(sess.GetLastActiveAt()) < 5*time.Minute {
			activeSessions++
		}
		sessions = append(sessions, map[string]interface{}{
			"session_id":   sess.ID,
			"device_id":    sess.DeviceID,
			"state":        sess.GetState(),
			"created_at":   sess.CreatedAt.Format(time.RFC3339),
			"last_active":  sess.GetLastActiveAt().Format(time.RFC3339),
			"idle_seconds": int(now.Sub(sess.GetLastActiveAt()).Seconds()),
		})
		return true
	})

	json.NewEncoder(w).Encode(map[string]interface{}{
		"total_sessions":  totalSessions,
		"active_sessions": activeSessions,
		"max_connections": s.cfg.Server.MaxConnections,
		"sessions":        sessions,
	})
}

// handleReminderTrigger 触发定时提醒语音播报
func (s *Server) handleReminderTrigger(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if token := s.cfg.Server.ReminderToken; token != "" {
		if r.Header.Get("X-Reminder-Token") != token {
			w.WriteHeader(http.StatusUnauthorized)
			json.NewEncoder(w).Encode(map[string]interface{}{
				"code":    401,
				"message": "unauthorized",
			})
			return
		}
	}

	var req struct {
		DeviceID   string `json:"device_id"`
		Text       string `json:"text"`
		ReminderID uint   `json:"reminder_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"code":    400,
			"message": "invalid request body",
		})
		return
	}

	req.DeviceID = strings.TrimSpace(req.DeviceID)
	req.Text = strings.TrimSpace(req.Text)
	if req.DeviceID == "" || req.Text == "" {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"code":    400,
			"message": "device_id and text are required",
		})
		return
	}

	originalLen := utf8.RuneCountInString(req.Text)
	prompt := formatReminderPrompt(req.Text)
	promptLen := utf8.RuneCountInString(prompt)
	logger.Info("reminder trigger received",
		zap.String("device_id", req.DeviceID),
		zap.Uint("reminder_id", req.ReminderID),
		zap.Int("text_len", originalLen),
		zap.Int("prompt_len", promptLen),
		zap.String("text", req.Text),
		zap.String("prompt", prompt))

	sess, ok := s.sessionManager.GetByDeviceID(req.DeviceID)
	if !ok || sess == nil || sess.IsClosed() {
		logger.Warn("reminder trigger device offline",
			zap.String("device_id", req.DeviceID),
			zap.Uint("reminder_id", req.ReminderID))
		logger.Warn("reminder trigger response",
			zap.Int("status", http.StatusConflict),
			zap.Int("code", 409),
			zap.String("message", "device offline"),
			zap.String("device_id", req.DeviceID),
			zap.Uint("reminder_id", req.ReminderID))
		w.WriteHeader(http.StatusConflict)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"code":    409,
			"message": "device offline",
		})
		return
	}

	cozeClient := sess.GetCozeClient()
	if cozeClient == nil {
		logger.Error("reminder trigger missing coze client",
			zap.String("device_id", req.DeviceID),
			zap.Uint("reminder_id", req.ReminderID))
		logger.Error("reminder trigger response",
			zap.Int("status", http.StatusInternalServerError),
			zap.Int("code", 500),
			zap.String("message", "coze client not available"),
			zap.String("device_id", req.DeviceID),
			zap.Uint("reminder_id", req.ReminderID))
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"code":    500,
			"message": "coze client not available",
		})
		return
	}

	if !cozeClient.IsConnected() {
		logger.Info("reminder trigger reconnecting coze",
			zap.String("device_id", req.DeviceID),
			zap.Uint("reminder_id", req.ReminderID))
		if err := cozeClient.Connect(); err != nil {
			logger.Error("reminder trigger coze reconnect failed",
				zap.String("device_id", req.DeviceID),
				zap.Uint("reminder_id", req.ReminderID),
				zap.Error(err))
			logger.Error("reminder trigger response",
				zap.Int("status", http.StatusServiceUnavailable),
				zap.Int("code", 503),
				zap.String("message", "coze reconnect failed"),
				zap.String("device_id", req.DeviceID),
				zap.Uint("reminder_id", req.ReminderID))
			w.WriteHeader(http.StatusServiceUnavailable)
			json.NewEncoder(w).Encode(map[string]interface{}{
				"code":    503,
				"message": "coze reconnect failed",
			})
			return
		}
	}

	logger.Info("reminder trigger sending to coze",
		zap.String("device_id", req.DeviceID),
		zap.Uint("reminder_id", req.ReminderID))
	if err := cozeClient.InputTextGenerateAudio(prompt); err != nil {
		logger.Error("reminder trigger coze send failed",
			zap.String("device_id", req.DeviceID),
			zap.Uint("reminder_id", req.ReminderID),
			zap.Error(err))
		logger.Error("reminder trigger response",
			zap.Int("status", http.StatusInternalServerError),
			zap.Int("code", 500),
			zap.String("message", "generate audio failed"),
			zap.String("device_id", req.DeviceID),
			zap.Uint("reminder_id", req.ReminderID))
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"code":    500,
			"message": "generate audio failed",
		})
		return
	}
	logger.Info("reminder trigger sent to coze",
		zap.String("device_id", req.DeviceID),
		zap.Uint("reminder_id", req.ReminderID))
	logger.Info("reminder trigger response",
		zap.Int("status", http.StatusOK),
		zap.Int("code", 0),
		zap.String("message", "ok"),
		zap.String("device_id", req.DeviceID),
		zap.Uint("reminder_id", req.ReminderID))

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"code":    0,
		"message": "ok",
	})
}

func formatReminderPrompt(text string) string {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return ""
	}
	prompt := fmt.Sprintf("请你提醒用户：%s", trimmed)
	if !strings.HasSuffix(trimmed, "。") && !strings.HasSuffix(trimmed, "！") && !strings.HasSuffix(trimmed, "？") &&
		!strings.HasSuffix(trimmed, ".") && !strings.HasSuffix(trimmed, "!") && !strings.HasSuffix(trimmed, "?") {
		prompt += "。"
	}
	return prompt
}

// handleOTA 处理OTA请求（用于Web测试页面的设备注册）
func (s *Server) handleOTA(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// 获取设备信息
	deviceID := r.Header.Get("Device-Id")
	clientID := r.Header.Get("Client-Id")

	logger.Info("OTA request received",
		zap.String("device_id", deviceID),
		zap.String("client_id", clientID))

	// 返回OTA响应
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Authorization", "Bearer test-token") // 返回测试token

	// 获取对外暴露的地址，优先使用 PublicHost，否则使用 Host

	publicHost := s.cfg.Server.PublicHost
	if publicHost == "" {
		publicHost = s.cfg.Server.Host
	}

	json.NewEncoder(w).Encode(map[string]interface{}{
		"firmware": map[string]interface{}{
			"url":     "https://res.tangxe.com/ota/1.6.4.bin",
			"version": "1.6.4",
		},
		"websocket": map[string]interface{}{
			"url": fmt.Sprintf("ws://%s:%d/xiaozhi/v1/", publicHost, s.cfg.Server.Port),
		},
	})
}

// corsMiddleware 添加CORS支持
func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, Device-Id, Client-Id, Protocol-Version")
		w.Header().Set("Access-Control-Expose-Headers", "Authorization")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}

		next.ServeHTTP(w, r)
	})
}

// handleWebSocket 处理WebSocket连接
func (s *Server) handleWebSocket(w http.ResponseWriter, r *http.Request) {
	// 获取客户端IP
	clientIP := getClientIP(r)

	// 检查是否是WebSocket升级请求
	if r.Header.Get("Upgrade") != "websocket" {
		// 普通HTTP请求，返回简单响应（包含统计信息）
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"service":             "xiaozhi-server-go",
			"status":              "running",
			"websocket_endpoints": []string{"/", "/xiaozhi/v1/"},
			"stats":               s.connMonitor.GetStats(),
		})
		return
	}

	// 连接数监控
	if !s.connMonitor.OnConnect(clientIP) {
		http.Error(w, "too many connections", http.StatusServiceUnavailable)
		return
	}

	// 注意：不能在这里 defer，因为 handleSession 在另一个 goroutine 中运行
	// defer 会在 handleWebSocket 返回时立即执行，而不是在连接关闭时

	// 获取设备信息 - 优先从Header获取，其次从URL参数获取（兼容Web测试页面）
	deviceID := r.Header.Get("Device-Id")
	if deviceID == "" {
		deviceID = r.URL.Query().Get("device-id")
	}
	clientID := r.Header.Get("Client-Id")
	if clientID == "" {
		clientID = r.URL.Query().Get("client-id")
	}
	protocolVersion := r.Header.Get("Protocol-Version")

	logger.Info("new connection",
		zap.String("device_id", deviceID),
		zap.String("client_id", clientID),
		zap.String("protocol_version", protocolVersion))

	// 升级为WebSocket
	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		logger.Error("failed to upgrade connection", zap.Error(err))
		return
	}

	// 检查同一设备是否已有连接，如果有则踢掉旧连接
	// 这样可以确保同一设备只有一个活跃连接
	if deviceID != "" {
		if oldSess, ok := s.sessionManager.GetByDeviceID(deviceID); ok {
			oldSess.Logger.Info("kicking old session for same device")
			s.sessionManager.Remove(oldSess.ID)
		}
	}

	// 创建会话
	sess := session.NewSession(conn, deviceID, clientID)
	sess.SetClientIP(clientIP) // 设置客户端 IP
	s.sessionManager.Add(sess)

	sess.Logger.Info("session created",
		zap.Int("total_sessions", s.sessionManager.Count()))

	// 启动会话处理
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		// 确保会话结束时更新监控
		defer func() {
			s.connMonitor.OnDisconnect(clientIP)
			// 发布断开事件
			s.publishAdminEvent(admin.EventDeviceDisconnected, sess.ID, sess.DeviceID, clientIP)
		}()
		// 发布连接事件
		s.publishAdminEvent(admin.EventDeviceConnected, sess.ID, sess.DeviceID, clientIP)
		s.handleSession(sess)
	}()
}

// handleSession 处理会话
func (s *Server) handleSession(sess *session.Session) {
	// 根据配置的 LLM 后端选择处理方式
	if s.cfg.Provider == "openclaw" {
		s.handleSessionOpenClaw(sess)
		return
	}

	// === Coze 模式 ===
	// 创建Coze客户端（在 defer 之前创建，确保能被正确关闭）
	cozeClient := coze.NewClient(&s.cfg.Coze)
	cozeClient.SetLogger(sess.Logger) // 设置会话级别日志器
	sess.SetCozeClient(cozeClient)

	// 检查 Redis 中的会话状态，决定是否复用会话以及是否需要 SaveMemory
	checkResult := s.sessionManager.CheckConversationOnConnect(sess.DeviceID)

	// 设备重连，从待处理 SaveMemory 队列中移除（取消之前的延迟任务）
	s.sessionManager.RemovePendingSaveMemory(sess.DeviceID)

	if checkResult.NeedSaveMemory && s.chatReporter != nil {
		// 上一次会话超过重连窗口，需要为之前的会话调用 SaveMemory
		sess.Logger.Info("calling saveMemory for previous session (exceeded reconnect window)")
		s.chatReporter.SaveMemory(sess.DeviceID)
	}
	if checkResult.ShouldReuse {
		sess.Logger.Info("reusing existing conversation from Redis",
			zap.String("conversation_id", checkResult.ConversationID))
		cozeClient.SetConversationID(checkResult.ConversationID)
	}

	// 确保资源清理
	defer func() {
		// 1. 关闭 Coze 连接（重要！防止连接泄漏）
		if cozeClient.IsConnected() {
			sess.Logger.Info("closing Coze connection")
			cozeClient.Close()

			// 如果 Coze 之前已连接，发布断开事件（更新统计数据）
			if sess.IsCozeConnected() {
				s.publishAdminEvent(admin.EventCozeDisconnected, sess.ID, sess.DeviceID, sess.GetClientIP())
				sess.SetCozeConnected(false)
			}
		}

		// 2. 更新 Redis 中的会话状态（设置断开时间）
		// 注意：不在此处调用 SaveMemory，而是在设备重连时根据重连窗口判断
		s.sessionManager.UpdateConversationOnDisconnect(sess.DeviceID, sess.HadConversation())
		sess.Logger.Debug("updated conversation state on disconnect",
			zap.Bool("had_conversation", sess.HadConversation()))

		// 3. 如果有对话，加入待处理 SaveMemory 队列
		// 如果设备在重连窗口内重连，会从队列中移除；否则后台 worker 会执行 SaveMemory
		if sess.HadConversation() {
			reconnectWindow := s.cfg.Redis.ReconnectWindow
			if reconnectWindow <= 0 {
				reconnectWindow = 2 * time.Minute
			}
			executeAt := time.Now().Add(reconnectWindow)
			s.sessionManager.AddPendingSaveMemory(sess.DeviceID, executeAt)
			sess.Logger.Debug("added to pending save memory queue",
				zap.Time("execute_at", executeAt))
		}

		// 4. 从会话管理器移除
		s.sessionManager.Remove(sess.ID)
		sess.SetCozeClient(nil)
		sess.Logger.Info("session ended")
	}()

	conn := sess.GetDeviceConn()

	// 设置读取超时：如果 PongWait 时间内没有收到任何消息，认为连接已断开
	conn.SetReadDeadline(time.Now().Add(s.cfg.Server.PongWait))

	// 设置 Pong 处理器：收到 Pong 后延长读取超时
	conn.SetPongHandler(func(string) error {
		conn.SetReadDeadline(time.Now().Add(s.cfg.Server.PongWait))
		sess.UpdateLastActive()
		// sess.Logger.SampledDebug(200, "received Pong from device")
		return nil
	})

	// 设置Coze事件回调（包含 Coze 断开时的处理）
	setupCozeCallbacks(sess, cozeClient, s.cfg.Server.MicAutoStopTimeout, s.cfg.Coze.IdleTimeout, s.cfg.Coze.DisconnectWithDevice, s.cfg.Coze.MicStopConfirmTimeout, s.cfg.Coze.EnableSTTCallback, s.chatReporter, s.adminEventBus, sess.GetClientIP(), s.sessionManager)

	// 设置 Coze 错误回调：处理 Coze 断开的情况
	cozeClient.SetOnError(func(err error) {
		errMsg := err.Error()
		errLower := strings.ToLower(errMsg)

		// 检查是否是配额限制错误
		isRateLimit := strings.Contains(errLower, "usage limit") ||
			strings.Contains(errLower, "rate limit") ||
			strings.Contains(errLower, "quota") ||
			strings.Contains(errLower, "exceeded")

		sess.Logger.Warn("Coze error received",
			zap.Bool("is_rate_limit", isRateLimit),
			zap.Error(err))

		// 发送错误通知给客户端，包含原始错误信息
		errResp := map[string]interface{}{
			"type":  "error",
			"error": errMsg, // 发送原始错误信息，方便前端匹配
			"code":  "coze_error",
		}
		if isRateLimit {
			errResp["code"] = "rate_limit"
		}
		sess.SendTextToDevice(errResp)
	})

	// 启动发送协程
	go s.sendLoop(sess)

	// 接收消息循环
	for {
		select {
		case <-sess.Context().Done():
			return
		default:
			msgType, data, err := conn.ReadMessage()
			if err != nil {
				if websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
					sess.Logger.Info("device disconnected normally")
					return
				}
				// 超时或其他错误
				sess.Logger.Error("device read error", zap.Error(err))
				return
			}

			// 收到消息，延长读取超时
			conn.SetReadDeadline(time.Now().Add(s.cfg.Server.PongWait))
			sess.UpdateLastActive()

			if msgType == websocket.BinaryMessage {
				// 处理音频数据
				s.handleAudioData(sess, cozeClient, data)
			} else if msgType == websocket.TextMessage {
				// 处理JSON消息
				s.handleTextMessage(sess, cozeClient, data)
			}
		}
	}
}

// sendLoop 发送消息循环
func (s *Server) sendLoop(sess *session.Session) {
	ticker := time.NewTicker(s.cfg.Server.PingInterval)
	defer ticker.Stop()

	for {
		select {
		case <-sess.Context().Done():
			return
		case data, ok := <-sess.GetSendChan():
			if !ok {
				return
			}
			// 使用 Session 的方法发送，统一加锁
			if err := sess.SendBinaryToDevice(data); err != nil {
				logger.Error("write binary message error",
					zap.String("session_id", sess.ID),
					zap.Error(err))
				return
			}
		case <-ticker.C:
			// 使用 Session 的方法发送 Ping，统一加锁
			if err := sess.SendPing(); err != nil {
				logger.Error("ping error",
					zap.String("session_id", sess.ID),
					zap.Error(err))
				return
			}
			// sess.Logger.SampledDebug(200, "sent Ping to device",
			// 	zap.String("session_id", sess.ID),
			// 	zap.String("device_id", sess.DeviceID))
		}
	}
}

// handleAudioData 处理音频数据
func (s *Server) handleAudioData(sess *session.Session, cozeClient *coze.Client, data []byte) {
	// 检查是否正在等待 mic_stop 确认
	// 在等待确认期间，不要重连 Coze，静默丢弃音频
	if sess.IsWaitingMicStopConfirm() {
		// 检查是否超时
		if sess.CheckMicStopConfirmTimeout(s.cfg.Coze.MicStopConfirmTimeout) {
			logger.Info("mic_stop confirm timeout, resuming normal operation",
				zap.String("session_id", sess.ID))
			// 超时后恢复正常操作，继续执行下面的重连逻辑
		} else {
			// 还在等待，静默丢弃音频
			logger.Debug("discarding audio while waiting for mic_stop confirm",
				zap.String("session_id", sess.ID))
			return
		}
	}

	// 检查 Coze 连接状态，如果断开则尝试自动重连
	if !cozeClient.IsConnected() {
		// 尝试重连 Coze（使用节流，避免频繁重连）
		if sess.ShouldAttemptCozeReconnect() {
			logger.Info("Coze disconnected, attempting auto-reconnect",
				zap.String("session_id", sess.ID))
			if err := cozeClient.Connect(); err != nil {
				logger.Error("Coze auto-reconnect failed",
					zap.String("session_id", sess.ID),
					zap.Error(err))
				// 通知设备（限流，避免频繁通知）
				errResp := map[string]interface{}{
					"type":  "error",
					"error": "AI service connection lost, please try again",
				}
				sess.SendTextToDevice(errResp)
				return
			}
			logger.Info("Coze auto-reconnect successful",
				zap.String("session_id", sess.ID))
		} else {
			// 节流期间，静默丢弃音频
			return
		}
	}

	var audioPayload []byte

	// 根据协议版本解析音频数据
	switch sess.ProtocolVersion {
	case 2:
		_, _, _, payload, err := audio.ParseBinaryV2(data)
		if err != nil {
			logger.Error("failed to parse V2 audio", zap.Error(err))
			return
		}
		audioPayload = payload
	case 3:
		_, payload, err := audio.ParseBinaryV3(data)
		if err != nil {
			logger.Error("failed to parse V3 audio", zap.Error(err))
			return
		}
		audioPayload = payload
	default:
		// V1: 直接是音频数据
		audioPayload = data
	}

	// 发送音频到Coze
	if err := cozeClient.SendAudio(audioPayload); err != nil {
		logger.Error("failed to send audio to Coze",
			zap.String("session_id", sess.ID),
			zap.Error(err))
	}
}

// handleTextMessage 处理文本消息
func (s *Server) handleTextMessage(sess *session.Session, cozeClient *coze.Client, data []byte) {
	var baseMsg protocol.XiaozhiBaseMessage
	if err := json.Unmarshal(data, &baseMsg); err != nil {
		logger.Error("failed to parse message", zap.Error(err))
		return
	}

	logger.Debug("received message",
		zap.String("session_id", sess.ID),
		zap.String("type", string(baseMsg.Type)),
		zap.String("data", string(data)))

	switch baseMsg.Type {
	case protocol.XiaozhiMsgHello:
		s.handleHello(sess, cozeClient, data)

	case protocol.XiaozhiMsgListen:
		s.handleListen(sess, cozeClient, data)

	case protocol.XiaozhiMsgAbort:
		s.handleAbort(sess, cozeClient, data)

	case protocol.XiaozhiMsgMic:
		s.handleMic(sess, data)

	case protocol.XiaozhiMsgMicStop:
		// 设备发送 {"type": "mic_stop"} 确认已停止发送音频
		s.handleMicStopConfirm(sess)

	case protocol.XiaozhiMsgMCP:
		s.handleMCP(sess, data)
	}
}

// handleHello 处理Hello消息
func (s *Server) handleHello(sess *session.Session, cozeClient *coze.Client, data []byte) {
	var helloMsg protocol.XiaozhiHelloMessage
	if err := json.Unmarshal(data, &helloMsg); err != nil {
		logger.Error("failed to parse hello message", zap.Error(err))
		return
	}

	// 更新会话信息
	sess.ProtocolVersion = helloMsg.Version
	sess.Features = helloMsg.Features
	sess.AudioParams = helloMsg.AudioParams

	logger.Info("device hello",
		zap.String("session_id", sess.ID),
		zap.Int("version", helloMsg.Version),
		zap.Bool("mcp_support", helloMsg.Features != nil && helloMsg.Features.MCP),
		zap.Bool("aec_request", helloMsg.Features != nil && helloMsg.Features.AEC))

	// 连接Coze（支持重连）
	if !cozeClient.IsConnected() {
		if err := cozeClient.Connect(); err != nil {
			logger.Error("failed to connect to Coze",
				zap.String("session_id", sess.ID),
				zap.Error(err))
			// 发送错误到设备，但不断开连接，设备可以重试
			errResp := map[string]interface{}{
				"type":  "error",
				"error": "failed to connect to AI service",
			}
			sess.SendTextToDevice(errResp)
			return
		}
		sess.Logger.Info("Coze connected")
	} else {
		sess.Logger.Debug("Coze already connected")
	}

	// 创建MCP桥接器并保存到 session
	if helloMsg.Features != nil && helloMsg.Features.MCP {
		mcpBridge := mcp.NewBridge(sess, cozeClient)
		sess.SetMCPBridge(mcpBridge)
	}

	// 发送服务器Hello响应
	serverHello := protocol.XiaozhiServerHello{
		XiaozhiBaseMessage: protocol.XiaozhiBaseMessage{
			Type:      protocol.XiaozhiMsgHello,
			SessionID: sess.ID,
		},
		Transport: "websocket",
		AudioParams: &protocol.XiaozhiAudioParams{
			Format:        "opus",
			SampleRate:    s.cfg.Coze.OutputSampleRate,
			Channels:      1,
			FrameDuration: 60,
		},
	}

	sess.Logger.Debug("sending server hello")
	if err := sess.SendTextToDevice(serverHello); err != nil {
		sess.Logger.Error("failed to send server hello", zap.Error(err))
	} else {
		sess.Logger.Info("server hello sent successfully")
	}

	sess.SetState(protocol.DeviceStateListening)
}

// handleListen 处理Listen消息
func (s *Server) handleListen(sess *session.Session, cozeClient *coze.Client, data []byte) {
	var listenMsg protocol.XiaozhiListenMessage
	if err := json.Unmarshal(data, &listenMsg); err != nil {
		logger.Error("failed to parse listen message", zap.Error(err))
		return
	}

	logger.Debug("listen message",
		zap.String("session_id", sess.ID),
		zap.String("state", string(listenMsg.State)),
		zap.String("mode", string(listenMsg.Mode)))

	switch listenMsg.State {
	case protocol.ListenStateStart:
		sess.SetState(protocol.DeviceStateListening)
		s.updateCozeChatConfig(sess, cozeClient)

	case protocol.ListenStateStop:
		// 用户停止说话，完成音频输入
		if err := cozeClient.CompleteAudio(); err != nil {
			logger.Error("failed to complete audio",
				zap.String("session_id", sess.ID),
				zap.Error(err))
		}

	case protocol.ListenStateDetect:
		// 检测到唤醒词
		if listenMsg.Text != "" {
			logger.Info("wake word detected",
				zap.String("session_id", sess.ID),
				zap.String("text", listenMsg.Text))
		}
	}
}

func (s *Server) updateCozeChatConfig(sess *session.Session, cozeClient *coze.Client) {
	if s.promptFetcher == nil {
		return
	}
	if sess.DeviceID == "" {
		return
	}

	if !cozeClient.IsConnected() {
		if err := cozeClient.Connect(); err != nil {
			sess.Logger.Warn("failed to connect Coze before chat.update", zap.Error(err))
			return
		}
	}

	baseURL := s.promptFetcher.BaseURL()
	customPrompt := ""
	if s.promptFetcher.HasConfig() {
		prompt, err := s.promptFetcher.FetchCompanionPrompt(sess.DeviceID, sess.ID)
		if err != nil {
			sess.Logger.Warn("failed to fetch companion prompt", zap.Error(err))
		} else {
			customPrompt = prompt
			sess.SetLastPrompt(prompt)
		}
	}
	if customPrompt == "" {
		customPrompt = strings.TrimSpace(sess.GetLastPrompt())
	}
	if customPrompt == "" {
		sess.Logger.Warn("companion prompt empty, sending minimal chat.update")
	}

	customVars := map[string]interface{}{
		"custom_prompt": customPrompt,
		"session_id":    sess.ID,
		"device_id":     sess.DeviceID,
	}
	meta := map[string]interface{}{
		"device_id":  sess.DeviceID,
		"session_id": sess.ID,
	}
	params := map[string]interface{}{
		"device_id":     sess.DeviceID,
		"session_id":    sess.ID,
		"custom_prompt": customPrompt,
	}
	if baseURL != "" {
		customVars["base_url"] = baseURL
		meta["base_url"] = baseURL
		params["base_url"] = baseURL
	}

	chatConfig := map[string]interface{}{
		"user_id":          sess.DeviceID,
		"custom_variables": customVars,
		"meta_data":        meta,
		"parameters":       params,
	}

	if err := cozeClient.UpdateChatConfig(chatConfig); err != nil {
		sess.Logger.Warn("failed to send chat.update", zap.Error(err))
	}
}

// handleAbort 处理Abort消息
func (s *Server) handleAbort(sess *session.Session, cozeClient *coze.Client, data []byte) {
	var abortMsg protocol.XiaozhiAbortMessage
	if err := json.Unmarshal(data, &abortMsg); err != nil {
		logger.Error("failed to parse abort message", zap.Error(err))
		return
	}

	logger.Info("abort message",
		zap.String("session_id", sess.ID),
		zap.String("reason", abortMsg.Reason))

	// 静音音频输出，跳过剩余的音频包
	sess.MuteAudio()

	// 取消当前对话
	if err := cozeClient.CancelChat(); err != nil {
		logger.Error("failed to cancel chat",
			zap.String("session_id", sess.ID),
			zap.Error(err))
	}

	// 发送TTS stop通知设备停止播放
	ttsMsg := protocol.XiaozhiTTSMessage{
		XiaozhiBaseMessage: protocol.XiaozhiBaseMessage{
			Type:      protocol.XiaozhiMsgTTS,
			SessionID: sess.ID,
		},
		State: protocol.TTSStateStop,
	}
	sess.SendTextToDevice(ttsMsg)

	sess.SetState(protocol.DeviceStateListening)
}

// handleMic 处理麦克风状态消息（设备主动开关 mic）
// 注意：这是设备主动行为，不是对服务端 mic stop 命令的确认
func (s *Server) handleMic(sess *session.Session, data []byte) {
	var micMsg protocol.XiaozhiMicMessage
	if err := json.Unmarshal(data, &micMsg); err != nil {
		logger.Error("failed to parse mic message", zap.Error(err))
		return
	}

	logger.Info("received mic message from device (device initiated)",
		zap.String("session_id", sess.ID),
		zap.String("state", micMsg.State))

	// 设备主动关闭/开启 mic，这里可以根据需要处理
	// 例如：state="stop" 表示设备主动关闭了 mic
	// 注意：不要清除 waitingMicStopConfirm，因为这不是确认消息
}

// handleMicStopConfirm 处理设备发送的 mic_stop 确认消息
// 设备发送 {"type": "mic_stop"} 表示已确认停止发送音频
func (s *Server) handleMicStopConfirm(sess *session.Session) {
	logger.Info("received mic_stop confirmation from device",
		zap.String("session_id", sess.ID))

	if sess.IsWaitingMicStopConfirm() {
		sess.ClearMicStopConfirmWait()
		logger.Info("mic_stop confirmed by device (type=mic_stop), ready for next conversation",
			zap.String("session_id", sess.ID))
	}
}

// handleMCP 处理MCP消息
func (s *Server) handleMCP(sess *session.Session, data []byte) {
	var mcpMsg protocol.XiaozhiMCPMessage
	if err := json.Unmarshal(data, &mcpMsg); err != nil {
		logger.Error("failed to parse MCP message", zap.Error(err))
		return
	}

	mcpBridge := sess.GetMCPBridge()
	if mcpBridge != nil {
		if bridge, ok := mcpBridge.(*mcp.Bridge); ok {
			bridge.HandleDeviceMCPResponse(mcpMsg.Payload)
		}
	}
}

// setupCozeCallbacks 设置Coze回调
func setupCozeCallbacks(sess *session.Session, cozeClient *coze.Client, micTimeout time.Duration, idleTimeout time.Duration, disconnectWithDevice bool, micStopConfirmTimeout time.Duration, enableSTTCallback bool, chatReporter *service.ChatReporter, eventBus admin.EventBus, clientIP string, sessionManager *session.Manager) {
	// 发布事件的辅助函数
	publishEvent := func(eventType admin.EventType) {
		if eventBus != nil {
			event := admin.NewEvent(eventType).
				WithSession(sess.ID, sess.DeviceID).
				WithClientIP(clientIP)
			eventBus.Publish(event)
		}
	}

	// 发送 Coze 连接状态消息给设备
	sendCozeStatus := func(connected bool, reason string) {
		status := "disconnected"
		if connected {
			status = "connected"
		}
		statusMsg := map[string]interface{}{
			"type":        "coze_status",
			"session_id":  sess.ID,
			"coze_status": status,
			"reason":      reason,
		}
		sess.SendTextToDevice(statusMsg)
		logger.Info("sent coze_status to device",
			zap.String("session_id", sess.ID),
			zap.String("status", status),
			zap.String("reason", reason))
	}

	// 发送 mic_stop 指令给设备（要求设备停止发送音频）
	sendMicStop := func() {
		micStopMsg := map[string]interface{}{
			"type":       "mic",
			"session_id": sess.ID,
			"state":      "stop",
		}
		sess.SendTextToDevice(micStopMsg)
		logger.Info("sent mic_stop to device",
			zap.String("session_id", sess.ID))
	}

	// 空闲定时器回调（用于 Coze 连接后一直没说话的情况）
	onIdleTimeout := func() {
		// 检查会话是否已关闭
		if sess.IsClosed() {
			return
		}

		// 空闲超时，关闭 Coze 连接（省钱）
		logger.Info("Coze idle timeout, closing connection",
			zap.String("session_id", sess.ID),
			zap.Duration("idle_timeout", idleTimeout),
			zap.Bool("disconnect_with_device", disconnectWithDevice))

		// === 空闲超时 = 本次对话结束，立即调用 SaveMemory ===
		if sess.HadConversation() && chatReporter != nil {
			logger.Info("idle timeout: calling SaveMemory (conversation ended)",
				zap.String("session_id", sess.ID),
				zap.String("device_id", sess.DeviceID))
			chatReporter.SaveMemory(sess.DeviceID)
		}
		// 清除 Redis 中的会话状态（不让后续复用）
		if sessionManager != nil {
			sessionManager.ClearConversation(sess.DeviceID)
			// 从 pending 队列中移除（因为已经处理了）
			sessionManager.RemovePendingSaveMemory(sess.DeviceID)
		}
		// 重置 hadConversation 状态，下次说话是新对话
		sess.ResetHadConversation()

		// 通知设备 Coze 已断开
		sendCozeStatus(false, "idle_timeout")

		if disconnectWithDevice {
			// 模式1：断开 Coze 时同时断开设备连接
			logger.Info("disconnecting device due to disconnect_with_device=true",
				zap.String("session_id", sess.ID))
			// 更新 Session 状态
			sess.SetCozeConnected(false)
			// 发布 Coze 断开事件
			publishEvent(admin.EventCozeDisconnected)
			cozeClient.Close()
			// 关闭设备连接
			sess.Close()
		} else {
			// 模式2：保持设备连接，使用 mic_stop 确认机制
			// 发送 mic_stop 指令让设备停止发送音频
			sendMicStop()
			// 设置等待 mic_stop 确认状态
			sess.SetWaitingMicStopConfirm(true)
			logger.Info("waiting for device mic_stop confirmation",
				zap.String("session_id", sess.ID),
				zap.Duration("timeout", micStopConfirmTimeout))

			// 更新 Session 状态
			sess.SetCozeConnected(false)
			// 发布 Coze 断开事件
			publishEvent(admin.EventCozeDisconnected)
			cozeClient.Close()
		}
	}

	// 音频数据回调
	// 使用流控发送，模拟实时播放速度，避免设备缓冲区溢出
	cozeClient.SetOnAudioDelta(func(data []byte) {
		// 使用流控发送音频包到设备
		if err := sess.SendAudioWithFlowControl(data); err != nil {
			logger.Error("failed to send audio to device",
				zap.String("session_id", sess.ID),
				zap.Int("size", len(data)),
				zap.Error(err))
		}
	})

	// STT回调（根据配置决定是否启用）
	if enableSTTCallback {
		cozeClient.SetOnSTT(func(text string, completed bool) {
			logger.Info("STT result from Coze",
				zap.String("session_id", sess.ID),
				zap.String("text", text),
				zap.Bool("completed", completed))

			// 标记有过对话（用于会话结束时判断是否需要上报）
			if completed && text != "" {
				sess.SetHadConversation()
				// 同时更新 Redis 中的 hadConversation 状态
				if sessionManager != nil {
					sessionManager.UpdateConversationHadConversation(sess.DeviceID, true)
				}
				// 发布对话开始事件
				publishEvent(admin.EventChatStarted)
			}

			sttMsg := protocol.XiaozhiSTTMessage{
				XiaozhiBaseMessage: protocol.XiaozhiBaseMessage{
					Type:      protocol.XiaozhiMsgSTT,
					SessionID: sess.ID,
				},
				Text: text,
			}
			sess.SendTextToDevice(sttMsg)
		})
	}

	// Coze 连接成功回调 (chat.created) - 启动空闲定时器
	cozeClient.SetOnChatOpened(func() {
		logger.Info("Coze connection opened (chat.created), starting idle timer",
			zap.String("session_id", sess.ID),
			zap.Duration("idle_timeout", idleTimeout))
		// 通知设备 Coze 已连接
		sendCozeStatus(true, "chat_created")
		// 更新 Session 状态
		sess.SetCozeConnected(true)
		// 发布 Coze 连接事件
		publishEvent(admin.EventCozeConnected)
		// Coze 连接成功，启动空闲定时器
		// 如果用户一直没说话，超时后会关闭 Coze 连接（省钱）
		sess.SetIdleTimer(idleTimeout, onIdleTimeout)
	})

	// Coze 对话创建回调 (conversation.chat.created) - 记录对话信息并保存到 Redis
	cozeClient.SetOnChatCreated(func(conversationID, chatID string) {
		logger.Info("Coze conversation created",
			zap.String("session_id", sess.ID),
			zap.String("conversation_id", conversationID),
			zap.String("chat_id", chatID))

		// 保存 conversation_id 到 Redis（用于意外断开后重连复用）
		if sessionManager != nil && conversationID != "" {
			sessionManager.SaveConversation(sess.DeviceID, conversationID, false) // hadConversation 初始为 false，待有实际对话后更新
		}
	})

	// 消息完成回调 (conversation.message.completed) - 上报聊天日志
	cozeClient.SetOnMessageCompleted(func(role, content string) {
		if chatReporter != nil && content != "" {
			// 过滤掉不需要上报的消息类型
			// 1. 用户消息：直接上报
			// 2. AI消息：只上报非JSON格式的普通回复（过滤掉工具调用结果等中间消息）
			if role == "user" {
				chatReporter.Report(sess.DeviceID, sess.ID, role, content)
			} else if role == "assistant" {
				// 过滤掉JSON格式的中间消息（工具调用结果、系统消息等）
				if len(content) > 0 && content[0] != '{' && content[0] != '[' {
					chatReporter.Report(sess.DeviceID, sess.ID, role, content)
				}
			}
		}
	})

	// LLM文字增量回调 - 用于显示AI回复的文字
	cozeClient.SetOnTextDelta(func(text string) {
		llmMsg := protocol.XiaozhiLLMMessage{
			XiaozhiBaseMessage: protocol.XiaozhiBaseMessage{
				Type:      protocol.XiaozhiMsgLLM,
				SessionID: sess.ID,
			},
			Text: text,
		}
		sess.SendTextToDevice(llmMsg)
	})

	// TTS开始回调
	cozeClient.SetOnAudioSentenceStart(func(text string) {
		// 发送TTS sentence_start
		ttsMsg := protocol.XiaozhiTTSMessage{
			XiaozhiBaseMessage: protocol.XiaozhiBaseMessage{
				Type:      protocol.XiaozhiMsgTTS,
				SessionID: sess.ID,
			},
			State: protocol.TTSStateSentenceStart,
			Text:  text,
		}
		sess.SendTextToDevice(ttsMsg)
	})

	// 检测到用户开始说话 - 实现自动打断
	cozeClient.SetOnSpeechStarted(func() {
		isSpeaking := cozeClient.IsSpeaking()
		logger.Info("user started speaking (speech_started event)",
			zap.String("session_id", sess.ID),
			zap.Bool("ai_is_speaking", isSpeaking))

		// 用户开始说话了，取消空闲定时器
		sess.CancelIdleTimer()

		// 用户开始说话了，清除 mic_stop 确认等待状态
		// （如果之前因为 idle timeout 或 mic_auto_stop 设置了等待状态）
		if sess.IsWaitingMicStopConfirm() {
			sess.ClearMicStopConfirmWait()
			logger.Info("cleared mic_stop confirm wait due to user started speaking",
				zap.String("session_id", sess.ID))
		}

		// 如果AI正在说话，发送打断命令
		if isSpeaking {
			logger.Info("sending interrupt command to Coze",
				zap.String("session_id", sess.ID))

			// 静音音频输出，跳过剩余的音频包
			sess.MuteAudio()

			// 发送打断命令到Coze
			if err := cozeClient.Interrupt(); err != nil {
				logger.Error("failed to interrupt coze",
					zap.String("session_id", sess.ID),
					zap.Error(err))
			}

			// 通知设备停止播放
			ttsMsg := protocol.XiaozhiTTSMessage{
				XiaozhiBaseMessage: protocol.XiaozhiBaseMessage{
					Type:      protocol.XiaozhiMsgTTS,
					SessionID: sess.ID,
				},
				State: protocol.TTSStateStop,
			}
			sess.SendTextToDevice(ttsMsg)
		}

		sess.SetState(protocol.DeviceStateListening)
	})

	// 检测到用户停止说话
	cozeClient.SetOnSpeechStopped(func() {
		// 重置音频流控状态，准备接收新的音频响应（同时清除静音标志）
		sess.ResetAudioFlowControl(60) // Opus 60ms帧长

		// 记录用户停止说话的时间，并启动/重置麦克风自动关闭定时器
		if micTimeout > 0 {
			sess.ScheduleMicAutoStop(micTimeout, func() {
				// === 麦克风自动停止 = 本次对话结束，立即调用 SaveMemory ===
				if sess.HadConversation() && chatReporter != nil {
					logger.Info("mic auto-stop: calling SaveMemory (conversation ended)",
						zap.String("session_id", sess.ID),
						zap.String("device_id", sess.DeviceID))
					chatReporter.SaveMemory(sess.DeviceID)
				}
				// 清除 Redis 中的会话状态（不让后续复用）
				if sessionManager != nil {
					sessionManager.ClearConversation(sess.DeviceID)
					// 从 pending 队列中移除（因为已经处理了）
					sessionManager.RemovePendingSaveMemory(sess.DeviceID)
				}
				// 重置 hadConversation 状态，下次说话是新对话
				sess.ResetHadConversation()

				// 通知设备 Coze 已断开
				sendCozeStatus(false, "mic_auto_stop")
				// 更新 Session 状态
				sess.SetCozeConnected(false)
				// 发布 Coze 断开事件
				publishEvent(admin.EventCozeDisconnected)

				logger.Info("mic auto-stop triggered, closing Coze connection",
					zap.String("session_id", sess.ID),
					zap.String("device_id", sess.DeviceID),
					zap.Bool("had_conversation", sess.HadConversation()))

				// 关闭 Coze 连接
				cozeClient.Close()

				// 如果配置了同时断开设备，则关闭设备连接
				if disconnectWithDevice {
					logger.Info("disconnecting device due to disconnect_with_device=true (mic_auto_stop)",
						zap.String("session_id", sess.ID))
					// 设备连接会被关闭，清除等待状态（不需要确认了）
					sess.ClearMicStopConfirmWait()
					sess.Close()
				}
				// 否则：下次硬件发送音频时会自动重连（待 mic_stop 确认后）
			})
		}

		// 发送TTS start
		ttsMsg := protocol.XiaozhiTTSMessage{
			XiaozhiBaseMessage: protocol.XiaozhiBaseMessage{
				Type:      protocol.XiaozhiMsgTTS,
				SessionID: sess.ID,
			},
			State: protocol.TTSStateStart,
		}
		sess.SendTextToDevice(ttsMsg)
		sess.SetState(protocol.DeviceStateSpeaking)
	})

	// 对话被打断/取消回调
	cozeClient.SetOnChatCanceled(func() {
		logger.Debug("chat canceled/interrupted",
			zap.String("session_id", sess.ID))

		// 发送TTS stop通知设备停止播放
		ttsMsg := protocol.XiaozhiTTSMessage{
			XiaozhiBaseMessage: protocol.XiaozhiBaseMessage{
				Type:      protocol.XiaozhiMsgTTS,
				SessionID: sess.ID,
			},
			State: protocol.TTSStateStop,
		}
		sess.SendTextToDevice(ttsMsg)
		sess.SetState(protocol.DeviceStateListening)
	})

	// 音频播放完成回调
	cozeClient.SetOnAudioCompleted(func() {
		logger.Debug("audio completed",
			zap.String("session_id", sess.ID))
	})

	// 对话完成回调 - 等待音频队列排空后再发送TTS stop
	cozeClient.SetOnChatCompleted(func() {
		// 更新对话统计
		sess.IncrementChatCount()
		// 发布对话完成事件
		publishEvent(admin.EventChatCompleted)

		// 在独立协程中等待音频队列排空，避免阻塞Coze的receiveLoop
		go func() {
			// 等待音频队列排空，最多等待30秒（足够长的音频响应）
			pending := sess.GetAudioPendingCount()
			if pending > 0 {
				logger.Debug("chat completed, waiting for audio queue to drain",
					zap.String("session_id", sess.ID),
					zap.Int64("pending_packets", pending))

				// 等待队列排空，超时时间根据待发送包数动态计算 (pending * 60ms + 缓冲)
				timeout := time.Duration(pending*60+5000) * time.Millisecond // 每包60ms + 5秒缓冲
				if timeout > 30*time.Second {
					timeout = 30 * time.Second
				}
				sess.WaitAudioDrain(timeout)
			}

			logger.Debug("audio queue drained, sending TTS stop",
				zap.String("session_id", sess.ID))

			// 发送TTS stop
			ttsMsg := protocol.XiaozhiTTSMessage{
				XiaozhiBaseMessage: protocol.XiaozhiBaseMessage{
					Type:      protocol.XiaozhiMsgTTS,
					SessionID: sess.ID,
				},
				State: protocol.TTSStateStop,
			}
			sess.SendTextToDevice(ttsMsg)
			sess.SetState(protocol.DeviceStateListening)
		}()
	})

	// 对话失败回调
	cozeClient.SetOnChatFailed(func(errMsg string) {
		logger.Error("chat failed",
			zap.String("session_id", sess.ID),
			zap.String("error", errMsg))

		// 更新失败对话统计
		sess.IncrementFailedChats()
		// 发布对话失败事件
		publishEvent(admin.EventChatFailed)

		// 发送TTS stop
		ttsMsg := protocol.XiaozhiTTSMessage{
			XiaozhiBaseMessage: protocol.XiaozhiBaseMessage{
				Type:      protocol.XiaozhiMsgTTS,
				SessionID: sess.ID,
			},
			State: protocol.TTSStateStop,
		}
		sess.SendTextToDevice(ttsMsg)
		sess.SetState(protocol.DeviceStateIdle)
	})
}

// initAdmin 初始化管理系统
func (s *Server) initAdmin() {
	adminCfg := &admin.Config{
		Enabled:     s.cfg.Admin.Enabled,
		Port:        s.cfg.Admin.Port,
		JWTSecret:   s.cfg.Admin.JWTSecret,
		TokenExpire: s.cfg.Admin.TokenExpire,
		DBPath:      s.cfg.Admin.DBPath,
		UIEnabled:   s.cfg.Admin.UIEnabled,
	}

	s.adminPlugin = admin.NewPlugin(adminCfg, logger.GetLogger())

	// 创建会话提供者适配器
	sessionProvider := admin.NewSessionManagerAdapter(
		// getRangeFunc
		func(f func(detail admin.SessionDetail) bool) {
			s.sessionManager.Range(func(sess *session.Session) bool {
				chatCount, failedChats, lastChatAt := sess.GetChatStats()
				return f(admin.SessionDetail{
					ID:              sess.ID,
					DeviceID:        sess.DeviceID,
					ClientID:        sess.ClientID,
					ClientIP:        sess.GetClientIP(),
					State:           sess.GetState().String(),
					CreatedAt:       sess.CreatedAt,
					LastActiveAt:    sess.GetLastActiveAt(),
					CozeConnected:   sess.IsCozeConnected(),
					CozeConnectedAt: sess.CozeConnectedAt,
					ChatCount:       chatCount,
					FailedChats:     failedChats,
					LastChatAt:      lastChatAt,
				})
			})
		},
		// getSessionFunc
		func(sessionID string) (admin.SessionDetail, bool) {
			sess, found := s.sessionManager.Get(sessionID)
			if !found {
				return admin.SessionDetail{}, false
			}
			chatCount, failedChats, lastChatAt := sess.GetChatStats()
			return admin.SessionDetail{
				ID:              sess.ID,
				DeviceID:        sess.DeviceID,
				ClientID:        sess.ClientID,
				ClientIP:        sess.GetClientIP(),
				State:           sess.GetState().String(),
				CreatedAt:       sess.CreatedAt,
				LastActiveAt:    sess.GetLastActiveAt(),
				CozeConnected:   sess.IsCozeConnected(),
				CozeConnectedAt: sess.CozeConnectedAt,
				ChatCount:       chatCount,
				FailedChats:     failedChats,
				LastChatAt:      lastChatAt,
			}, true
		},
		// disconnectFunc
		func(sessionID string) error {
			sess, ok := s.sessionManager.Get(sessionID)
			if !ok {
				return errors.New("session not found")
			}
			s.sessionManager.Remove(sessionID)
			sess.Close()
			return nil
		},
	)

	// 创建统计提供者适配器
	statsProvider := admin.NewConnectionMonitorAdapter(
		func() int64 { return s.connMonitor.GetCurrentConnections() },
		func() int64 { return int64(s.cfg.Server.MaxConnections) },
		func() int { return s.connMonitor.GetUniqueIPCount() },
	)

	s.adminPlugin.SetSessionProvider(sessionProvider)
	s.adminPlugin.SetStatsProvider(statsProvider)

	// 启动 Admin 系统（在独立 goroutine 中，失败不影响主服务）
	go func() {
		defer func() {
			if r := recover(); r != nil {
				logger.Error("admin system panic", zap.Any("recover", r))
			}
		}()

		if err := s.adminPlugin.Start(); err != nil {
			logger.Warn("failed to start admin system, continuing without it",
				zap.Error(err))
			s.adminEventBus = admin.NewNoopEventBus()
			return
		}

		s.adminEventBus = s.adminPlugin.GetEventBus()
		logger.Info("🔧 Admin system started",
			zap.Int("port", s.cfg.Admin.Port))
	}()

	// 暂时使用空事件总线，等 Admin 启动后会更新
	s.adminEventBus = admin.NewNoopEventBus()
}

// publishAdminEvent 发布事件到管理系统
func (s *Server) publishAdminEvent(eventType admin.EventType, sessionID, deviceID, clientIP string) {
	if s.adminEventBus == nil {
		return
	}
	event := admin.NewEvent(eventType).
		WithSession(sessionID, deviceID).
		WithClientIP(clientIP)
	s.adminEventBus.Publish(event)
}

// getClientIP 从HTTP请求中获取客户端真实IP
func getClientIP(r *http.Request) string {
	// 优先检查代理头
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		// X-Forwarded-For 可能包含多个IP，取第一个
		for i, c := range xff {
			if c == ',' {
				return xff[:i]
			}
		}
		return xff
	}

	if xri := r.Header.Get("X-Real-IP"); xri != "" {
		return xri
	}

	// 使用RemoteAddr
	return r.RemoteAddr
}

// ============================================================
// OpenClaw 模式
// ============================================================

// handleSessionOpenClaw OpenClaw 模式的会话处理
func (s *Server) handleSessionOpenClaw(sess *session.Session) {
	clawClient := openclaw.NewClient(&s.cfg.OpenClaw)
	clawClient.SetLogger(sess.Logger)
	clawClient.SetSessionID(sess.ID)

	defer func() {
		clawClient.Close()
		s.sessionManager.Remove(sess.ID)
		sess.Logger.Info("OpenClaw session ended")
	}()

	// 设置回调
	s.setupOpenClawCallbacks(sess, clawClient)

	// 标记就绪
	if err := clawClient.Connect(); err != nil {
		sess.Logger.Error("OpenClaw client init failed", zap.Error(err))
		return
	}

	conn := sess.GetDeviceConn()
	conn.SetReadDeadline(time.Now().Add(s.cfg.Server.PongWait))
	conn.SetPongHandler(func(string) error {
		conn.SetReadDeadline(time.Now().Add(s.cfg.Server.PongWait))
		sess.UpdateLastActive()
		return nil
	})

	// 启动发送循环
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.sendLoop(sess)
	}()

	// 接收消息循环
	for {
		select {
		case <-sess.Context().Done():
			return
		default:
			msgType, data, err := conn.ReadMessage()
			if err != nil {
				if websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
					sess.Logger.Info("device disconnected normally")
					return
				}
				sess.Logger.Error("device read error", zap.Error(err))
				return
			}

			conn.SetReadDeadline(time.Now().Add(s.cfg.Server.PongWait))
			sess.UpdateLastActive()

			if msgType == websocket.BinaryMessage {
				s.handleAudioDataOpenClaw(sess, clawClient, data)
			} else if msgType == websocket.TextMessage {
				s.handleTextMessageOpenClaw(sess, clawClient, data)
			}
		}
	}
}

// setupOpenClawCallbacks 设置 OpenClaw 回调
func (s *Server) setupOpenClawCallbacks(sess *session.Session, client *openclaw.Client) {
	// STT 结果回调
	client.SetOnSTT(func(text string, completed bool) {
		sttMsg := protocol.XiaozhiSTTMessage{
			XiaozhiBaseMessage: protocol.XiaozhiBaseMessage{
				Type:      protocol.XiaozhiMsgSTT,
				SessionID: sess.ID,
			},
			Text: text,
		}
		sess.SendTextToDevice(sttMsg)
	})

	// 文本增量回调
	client.SetOnTextDelta(func(text string) {
		llmMsg := map[string]interface{}{
			"type":       "llm",
			"text":       text,
			"session_id": sess.ID,
		}
		sess.SendTextToDevice(llmMsg)
	})

	// 音频数据回调
	client.SetOnAudioDelta(func(data []byte) {
		sess.SendAudioWithFlowControl(data)
	})

	// 对话完成回调
	client.SetOnChatCompleted(func() {
		// 等音频队列排空后发 TTS stop
		go func() {
			sess.WaitAudioDrain(30 * time.Second)
			ttsStop := map[string]interface{}{
				"type":       "tts",
				"state":      "stop",
				"session_id": sess.ID,
			}
			sess.SendTextToDevice(ttsStop)
			sess.SetState(protocol.DeviceStateListening)
		}()
	})

	// 对话失败回调
	client.SetOnChatFailed(func(errMsg string) {
		ttsStop := map[string]interface{}{
			"type":       "tts",
			"state":      "stop",
			"session_id": sess.ID,
		}
		sess.SendTextToDevice(ttsStop)

		errResp := map[string]interface{}{
			"type":  "error",
			"error": errMsg,
		}
		sess.SendTextToDevice(errResp)
	})

	// 连接就绪回调
	client.SetOnChatOpened(func() {
		s.publishAdminEvent(admin.EventCozeConnected, sess.ID, sess.DeviceID, sess.GetClientIP())
		sess.SetCozeConnected(true)
	})
}

// handleAudioDataOpenClaw OpenClaw 模式的音频处理
func (s *Server) handleAudioDataOpenClaw(sess *session.Session, client *openclaw.Client, data []byte) {
	var audioPayload []byte

	// 根据协议版本解析音频数据
	switch sess.ProtocolVersion {
	case 2:
		_, _, _, payload, err := audio.ParseBinaryV2(data)
		if err != nil {
			sess.Logger.Error("failed to parse V2 audio", zap.Error(err))
			return
		}
		audioPayload = payload
	case 3:
		_, payload, err := audio.ParseBinaryV3(data)
		if err != nil {
			sess.Logger.Error("failed to parse V3 audio", zap.Error(err))
			return
		}
		audioPayload = payload
	default:
		audioPayload = data
	}

	// 累积音频帧到 OpenClaw 客户端缓冲区
	client.SendAudio(audioPayload)
}

// handleTextMessageOpenClaw OpenClaw 模式的文本消息处理
func (s *Server) handleTextMessageOpenClaw(sess *session.Session, client *openclaw.Client, data []byte) {
	var baseMsg protocol.XiaozhiBaseMessage
	if err := json.Unmarshal(data, &baseMsg); err != nil {
		sess.Logger.Error("failed to parse message", zap.Error(err))
		return
	}

	sess.Logger.Debug("received message",
		zap.String("type", string(baseMsg.Type)))

	switch baseMsg.Type {
	case protocol.XiaozhiMsgHello:
		s.handleHelloOpenClaw(sess, client, data)

	case protocol.XiaozhiMsgListen:
		s.handleListenOpenClaw(sess, client, data)

	case protocol.XiaozhiMsgAbort:
		// 中止当前对话
		client.ClearAudioBuffer()
		sess.SetState(protocol.DeviceStateListening)

	case protocol.XiaozhiMsgMicStop:
		// 设备确认已停止发送音频 → 触发处理流水线
		sess.Logger.Info("mic stopped, processing audio")
		sess.SetState(protocol.DeviceStateSpeaking)

		// 发送 TTS start
		ttsStart := map[string]interface{}{
			"type":       "tts",
			"state":      "start",
			"session_id": sess.ID,
		}
		sess.SendTextToDevice(ttsStart)

		// 触发 STT → Chat → TTS 流水线
		client.ProcessAccumulatedAudio()
	}
}

// handleHelloOpenClaw OpenClaw 模式的 Hello 处理
func (s *Server) handleHelloOpenClaw(sess *session.Session, client *openclaw.Client, data []byte) {
	var helloMsg protocol.XiaozhiHelloMessage
	if err := json.Unmarshal(data, &helloMsg); err != nil {
		sess.Logger.Error("failed to parse hello message", zap.Error(err))
		return
	}

	sess.ProtocolVersion = helloMsg.Version
	sess.Features = helloMsg.Features
	sess.AudioParams = helloMsg.AudioParams

	sess.Logger.Info("device hello (OpenClaw mode)",
		zap.Int("version", helloMsg.Version))

	// 发送服务器 Hello 响应
	serverHello := protocol.XiaozhiServerHello{
		XiaozhiBaseMessage: protocol.XiaozhiBaseMessage{
			Type:      protocol.XiaozhiMsgHello,
			SessionID: sess.ID,
		},
		Transport: "websocket",
		AudioParams: &protocol.XiaozhiAudioParams{
			Format:        "opus",
			SampleRate:    16000,
			Channels:      1,
			FrameDuration: 60,
		},
	}

	if err := sess.SendTextToDevice(serverHello); err != nil {
		sess.Logger.Error("failed to send server hello", zap.Error(err))
	}

	sess.SetState(protocol.DeviceStateListening)
}

// handleListenOpenClaw OpenClaw 模式的 Listen 处理
func (s *Server) handleListenOpenClaw(sess *session.Session, client *openclaw.Client, data []byte) {
	var listenMsg protocol.XiaozhiListenMessage
	if err := json.Unmarshal(data, &listenMsg); err != nil {
		sess.Logger.Error("failed to parse listen message", zap.Error(err))
		return
	}

	sess.Logger.Debug("listen message (OpenClaw)",
		zap.String("state", string(listenMsg.State)))

	switch listenMsg.State {
	case protocol.ListenStateStart:
		sess.SetState(protocol.DeviceStateListening)
		// OpenClaw 模式下，开始监听时清空之前的音频缓冲
		client.ClearAudioBuffer()

	case protocol.ListenStateStop:
		// 用户停止说话 → 触发 STT → Chat → TTS 流水线
		sess.Logger.Info("user stopped speaking, processing audio")
		sess.SetState(protocol.DeviceStateSpeaking)

		// 发送 TTS start 到设备
		ttsStart := map[string]interface{}{
			"type":       "tts",
			"state":      "start",
			"session_id": sess.ID,
		}
		sess.SendTextToDevice(ttsStart)

		// 触发处理流水线
		client.ProcessAccumulatedAudio()

	case protocol.ListenStateDetect:
		if listenMsg.Text != "" {
			sess.Logger.Info("wake word detected",
				zap.String("text", listenMsg.Text))
		}
	}
}
