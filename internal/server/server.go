package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"go.uber.org/zap"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/audio"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/config"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/middleware"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/openclaw"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/protocol"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/session"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/pkg/logger"
)

// Server WebSocket 服务器
type Server struct {
	cfg            *config.Config
	upgrader       websocket.Upgrader
	sessionManager *session.Manager
	httpServer     *http.Server
	wg             sync.WaitGroup
	cleanupTicker  *time.Ticker
	cleanupDone    chan struct{}

	connMonitor   *middleware.ConnectionMonitor
	adminPlugin   *admin.Plugin
	adminEventBus admin.EventBus
}

// New 创建服务器
func New(cfg *config.Config) *Server {
	alertThreshold := cfg.Server.ConnectionAlertThreshold
	if alertThreshold <= 0 {
		alertThreshold = 0.8
	}
	connMonitor := middleware.NewConnectionMonitor(cfg.Server.MaxConnections, alertThreshold)
	connMonitor.SetAlertCallback(func(current, max int64) {
		logger.Error("connection count alert",
			zap.Int64("current", current),
			zap.Int64("max", max))
	})

	s := &Server{
		cfg: cfg,
		upgrader: websocket.Upgrader{
			ReadBufferSize:  cfg.Server.ReadBufferSize,
			WriteBufferSize: cfg.Server.WriteBufferSize,
			CheckOrigin:     func(r *http.Request) bool { return true },
		},
		sessionManager: session.NewManager(cfg),
		connMonitor:    connMonitor,
	}

	if cfg.Admin.Enabled {
		s.initAdmin()
	} else {
		s.adminEventBus = admin.NewNoopEventBus()
	}

	return s
}

// Start 启动服务器
func (s *Server) Start() error {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleWebSocket)
	mux.HandleFunc("/xiaozhi/v1/", s.handleWebSocket)
	mux.HandleFunc("/xiaozhi/ota/", s.handleOTA)
	mux.HandleFunc("/health", s.handleHealth)
	mux.HandleFunc("/metrics", s.handleMetrics)

	addr := fmt.Sprintf("%s:%d", s.cfg.Server.Host, s.cfg.Server.Port)
	s.httpServer = &http.Server{
		Addr:         addr,
		Handler:      corsMiddleware(mux),
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 30 * time.Second,
	}

	s.cleanupDone = make(chan struct{})
	s.cleanupTicker = time.NewTicker(s.cfg.Server.CleanupInterval)
	go s.cleanupLoop()

	logger.Info("starting server", zap.String("addr", addr))
	return s.httpServer.ListenAndServe()
}

// Shutdown 优雅关闭
func (s *Server) Shutdown(ctx context.Context) error {
	logger.Info("shutting down server")
	if s.cleanupTicker != nil {
		s.cleanupTicker.Stop()
		close(s.cleanupDone)
	}
	if s.adminPlugin != nil && s.adminPlugin.IsRunning() {
		s.adminPlugin.Stop(ctx)
	}
	s.sessionManager.Close()
	s.wg.Wait()
	return s.httpServer.Shutdown(ctx)
}

// cleanupLoop 定时清理不活跃会话
func (s *Server) cleanupLoop() {
	timeout := s.cfg.Server.SessionInactiveTimeout
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	for {
		select {
		case <-s.cleanupDone:
			return
		case <-s.cleanupTicker.C:
			before := s.sessionManager.Count()
			s.sessionManager.CleanupInactive(timeout)
			if after := s.sessionManager.Count(); before != after {
				logger.Info("cleaned inactive sessions",
					zap.Int("cleaned", before-after))
			}
		}
	}
}

// ===================== HTTP 处理 =====================

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"status":   "ok",
		"sessions": s.sessionManager.Count(),
	})
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	var total, active int
	now := time.Now()
	s.sessionManager.Range(func(sess *session.Session) bool {
		total++
		if now.Sub(sess.GetLastActiveAt()) < 5*time.Minute {
			active++
		}
		return true
	})
	json.NewEncoder(w).Encode(map[string]interface{}{
		"total_sessions":  total,
		"active_sessions": active,
		"max_connections": s.cfg.Server.MaxConnections,
	})
}

func (s *Server) handleOTA(w http.ResponseWriter, r *http.Request) {
	clientIP := getClientIP(r)
	deviceID := r.Header.Get("Device-Id")

	if r.Method != http.MethodPost {
		logger.Warn("OTA 非 POST 请求",
			zap.String("method", r.Method),
			zap.String("client_ip", clientIP))
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	publicHost := s.cfg.Server.PublicHost
	if publicHost == "" {
		publicHost = s.cfg.Server.Host
	}
	wsURL := fmt.Sprintf("ws://%s:%d/xiaozhi/v1/", publicHost, s.cfg.Server.Port)

	logger.Info("OTA 请求",
		zap.String("client_ip", clientIP),
		zap.String("device_id", deviceID),
		zap.String("ws_url", wsURL))

	json.NewEncoder(w).Encode(map[string]interface{}{
		"websocket": map[string]interface{}{
			"url": wsURL,
		},
	})
}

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

// ===================== WebSocket 连接 =====================

func (s *Server) handleWebSocket(w http.ResponseWriter, r *http.Request) {
	clientIP := getClientIP(r)

	if r.Header.Get("Upgrade") != "websocket" {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"service": "xiaozhi-openclaw-server",
			"status":  "running",
		})
		return
	}

	if !s.connMonitor.OnConnect(clientIP) {
		http.Error(w, "too many connections", http.StatusServiceUnavailable)
		return
	}

	deviceID := r.Header.Get("Device-Id")
	if deviceID == "" {
		deviceID = r.URL.Query().Get("device-id")
	}
	clientID := r.Header.Get("Client-Id")
	if clientID == "" {
		clientID = r.URL.Query().Get("client-id")
	}

	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		logger.Error("websocket upgrade failed", zap.Error(err))
		return
	}

	// 踢掉同一设备的旧连接
	if deviceID != "" {
		if old, ok := s.sessionManager.GetByDeviceID(deviceID); ok {
			old.Logger.Info("kicking old session")
			s.sessionManager.Remove(old.ID)
		}
	}

	sess := session.NewSession(conn, deviceID, clientID)
	sess.SetClientIP(clientIP)
	s.sessionManager.Add(sess)

	sess.Logger.Info("session created",
		zap.Int("total_sessions", s.sessionManager.Count()))

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer s.connMonitor.OnDisconnect(clientIP)
		defer s.publishAdminEvent(admin.EventDeviceDisconnected, sess.ID, sess.DeviceID, clientIP)
		s.publishAdminEvent(admin.EventDeviceConnected, sess.ID, sess.DeviceID, clientIP)
		s.handleSession(sess)
	}()
}

// ===================== 会话处理（OpenClaw） =====================

func (s *Server) handleSession(sess *session.Session) {
	client := openclaw.NewClient(&s.cfg.OpenClaw)
	client.SetLogger(sess.Logger)
	client.SetSessionID(sess.ID)

	defer func() {
		client.Close()
		s.sessionManager.Remove(sess.ID)
		sess.Logger.Info("session ended")
	}()

	s.setupCallbacks(sess, client)

	sess.Logger.Info("正在连接 OpenClaw Bridge...",
		zap.String("bridge_url", s.cfg.OpenClaw.BridgeURL))
	if err := client.Connect(); err != nil {
		sess.Logger.Error("OpenClaw Bridge 连接失败（请确认 openclaw gateway 已启动）",
			zap.Error(err),
			zap.String("bridge_url", s.cfg.OpenClaw.BridgeURL))
		return
	}
	sess.Logger.Info("OpenClaw Bridge 已连接")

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
				} else {
					sess.Logger.Error("device read error", zap.Error(err))
				}
				return
			}
			conn.SetReadDeadline(time.Now().Add(s.cfg.Server.PongWait))
			sess.UpdateLastActive()

			if msgType == websocket.BinaryMessage {
				s.handleAudioData(sess, client, data)
			} else if msgType == websocket.TextMessage {
				s.handleTextMessage(sess, client, data)
			}
		}
	}
}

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
			if err := sess.SendBinaryToDevice(data); err != nil {
				sess.Logger.Error("send error", zap.Error(err))
				return
			}
		case <-ticker.C:
			if err := sess.SendPing(); err != nil {
				sess.Logger.Error("ping error", zap.Error(err))
				return
			}
		}
	}
}

// ===================== 回调设置 =====================

func (s *Server) setupCallbacks(sess *session.Session, client *openclaw.Client) {
	client.SetOnSTT(func(text string, completed bool) {
		sess.SendTextToDevice(protocol.XiaozhiSTTMessage{
			XiaozhiBaseMessage: protocol.XiaozhiBaseMessage{
				Type: protocol.XiaozhiMsgSTT, SessionID: sess.ID,
			},
			Text: text,
		})
	})

	client.SetOnTextDelta(func(text string) {
		sess.SendTextToDevice(map[string]interface{}{
			"type": "llm", "text": text, "session_id": sess.ID,
		})
	})

	client.SetOnAudioDelta(func(data []byte) {
		sess.SendAudioWithFlowControl(data)
	})

	client.SetOnChatCompleted(func() {
		go func() {
			sess.WaitAudioDrain(30 * time.Second)
			sess.SendTextToDevice(map[string]interface{}{
				"type": "tts", "state": "stop", "session_id": sess.ID,
			})
			sess.SetState(protocol.DeviceStateListening)
		}()
	})

	client.SetOnChatFailed(func(errMsg string) {
		sess.SendTextToDevice(map[string]interface{}{
			"type": "tts", "state": "stop", "session_id": sess.ID,
		})
		sess.SendTextToDevice(map[string]interface{}{
			"type": "error", "error": errMsg,
		})
	})

	client.SetOnChatOpened(func() {
		s.publishAdminEvent(admin.EventCozeConnected, sess.ID, sess.DeviceID, sess.GetClientIP())
	})

	// VAD 检测到说话结束 → 自动触发音频处理
	client.SetOnVADStopped(func() {
		sess.Logger.Info("VAD 检测到说话结束，开始处理音频")
		client.StopListening()
		sess.SetState(protocol.DeviceStateSpeaking)
		sess.SendTextToDevice(map[string]interface{}{
			"type": "tts", "state": "start", "session_id": sess.ID,
		})
		client.ProcessAccumulatedAudio()
	})
}

// ===================== 消息处理 =====================

func (s *Server) handleAudioData(sess *session.Session, client *openclaw.Client, data []byte) {
	var payload []byte
	switch sess.ProtocolVersion {
	case 2:
		_, _, _, p, err := audio.ParseBinaryV2(data)
		if err != nil {
			sess.Logger.Error("parse V2 audio failed", zap.Error(err))
			return
		}
		payload = p
	case 3:
		_, p, err := audio.ParseBinaryV3(data)
		if err != nil {
			sess.Logger.Error("parse V3 audio failed", zap.Error(err))
			return
		}
		payload = p
	default:
		payload = data
	}
	sess.Logger.Debug("收到音频帧",
		zap.Int("raw_len", len(data)),
		zap.Int("payload_len", len(payload)),
		zap.Int("proto_ver", sess.ProtocolVersion))
	client.SendAudio(payload)
}

func (s *Server) handleTextMessage(sess *session.Session, client *openclaw.Client, data []byte) {
	var baseMsg protocol.XiaozhiBaseMessage
	if err := json.Unmarshal(data, &baseMsg); err != nil {
		sess.Logger.Error("parse message failed", zap.Error(err))
		return
	}

	sess.Logger.Info("收到设备消息", zap.String("msg_type", string(baseMsg.Type)))

	switch baseMsg.Type {
	case protocol.XiaozhiMsgHello:
		s.handleHello(sess, client, data)
	case protocol.XiaozhiMsgListen:
		s.handleListen(sess, client, data)
	case protocol.XiaozhiMsgAbort:
		sess.Logger.Info("设备中断")
		client.StopListening()
		client.ClearAudioBuffer()
		sess.SetState(protocol.DeviceStateListening)
	case protocol.XiaozhiMsgMicStop:
		sess.Logger.Info("麦克风停止，开始处理音频")
		sess.SetState(protocol.DeviceStateSpeaking)
		sess.SendTextToDevice(map[string]interface{}{
			"type": "tts", "state": "start", "session_id": sess.ID,
		})
		client.ProcessAccumulatedAudio()
	default:
		sess.Logger.Warn("未知消息类型", zap.String("msg_type", string(baseMsg.Type)))
	}
}

func (s *Server) handleHello(sess *session.Session, client *openclaw.Client, data []byte) {
	var msg protocol.XiaozhiHelloMessage
	if err := json.Unmarshal(data, &msg); err != nil {
		sess.Logger.Error("parse hello failed", zap.Error(err))
		return
	}

	sess.ProtocolVersion = msg.Version
	sess.Features = msg.Features
	sess.AudioParams = msg.AudioParams

	sess.Logger.Info("设备 Hello 握手",
		zap.Int("version", msg.Version),
		zap.Any("features", msg.Features),
		zap.Any("audio_params", msg.AudioParams))

	serverHello := protocol.XiaozhiServerHello{
		XiaozhiBaseMessage: protocol.XiaozhiBaseMessage{
			Type: protocol.XiaozhiMsgHello, SessionID: sess.ID,
		},
		Transport: "websocket",
		AudioParams: &protocol.XiaozhiAudioParams{
			Format: "opus", SampleRate: 16000, Channels: 1, FrameDuration: 60,
		},
	}
	if err := sess.SendTextToDevice(serverHello); err != nil {
		sess.Logger.Error("send server hello failed", zap.Error(err))
	}
	sess.SetState(protocol.DeviceStateListening)
}

func (s *Server) handleListen(sess *session.Session, client *openclaw.Client, data []byte) {
	var msg protocol.XiaozhiListenMessage
	if err := json.Unmarshal(data, &msg); err != nil {
		sess.Logger.Error("parse listen failed", zap.Error(err))
		return
	}

	sess.Logger.Info("listen 事件", zap.String("state", string(msg.State)), zap.String("text", msg.Text))

	switch msg.State {
	case protocol.ListenStateStart:
		sess.Logger.Info("开始录音（listen.start），激活 VAD")
		sess.SetState(protocol.DeviceStateListening)
		client.StartListening() // 清空缓冲 + 激活 VAD

	case protocol.ListenStateStop:
		// 设备主动发送 listen.stop（保留兼容）
		sess.Logger.Info("录音结束（listen.stop），开始处理音频")
		client.StopListening() // 先停 VAD 防止重复触发
		sess.SetState(protocol.DeviceStateSpeaking)
		sess.SendTextToDevice(map[string]interface{}{
			"type": "tts", "state": "start", "session_id": sess.ID,
		})
		client.ProcessAccumulatedAudio()

	case protocol.ListenStateDetect:
		sess.Logger.Info("唤醒词检测", zap.String("text", msg.Text))
	}
}

// ===================== Admin =====================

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

	sessionProvider := admin.NewSessionManagerAdapter(
		func(f func(detail admin.SessionDetail) bool) {
			s.sessionManager.Range(func(sess *session.Session) bool {
				return f(admin.SessionDetail{
					ID:           sess.ID,
					DeviceID:     sess.DeviceID,
					ClientID:     sess.ClientID,
					ClientIP:     sess.GetClientIP(),
					State:        sess.GetState().String(),
					CreatedAt:    sess.CreatedAt,
					LastActiveAt: sess.GetLastActiveAt(),
					ChatCount:    sess.ChatCount,
					FailedChats:  sess.FailedChats,
					LastChatAt:   sess.LastChatAt,
				})
			})
		},
		func(sessionID string) (admin.SessionDetail, bool) {
			sess, ok := s.sessionManager.Get(sessionID)
			if !ok {
				return admin.SessionDetail{}, false
			}
			return admin.SessionDetail{
				ID:           sess.ID,
				DeviceID:     sess.DeviceID,
				ClientID:     sess.ClientID,
				ClientIP:     sess.GetClientIP(),
				State:        sess.GetState().String(),
				CreatedAt:    sess.CreatedAt,
				LastActiveAt: sess.GetLastActiveAt(),
				ChatCount:    sess.ChatCount,
				FailedChats:  sess.FailedChats,
				LastChatAt:   sess.LastChatAt,
			}, true
		},
		func(sessionID string) error {
			if _, ok := s.sessionManager.Get(sessionID); !ok {
				return fmt.Errorf("session not found: %s", sessionID)
			}
			s.sessionManager.Remove(sessionID)
			return nil
		},
	)

	statsProvider := admin.NewConnectionMonitorAdapter(
		func() int64 { return s.connMonitor.GetCurrentConnections() },
		func() int64 { return int64(s.cfg.Server.MaxConnections) },
		func() int { return s.connMonitor.GetUniqueIPCount() },
	)

	s.adminPlugin.SetSessionProvider(sessionProvider)
	s.adminPlugin.SetStatsProvider(statsProvider)
	s.adminEventBus = admin.NewNoopEventBus()

	go func() {
		defer func() {
			if r := recover(); r != nil {
				logger.Error("admin panic", zap.Any("recover", r))
			}
		}()
		if err := s.adminPlugin.Start(); err != nil {
			logger.Warn("admin start failed", zap.Error(err))
			return
		}
		s.adminEventBus = s.adminPlugin.GetEventBus()
		logger.Info("admin system started", zap.Int("port", s.cfg.Admin.Port))
	}()
}

func (s *Server) publishAdminEvent(eventType admin.EventType, sessionID, deviceID, clientIP string) {
	if s.adminEventBus == nil {
		return
	}
	s.adminEventBus.Publish(
		admin.NewEvent(eventType).
			WithSession(sessionID, deviceID).
			WithClientIP(clientIP),
	)
}

func getClientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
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
	return r.RemoteAddr
}
