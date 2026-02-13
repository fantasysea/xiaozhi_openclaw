package session

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/config"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/coze"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/protocol"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/pkg/logger"
)

// AudioFlowControl 音频流控状态
type AudioFlowControl struct {
	startTime     time.Time // 开始时间
	packetCount   int       // 已发送包数
	frameDuration int       // 帧时长(ms)
	muted         bool      // 是否静音（abort后设置，跳过剩余音频）
}

// ConversationState Redis 中存储的会话状态
type ConversationState struct {
	ConversationID  string `json:"conversation_id"`  // Coze 会话 ID
	HadConversation bool   `json:"had_conversation"` // 是否有过对话
	DisconnectTime  int64  `json:"disconnect_time"`  // 断开时间戳（Unix 秒）
}

// ConversationCheckResult 检查会话状态的结果
type ConversationCheckResult struct {
	ShouldReuse     bool   // 是否应该复用会话
	ConversationID  string // 可复用的 conversation_id（如果 ShouldReuse=true）
	NeedSaveMemory  bool   // 是否需要调用 SaveMemory（上一次会话超过重连窗口）
	HadConversation bool   // 上一次会话是否有对话（用于判断是否需要 SaveMemory）
}

// Session 表示一个设备会话
type Session struct {
	ID              string                       `json:"id"`
	DeviceID        string                       `json:"device_id"`
	ClientID        string                       `json:"client_id"`
	ClientIP        string                       `json:"client_ip"` // 客户端 IP
	State           protocol.DeviceState         `json:"state"`
	ProtocolVersion int                          `json:"protocol_version"`
	Features        *protocol.XiaozhiFeatures    `json:"features,omitempty"`
	AudioParams     *protocol.XiaozhiAudioParams `json:"audio_params,omitempty"`
	CreatedAt       time.Time                    `json:"created_at"`
	LastActiveAt    time.Time                    `json:"last_active_at"`

	// 会话级别日志器（自动携带 session_id, device_id, trace_id）
	Logger *logger.SessionLogger `json:"-"`

	// WebSocket连接（不序列化）
	deviceConn *websocket.Conn

	// Coze会话信息
	CozeConversationID string `json:"coze_conversation_id,omitempty"`
	CozeChatID         string `json:"coze_chat_id,omitempty"`

	// Coze 连接状态
	CozeConnected   bool      `json:"coze_connected"`
	CozeConnectedAt time.Time `json:"coze_connected_at,omitempty"`

	// MCP 桥接器（使用 any 避免循环导入）
	mcpBridge any

	// Coze 客户端（用于外部触发语音事件）
	cozeClient *coze.Client

	// 对话统计
	ChatCount   int       `json:"chat_count"`             // 对话次数
	FailedChats int       `json:"failed_chats"`           // 失败对话次数
	LastChatAt  time.Time `json:"last_chat_at,omitempty"` // 最后对话时间

	// 音频缓冲区
	audioBuffer []byte
	audioMu     sync.Mutex

	// 音频流控
	audioFlowControl *AudioFlowControl
	audioFlowMu      sync.Mutex

	// 音频发送队列 - 避免阻塞Coze的receiveLoop
	audioSendChan chan []byte

	// 音频队列追踪 - 用于判断何时真正发送完成
	audioPending      int64 // 待发送的音频包数量
	audioPendingMu    sync.Mutex
	audioDrainChan    chan struct{} // 音频队列排空信号
	audioDrainWaiting bool          // 是否有人在等待队列排空

	// 语音停止时间 & 麦克风自动关闭
	lastSpeechStoppedAt time.Time
	micMu               sync.Mutex
	micTimer            *time.Timer
	onMicAutoStop       func() // mic 自动关闭时的回调（用于关闭 Coze 连接）
	hadConversation     bool   // 是否有过对话（收到过STT识别结果）

	// Prompt cache
	lastPrompt string
	promptMu   sync.RWMutex

	// Coze 空闲定时器 - Coze 连接后一直没说话的情况
	idleTimer     *time.Timer
	idleTimerMu   sync.Mutex
	onIdleTimeout func() // 空闲超时时的回调

	// 取消函数
	cancel context.CancelFunc
	ctx    context.Context

	// 发送通道
	sendChan chan []byte

	// 关闭标志
	closed  bool
	closeMu sync.RWMutex

	// WebSocket 写锁 - 保护并发写操作
	writeMu sync.Mutex

	// Coze 重连节流
	lastCozeReconnectAt time.Time  // 上次尝试重连的时间
	cozeReconnectMu     sync.Mutex // 保护重连时间

	// Mic stop 确认机制（用于 Coze 空闲断开后等待设备确认）
	waitingMicStopConfirm bool      // 是否正在等待 mic_stop 确认
	micStopConfirmAt      time.Time // 开始等待的时间
	micStopMu             sync.Mutex

	// 会话复用相关
	shouldClearConversation bool // 正常断开时设为 true，表示需要清理 Redis 中的 conversation_id
}

// NewSession 创建新会话
func NewSession(deviceConn *websocket.Conn, deviceID, clientID string) *Session {
	ctx, cancel := context.WithCancel(context.Background())
	sessID := uuid.New().String()
	sess := &Session{
		ID:             sessID,
		DeviceID:       deviceID,
		ClientID:       clientID,
		State:          protocol.DeviceStateIdle,
		CreatedAt:      time.Now(),
		LastActiveAt:   time.Now(),
		deviceConn:     deviceConn,
		cancel:         cancel,
		ctx:            ctx,
		sendChan:       make(chan []byte, 256),
		audioSendChan:  make(chan []byte, 500), // 音频发送队列，缓冲500个包
		audioBuffer:    make([]byte, 0, 4096),
		audioDrainChan: make(chan struct{}, 1), // 用于通知音频队列排空
		Logger:         logger.NewSessionLogger(sessID, deviceID),
	}

	// 启动音频发送协程
	go sess.audioSendLoop()

	return sess
}

// Context 返回会话上下文
func (s *Session) Context() context.Context {
	return s.ctx
}

// Close 关闭会话
func (s *Session) Close() {
	s.closeMu.Lock()
	if s.closed {
		s.closeMu.Unlock()
		return
	}
	s.closed = true
	s.closeMu.Unlock()

	// 停止麦克风自动关闭定时器
	s.micMu.Lock()
	if s.micTimer != nil {
		s.micTimer.Stop()
		s.micTimer = nil
	}
	s.micMu.Unlock()

	// 停止 Coze 空闲定时器
	s.CancelIdleTimer()

	s.cancel()
	close(s.sendChan)
	if s.deviceConn != nil {
		s.deviceConn.Close()
	}
}

// IsClosed 检查会话是否已关闭
func (s *Session) IsClosed() bool {
	s.closeMu.RLock()
	defer s.closeMu.RUnlock()
	return s.closed
}

// SendToDevice 发送消息到设备
func (s *Session) SendToDevice(data []byte) error {
	s.closeMu.RLock()
	if s.closed {
		s.closeMu.RUnlock()
		return nil
	}
	s.closeMu.RUnlock()

	select {
	case s.sendChan <- data:
		return nil
	case <-s.ctx.Done():
		return s.ctx.Err()
	default:
		s.Logger.Warn("send channel full, dropping message")
		return nil
	}
}

// SendTextToDevice 发送文本消息到设备（直接发送TextMessage）
func (s *Session) SendTextToDevice(msg interface{}) error {
	s.closeMu.RLock()
	if s.closed || s.deviceConn == nil {
		s.closeMu.RUnlock()
		return nil
	}
	conn := s.deviceConn
	s.closeMu.RUnlock()

	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}

	// 加写锁，防止并发写 WebSocket
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	// 设置写入超时
	conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	err = conn.WriteMessage(websocket.TextMessage, data)
	conn.SetWriteDeadline(time.Time{})
	return err
}

// SendBinaryToDevice 发送二进制消息到设备
func (s *Session) SendBinaryToDevice(data []byte) error {
	s.closeMu.RLock()
	if s.closed || s.deviceConn == nil {
		s.closeMu.RUnlock()
		return nil
	}
	conn := s.deviceConn
	s.closeMu.RUnlock()

	// 加写锁，防止并发写 WebSocket
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	// 设置写入超时（每次写入前重置）
	conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	err := conn.WriteMessage(websocket.BinaryMessage, data)
	// 清除超时
	conn.SetWriteDeadline(time.Time{})
	return err
}

// SendPing 发送 Ping 消息到设备（心跳）
func (s *Session) SendPing() error {
	s.closeMu.RLock()
	if s.closed || s.deviceConn == nil {
		s.closeMu.RUnlock()
		return nil
	}
	conn := s.deviceConn
	s.closeMu.RUnlock()

	// 加写锁，防止并发写 WebSocket
	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	err := conn.WriteMessage(websocket.PingMessage, nil)
	conn.SetWriteDeadline(time.Time{})
	return err
}

// GetSendChan 获取发送通道
func (s *Session) GetSendChan() <-chan []byte {
	return s.sendChan
}

// GetDeviceConn 获取设备连接
func (s *Session) GetDeviceConn() *websocket.Conn {
	return s.deviceConn
}

// UpdateLastActive 更新最后活跃时间
func (s *Session) UpdateLastActive() {
	s.LastActiveAt = time.Now()
}

// GetLastActiveAt 获取最后活跃时间
func (s *Session) GetLastActiveAt() time.Time {
	return s.LastActiveAt
}

// GetState 获取当前状态
func (s *Session) GetState() protocol.DeviceState {
	return s.State
}

// SetState 设置状态
func (s *Session) SetState(state protocol.DeviceState) {
	s.State = state
	s.Logger.Debug("session state changed",
		zap.String("state", state.String()))
}

// SetMCPBridge 设置 MCP 桥接器
func (s *Session) SetMCPBridge(bridge any) {
	s.mcpBridge = bridge
}

// GetMCPBridge 获取 MCP 桥接器
func (s *Session) GetMCPBridge() any {
	return s.mcpBridge
}

// SetCozeClient 设置 Coze 客户端
func (s *Session) SetCozeClient(client *coze.Client) {
	s.cozeClient = client
}

// GetCozeClient 获取 Coze 客户端
func (s *Session) GetCozeClient() *coze.Client {
	return s.cozeClient
}

// AppendAudioBuffer 追加音频数据到缓冲区
func (s *Session) AppendAudioBuffer(data []byte) {
	s.audioMu.Lock()
	defer s.audioMu.Unlock()
	s.audioBuffer = append(s.audioBuffer, data...)
}

// GetAndClearAudioBuffer 获取并清空音频缓冲区
func (s *Session) GetAndClearAudioBuffer() []byte {
	s.audioMu.Lock()
	defer s.audioMu.Unlock()
	data := s.audioBuffer
	s.audioBuffer = make([]byte, 0, 4096)
	return data
}

// ResetAudioFlowControl 重置音频流控状态（新的音频响应开始时调用）
func (s *Session) ResetAudioFlowControl(frameDuration int) {
	s.audioFlowMu.Lock()
	defer s.audioFlowMu.Unlock()
	s.audioFlowControl = &AudioFlowControl{
		startTime:     time.Now(),
		packetCount:   0,
		frameDuration: frameDuration,
		muted:         false, // 清除静音标志
	}
}

// MuteAudio 静音音频输出（abort时调用，跳过剩余的音频包）
func (s *Session) MuteAudio() {
	s.audioFlowMu.Lock()
	if s.audioFlowControl != nil {
		s.audioFlowControl.muted = true
	}
	s.audioFlowMu.Unlock()

	// 清空音频发送队列，并同步清空计数
	droppedCount := 0
	for {
		select {
		case <-s.audioSendChan:
			droppedCount++
		default:
			goto done
		}
	}
done:
	// 减少待发送计数
	if droppedCount > 0 {
		s.audioPendingMu.Lock()
		s.audioPending -= int64(droppedCount)
		if s.audioPending < 0 {
			s.audioPending = 0
		}
		// 如果有人在等待队列排空，通知它
		if s.audioPending <= 0 && s.audioDrainWaiting {
			select {
			case s.audioDrainChan <- struct{}{}:
			default:
			}
			s.audioDrainWaiting = false
		}
		s.audioPendingMu.Unlock()

		s.Logger.Debug("muted audio, dropped packets",
			zap.Int("dropped_count", droppedCount))
	}
}

// SendAudioWithFlowControl 带流控的音频发送 - 放入队列，不阻塞
func (s *Session) SendAudioWithFlowControl(data []byte) error {
	s.closeMu.RLock()
	if s.closed {
		s.closeMu.RUnlock()
		return nil
	}
	s.closeMu.RUnlock()

	// 检查是否静音
	s.audioFlowMu.Lock()
	if s.audioFlowControl != nil && s.audioFlowControl.muted {
		s.audioFlowMu.Unlock()
		return nil
	}
	s.audioFlowMu.Unlock()

	// 增加待发送计数
	s.audioPendingMu.Lock()
	s.audioPending++
	s.audioPendingMu.Unlock()

	// 放入音频发送队列，不阻塞
	select {
	case s.audioSendChan <- data:
		return nil
	case <-s.ctx.Done():
		// 取消时减少计数
		s.audioPendingMu.Lock()
		s.audioPending--
		s.audioPendingMu.Unlock()
		return s.ctx.Err()
	default:
		// 队列满时，采样警告（每100次记录一次）
		s.Logger.SampledDebug(100, "audio send queue full, waiting...")
		select {
		case s.audioSendChan <- data:
			return nil
		case <-s.ctx.Done():
			s.audioPendingMu.Lock()
			s.audioPending--
			s.audioPendingMu.Unlock()
			return s.ctx.Err()
		case <-time.After(100 * time.Millisecond):
			s.Logger.SampledDebug(100, "audio send queue still full, dropping packet")
			s.audioPendingMu.Lock()
			s.audioPending--
			s.audioPendingMu.Unlock()
			return nil
		}
	}
}

// audioSendLoop 音频发送循环 - 专门的协程处理流控发送
func (s *Session) audioSendLoop() {
	for {
		select {
		case data := <-s.audioSendChan:
			s.sendAudioPacketWithFlowControl(data)

			// 减少待发送计数，并检查是否需要通知队列排空
			s.audioPendingMu.Lock()
			s.audioPending--
			if s.audioPending <= 0 && s.audioDrainWaiting {
				// 队列已排空，发送通知
				select {
				case s.audioDrainChan <- struct{}{}:
				default:
				}
				s.audioDrainWaiting = false
			}
			s.audioPendingMu.Unlock()

		case <-s.ctx.Done():
			return
		}
	}
}

// WaitAudioDrain 等待音频队列排空，返回 true 表示成功排空，false 表示超时或取消
func (s *Session) WaitAudioDrain(timeout time.Duration) bool {
	s.audioPendingMu.Lock()
	if s.audioPending <= 0 {
		// 队列已空
		s.audioPendingMu.Unlock()
		return true
	}
	// 设置等待标志
	s.audioDrainWaiting = true
	pending := s.audioPending
	s.audioPendingMu.Unlock()

	s.Logger.Debug("waiting for audio queue to drain",
		zap.Int64("pending_packets", pending))

	// 等待排空通知或超时
	select {
	case <-s.audioDrainChan:
		s.Logger.Debug("audio queue drained")
		return true
	case <-time.After(timeout):
		s.Logger.Warn("audio queue drain timeout")
		s.audioPendingMu.Lock()
		s.audioDrainWaiting = false
		s.audioPendingMu.Unlock()
		return false
	case <-s.ctx.Done():
		return false
	}
}

// SetHadConversation 标记有过对话（收到STT识别结果时调用）
func (s *Session) SetHadConversation() {
	s.micMu.Lock()
	s.hadConversation = true
	s.micMu.Unlock()
}

// HadConversation 返回是否有过对话
func (s *Session) HadConversation() bool {
	s.micMu.Lock()
	defer s.micMu.Unlock()
	return s.hadConversation
}

// ResetHadConversation 重置对话状态（会话结束后调用，准备开始新对话）
func (s *Session) ResetHadConversation() {
	s.micMu.Lock()
	s.hadConversation = false
	s.micMu.Unlock()
}

// ResetConversation 重置对话状态（Coze重连时调用）
func (s *Session) ResetConversation() {
	s.micMu.Lock()
	s.hadConversation = false
	s.micMu.Unlock()
}

func (s *Session) SetLastPrompt(prompt string) {
	s.promptMu.Lock()
	s.lastPrompt = prompt
	s.promptMu.Unlock()
}

func (s *Session) GetLastPrompt() string {
	s.promptMu.RLock()
	defer s.promptMu.RUnlock()
	return s.lastPrompt
}

// SetCozeConnected 设置 Coze 连接状态
func (s *Session) SetCozeConnected(connected bool) {
	s.micMu.Lock()
	defer s.micMu.Unlock()
	s.CozeConnected = connected
	if connected {
		s.CozeConnectedAt = time.Now()
	}
}

// IsCozeConnected 返回 Coze 是否连接
func (s *Session) IsCozeConnected() bool {
	s.micMu.Lock()
	defer s.micMu.Unlock()
	return s.CozeConnected
}

// IncrementChatCount 增加对话计数
func (s *Session) IncrementChatCount() {
	s.micMu.Lock()
	defer s.micMu.Unlock()
	s.ChatCount++
	s.LastChatAt = time.Now()
}

// IncrementFailedChats 增加失败对话计数
func (s *Session) IncrementFailedChats() {
	s.micMu.Lock()
	defer s.micMu.Unlock()
	s.FailedChats++
}

// GetChatStats 获取对话统计
func (s *Session) GetChatStats() (chatCount, failedChats int, lastChatAt time.Time) {
	s.micMu.Lock()
	defer s.micMu.Unlock()
	return s.ChatCount, s.FailedChats, s.LastChatAt
}

// GetClientIP 获取客户端 IP
func (s *Session) GetClientIP() string {
	return s.ClientIP
}

// SetClientIP 设置客户端 IP
func (s *Session) SetClientIP(ip string) {
	s.ClientIP = ip
}

// ScheduleMicAutoStop 在收到 input_audio_buffer.speech_stopped 后调用，
// 启动或重置麦克风自动关闭定时器（超时后发送 mic stop 给设备）
// onStop 回调用于在 mic stop 时关闭 Coze 连接（省钱）
func (s *Session) ScheduleMicAutoStop(timeout time.Duration, onStop func()) {
	if timeout <= 0 {
		return
	}

	s.Logger.Info("scheduling mic auto-stop timer",
		zap.Duration("timeout", timeout))

	now := time.Now()
	s.micMu.Lock()
	s.lastSpeechStoppedAt = now
	s.onMicAutoStop = onStop // 保存回调

	// 如果已有定时器，先停止
	if s.micTimer != nil {
		s.micTimer.Stop()
	}

	// 启动新的定时器
	s.micTimer = time.AfterFunc(timeout, func() {
		s.handleMicAutoStop(timeout)
	})
	s.micMu.Unlock()
}

// handleMicAutoStop 定时器回调：检查是否超时未再次说话，如是则发送 mic stop
func (s *Session) handleMicAutoStop(timeout time.Duration) {
	// 会话已关闭则直接返回
	if s.IsClosed() {
		return
	}

	s.micMu.Lock()
	last := s.lastSpeechStoppedAt
	s.micMu.Unlock()

	if last.IsZero() {
		return
	}

	// 如果距离最后一次 speech_stopped 的时间还没超过超时时间，忽略（可能是旧定时器触发）
	if time.Since(last) < timeout {
		return
	}

	// 设置等待 mic_stop 确认状态（防止延迟的音频数据触发重连）
	s.SetWaitingMicStopConfirm(true)
	s.Logger.Info("set waiting mic_stop confirm before sending mic stop")

	// 构造并发送 mic stop 消息
	micMsg := protocol.XiaozhiMicMessage{
		XiaozhiBaseMessage: protocol.XiaozhiBaseMessage{
			Type:      protocol.XiaozhiMsgMic,
			SessionID: s.ID,
		},
		State: "stop",
	}

	if err := s.SendTextToDevice(micMsg); err != nil {
		s.Logger.Error("failed to send mic stop message",
			zap.Error(err))
		// 发送失败也要清除等待状态
		s.ClearMicStopConfirmWait()
		return
	}

	s.Logger.Info("mic auto-stop triggered",
		zap.Bool("had_conversation", s.hadConversation))

	// 调用回调关闭 Coze 连接（省钱）
	s.micMu.Lock()
	onStop := s.onMicAutoStop
	s.micMu.Unlock()
	if onStop != nil {
		s.Logger.Info("closing Coze connection after mic auto-stop")
		onStop()
	}
}

// GetAudioPendingCount 获取待发送的音频包数量
func (s *Session) GetAudioPendingCount() int64 {
	s.audioPendingMu.Lock()
	defer s.audioPendingMu.Unlock()
	return s.audioPending
}

// ShouldAttemptCozeReconnect 检查是否应该尝试重连 Coze
// 节流逻辑：每 5 秒最多尝试一次重连，避免频繁重连
func (s *Session) ShouldAttemptCozeReconnect() bool {
	s.cozeReconnectMu.Lock()
	defer s.cozeReconnectMu.Unlock()

	now := time.Now()
	// 5秒内只允许尝试一次重连
	if now.Sub(s.lastCozeReconnectAt) < 5*time.Second {
		return false
	}

	s.lastCozeReconnectAt = now
	return true
}

// SetWaitingMicStopConfirm 设置等待 mic_stop 确认状态
func (s *Session) SetWaitingMicStopConfirm(waiting bool) {
	s.micStopMu.Lock()
	defer s.micStopMu.Unlock()

	s.waitingMicStopConfirm = waiting
	if waiting {
		s.micStopConfirmAt = time.Now()
	}
}

// IsWaitingMicStopConfirm 检查是否正在等待 mic_stop 确认
func (s *Session) IsWaitingMicStopConfirm() bool {
	s.micStopMu.Lock()
	defer s.micStopMu.Unlock()
	return s.waitingMicStopConfirm
}

// CheckMicStopConfirmTimeout 检查 mic_stop 确认是否超时
// 如果超时，自动清除等待状态，返回 true
func (s *Session) CheckMicStopConfirmTimeout(timeout time.Duration) bool {
	if timeout <= 0 {
		return false // 0 表示永远等待
	}

	s.micStopMu.Lock()
	defer s.micStopMu.Unlock()

	if !s.waitingMicStopConfirm {
		return false
	}

	if time.Since(s.micStopConfirmAt) > timeout {
		s.waitingMicStopConfirm = false
		return true
	}
	return false
}

// ClearMicStopConfirmWait 清除 mic_stop 确认等待状态（收到设备确认后调用）
func (s *Session) ClearMicStopConfirmWait() {
	s.micStopMu.Lock()
	defer s.micStopMu.Unlock()
	s.waitingMicStopConfirm = false
}

// SetShouldClearConversation 设置是否应清理 conversation_id（正常断开/超时时设为 true）
func (s *Session) SetShouldClearConversation(v bool) {
	s.micMu.Lock()
	defer s.micMu.Unlock()
	s.shouldClearConversation = v
}

// ShouldClearConversation 返回是否应清理 conversation_id
func (s *Session) ShouldClearConversation() bool {
	s.micMu.Lock()
	defer s.micMu.Unlock()
	return s.shouldClearConversation
}

// SetIdleTimer 启动 Coze 空闲定时器
// Coze 连接成功后启动，如果用户一直没说话，超时后调用回调关闭 Coze 连接（省钱）
func (s *Session) SetIdleTimer(timeout time.Duration, callback func()) {
	if timeout <= 0 {
		return
	}

	s.idleTimerMu.Lock()
	defer s.idleTimerMu.Unlock()

	s.onIdleTimeout = callback

	// 如果已有定时器，先停止
	if s.idleTimer != nil {
		s.idleTimer.Stop()
	}

	// 启动新的定时器
	s.idleTimer = time.AfterFunc(timeout, func() {
		// 检查会话是否已关闭
		if s.IsClosed() {
			return
		}

		s.idleTimerMu.Lock()
		callback := s.onIdleTimeout
		s.idleTimerMu.Unlock()

		if callback != nil {
			callback()
		}
	})
}

// CancelIdleTimer 取消 Coze 空闲定时器
// 用户开始说话或会话结束时调用
func (s *Session) CancelIdleTimer() {
	s.idleTimerMu.Lock()
	defer s.idleTimerMu.Unlock()

	if s.idleTimer != nil {
		s.idleTimer.Stop()
		s.idleTimer = nil
	}
	s.onIdleTimeout = nil
}

// sendAudioPacketWithFlowControl 实际执行流控发送
func (s *Session) sendAudioPacketWithFlowControl(data []byte) {
	s.audioFlowMu.Lock()

	// 如果流控未初始化，初始化它（默认60ms帧长）
	if s.audioFlowControl == nil {
		s.audioFlowControl = &AudioFlowControl{
			startTime:     time.Now(),
			packetCount:   0,
			frameDuration: 60, // 默认Opus 60ms帧
		}
	}

	fc := s.audioFlowControl

	// 如果已静音（abort后），跳过这个音频包
	if fc.muted {
		s.audioFlowMu.Unlock()
		return
	}

	// 计算预期发送时间
	expectedTime := fc.startTime.Add(time.Duration(fc.packetCount*fc.frameDuration) * time.Millisecond)
	now := time.Now()

	// 如果当前时间远超预期时间（超过1秒），说明是新的音频段，重置流控
	if now.Sub(expectedTime) > time.Second {
		fc.startTime = now
		fc.packetCount = 0
		expectedTime = now
	}

	// 如果还没到预期时间，等待
	if now.Before(expectedTime) {
		delay := expectedTime.Sub(now)
		s.audioFlowMu.Unlock() // 等待期间释放锁
		time.Sleep(delay)
		s.audioFlowMu.Lock()

		// 等待后再次检查静音状态（可能在等待期间被 abort）
		if s.audioFlowControl != nil && s.audioFlowControl.muted {
			s.audioFlowMu.Unlock()
			return
		}
	}

	// 更新包计数
	fc.packetCount++
	s.audioFlowMu.Unlock()

	// 发送音频包
	if err := s.SendBinaryToDevice(data); err != nil {
		// 采样记录错误（每50次记录一次）
		s.Logger.SampledDebug(50, "failed to send audio packet",
			zap.Error(err))

		// 如果是连接已断开，停止发送
		if s.ctx.Err() != nil {
			return
		}
	}
}

// Manager 会话管理器
type Manager struct {
	sessions sync.Map // map[string]*Session
	redis    *redis.Client
	cfg      *config.Config
}

// NewManager 创建会话管理器
func NewManager(cfg *config.Config) *Manager {
	m := &Manager{
		cfg: cfg,
	}

	if cfg.Redis.Enabled {
		m.redis = redis.NewClient(&redis.Options{
			Addr:     cfg.Redis.Addr,
			Password: cfg.Redis.Password,
			DB:       cfg.Redis.DB,
		})
	}

	return m
}

// Add 添加会话
func (m *Manager) Add(session *Session) {
	m.sessions.Store(session.ID, session)
	session.Logger.Info("session added")
}

// Get 获取会话
func (m *Manager) Get(sessionID string) (*Session, bool) {
	if v, ok := m.sessions.Load(sessionID); ok {
		return v.(*Session), true
	}
	return nil, false
}

// GetByDeviceID 根据设备ID获取会话
func (m *Manager) GetByDeviceID(deviceID string) (*Session, bool) {
	var found *Session
	m.sessions.Range(func(key, value interface{}) bool {
		session := value.(*Session)
		if session.DeviceID == deviceID {
			found = session
			return false
		}
		return true
	})
	return found, found != nil
}

// Remove 移除会话
func (m *Manager) Remove(sessionID string) {
	if v, ok := m.sessions.LoadAndDelete(sessionID); ok {
		session := v.(*Session)
		session.Logger.Info("session removed")
		session.Close()
	}
}

// Count 获取会话数量
func (m *Manager) Count() int {
	count := 0
	m.sessions.Range(func(key, value interface{}) bool {
		count++
		return true
	})
	return count
}

// Range 遍历所有会话
func (m *Manager) Range(f func(*Session) bool) {
	m.sessions.Range(func(key, value interface{}) bool {
		return f(value.(*Session))
	})
}

// CleanupInactive 清理不活跃的会话
func (m *Manager) CleanupInactive(timeout time.Duration) {
	now := time.Now()
	m.sessions.Range(func(key, value interface{}) bool {
		session := value.(*Session)
		if now.Sub(session.LastActiveAt) > timeout {
			m.Remove(session.ID)
		}
		return true
	})
}

// Close 关闭管理器
func (m *Manager) Close() {
	m.sessions.Range(func(key, value interface{}) bool {
		session := value.(*Session)
		session.Close()
		return true
	})

	if m.redis != nil {
		m.redis.Close()
	}
}

// conversationKey 生成 conversation_id 的 Redis key
func (m *Manager) conversationKey(deviceID string) string {
	return "coze:conversation:" + deviceID
}

// SaveConversation 保存设备的会话状态到 Redis
func (m *Manager) SaveConversation(deviceID, conversationID string, hadConversation bool) {
	if m.redis == nil || !m.cfg.Redis.SessionReuseEnabled {
		return
	}
	if deviceID == "" || conversationID == "" {
		return
	}

	ctx := context.Background()
	key := m.conversationKey(deviceID)
	ttl := m.cfg.Redis.SessionReuseTTL
	if ttl <= 0 {
		ttl = 24 * time.Hour // 默认24小时
	}

	state := ConversationState{
		ConversationID:  conversationID,
		HadConversation: hadConversation,
		DisconnectTime:  0, // 连接中，未断开
	}

	data, err := json.Marshal(state)
	if err != nil {
		logger.Error("failed to marshal conversation state",
			zap.String("device_id", deviceID),
			zap.Error(err))
		return
	}

	if err := m.redis.Set(ctx, key, data, ttl).Err(); err != nil {
		logger.Error("failed to save conversation to Redis",
			zap.String("device_id", deviceID),
			zap.String("conversation_id", conversationID),
			zap.Error(err))
	} else {
		logger.Info("saved conversation to Redis",
			zap.String("device_id", deviceID),
			zap.String("conversation_id", conversationID),
			zap.Bool("had_conversation", hadConversation),
			zap.Duration("ttl", ttl))
	}
}

// UpdateConversationHadConversation 更新会话状态中的 had_conversation 标记
func (m *Manager) UpdateConversationHadConversation(deviceID string, hadConversation bool) {
	if m.redis == nil || !m.cfg.Redis.SessionReuseEnabled {
		return
	}
	if deviceID == "" {
		return
	}

	ctx := context.Background()
	key := m.conversationKey(deviceID)

	// 读取现有状态
	data, err := m.redis.Get(ctx, key).Bytes()
	if err != nil {
		return // key 不存在或读取失败，忽略
	}

	var state ConversationState
	if err := json.Unmarshal(data, &state); err != nil {
		return
	}

	// 更新 had_conversation
	state.HadConversation = hadConversation

	// 保留原有 TTL
	ttl, _ := m.redis.TTL(ctx, key).Result()
	if ttl <= 0 {
		ttl = m.cfg.Redis.SessionReuseTTL
		if ttl <= 0 {
			ttl = 24 * time.Hour
		}
	}

	newData, _ := json.Marshal(state)
	m.redis.Set(ctx, key, newData, ttl)
}

// UpdateConversationOnDisconnect 设备断开时更新会话状态（设置断开时间）
func (m *Manager) UpdateConversationOnDisconnect(deviceID string, hadConversation bool) {
	if m.redis == nil || !m.cfg.Redis.SessionReuseEnabled {
		return
	}
	if deviceID == "" {
		return
	}

	ctx := context.Background()
	key := m.conversationKey(deviceID)

	// 读取现有状态
	data, err := m.redis.Get(ctx, key).Bytes()
	if err != nil {
		logger.Debug("no conversation state found on disconnect",
			zap.String("device_id", deviceID))
		return
	}

	var state ConversationState
	if err := json.Unmarshal(data, &state); err != nil {
		logger.Error("failed to unmarshal conversation state",
			zap.String("device_id", deviceID),
			zap.Error(err))
		return
	}

	// 更新断开时间和对话状态
	state.DisconnectTime = time.Now().Unix()
	if hadConversation {
		state.HadConversation = true
	}

	// 保留原有 TTL
	ttl, _ := m.redis.TTL(ctx, key).Result()
	if ttl <= 0 {
		ttl = m.cfg.Redis.SessionReuseTTL
		if ttl <= 0 {
			ttl = 24 * time.Hour
		}
	}

	newData, _ := json.Marshal(state)
	if err := m.redis.Set(ctx, key, newData, ttl).Err(); err != nil {
		logger.Error("failed to update conversation on disconnect",
			zap.String("device_id", deviceID),
			zap.Error(err))
	} else {
		logger.Info("updated conversation state on disconnect",
			zap.String("device_id", deviceID),
			zap.String("conversation_id", state.ConversationID),
			zap.Bool("had_conversation", state.HadConversation),
			zap.Int64("disconnect_time", state.DisconnectTime))
	}
}

// CheckConversationOnConnect 设备连接时检查会话状态，决定是否复用会话以及是否需要 SaveMemory
func (m *Manager) CheckConversationOnConnect(deviceID string) ConversationCheckResult {
	result := ConversationCheckResult{}

	if m.redis == nil || !m.cfg.Redis.SessionReuseEnabled {
		return result
	}
	if deviceID == "" {
		return result
	}

	ctx := context.Background()
	key := m.conversationKey(deviceID)

	// 读取会话状态
	data, err := m.redis.Get(ctx, key).Bytes()
	if err == redis.Nil {
		// key 不存在，新会话
		logger.Debug("no existing conversation found",
			zap.String("device_id", deviceID))
		return result
	} else if err != nil {
		logger.Error("failed to get conversation from Redis",
			zap.String("device_id", deviceID),
			zap.Error(err))
		return result
	}

	var state ConversationState
	if err := json.Unmarshal(data, &state); err != nil {
		// 可能是旧版本的简单字符串格式，尝试兼容
		logger.Debug("failed to unmarshal conversation state, trying legacy format",
			zap.String("device_id", deviceID),
			zap.Error(err))
		// 旧格式：直接存储 conversation_id 字符串
		result.ShouldReuse = true
		result.ConversationID = string(data)
		return result
	}

	result.HadConversation = state.HadConversation

	// 检查是否在重连窗口内
	reconnectWindow := m.cfg.Redis.ReconnectWindow
	if reconnectWindow <= 0 {
		reconnectWindow = 2 * time.Minute // 默认2分钟
	}

	// 如果 disconnect_time 为 0，说明上一次连接没有正常断开（可能是服务器重启等），直接复用
	if state.DisconnectTime == 0 {
		logger.Info("reusing conversation (no disconnect time recorded)",
			zap.String("device_id", deviceID),
			zap.String("conversation_id", state.ConversationID))
		result.ShouldReuse = true
		result.ConversationID = state.ConversationID
		return result
	}

	elapsed := time.Since(time.Unix(state.DisconnectTime, 0))

	if elapsed < reconnectWindow {
		// 在重连窗口内，复用会话
		logger.Info("reusing conversation (within reconnect window)",
			zap.String("device_id", deviceID),
			zap.String("conversation_id", state.ConversationID),
			zap.Duration("elapsed", elapsed),
			zap.Duration("reconnect_window", reconnectWindow))
		result.ShouldReuse = true
		result.ConversationID = state.ConversationID
	} else {
		// 超过重连窗口，需要新会话
		logger.Info("conversation expired (outside reconnect window)",
			zap.String("device_id", deviceID),
			zap.String("conversation_id", state.ConversationID),
			zap.Duration("elapsed", elapsed),
			zap.Duration("reconnect_window", reconnectWindow),
			zap.Bool("had_conversation", state.HadConversation))
		result.ShouldReuse = false
		result.NeedSaveMemory = state.HadConversation // 只有有过对话才需要 SaveMemory
		// 清除过期的会话状态
		m.ClearConversation(deviceID)
	}

	return result
}

// ClearConversation 从 Redis 删除设备的 conversation 状态
func (m *Manager) ClearConversation(deviceID string) {
	if m.redis == nil || !m.cfg.Redis.SessionReuseEnabled {
		return
	}
	if deviceID == "" {
		return
	}

	ctx := context.Background()
	key := m.conversationKey(deviceID)

	if err := m.redis.Del(ctx, key).Err(); err != nil {
		logger.Error("failed to clear conversation from Redis",
			zap.String("device_id", deviceID),
			zap.Error(err))
	} else {
		logger.Info("cleared conversation from Redis",
			zap.String("device_id", deviceID))
	}
}

// pendingSaveMemoryKey 返回待处理 SaveMemory 队列的 Redis key
func (m *Manager) pendingSaveMemoryKey() string {
	return "coze:pending_save_memory"
}

// AddPendingSaveMemory 将设备加入待处理 SaveMemory 队列
// executeAt: 应该执行 SaveMemory 的时间（即 disconnect_time + reconnect_window）
func (m *Manager) AddPendingSaveMemory(deviceID string, executeAt time.Time) {
	if m.redis == nil || !m.cfg.Redis.SessionReuseEnabled {
		return
	}
	if deviceID == "" {
		return
	}

	ctx := context.Background()
	key := m.pendingSaveMemoryKey()

	// 使用 ZADD 添加到有序集合，score 为执行时间戳
	if err := m.redis.ZAdd(ctx, key, redis.Z{
		Score:  float64(executeAt.Unix()),
		Member: deviceID,
	}).Err(); err != nil {
		logger.Error("failed to add pending save memory",
			zap.String("device_id", deviceID),
			zap.Error(err))
	} else {
		logger.Debug("added pending save memory",
			zap.String("device_id", deviceID),
			zap.Time("execute_at", executeAt))
	}
}

// RemovePendingSaveMemory 从待处理队列中移除设备（设备重连时调用）
func (m *Manager) RemovePendingSaveMemory(deviceID string) {
	if m.redis == nil || !m.cfg.Redis.SessionReuseEnabled {
		return
	}
	if deviceID == "" {
		return
	}

	ctx := context.Background()
	key := m.pendingSaveMemoryKey()

	if err := m.redis.ZRem(ctx, key, deviceID).Err(); err != nil {
		logger.Error("failed to remove pending save memory",
			zap.String("device_id", deviceID),
			zap.Error(err))
	} else {
		logger.Debug("removed pending save memory",
			zap.String("device_id", deviceID))
	}
}

// GetExpiredPendingSaveMemory 获取已超时的待处理 SaveMemory 任务
// 返回应该执行 SaveMemory 的 device_id 列表
func (m *Manager) GetExpiredPendingSaveMemory() []string {
	if m.redis == nil || !m.cfg.Redis.SessionReuseEnabled {
		return nil
	}

	ctx := context.Background()
	key := m.pendingSaveMemoryKey()
	now := float64(time.Now().Unix())

	// 获取 score <= now 的所有成员（即已超时的任务）
	result, err := m.redis.ZRangeByScore(ctx, key, &redis.ZRangeBy{
		Min: "-inf",
		Max: fmt.Sprintf("%f", now),
	}).Result()
	if err != nil {
		logger.Error("failed to get expired pending save memory",
			zap.Error(err))
		return nil
	}

	return result
}

// RemoveExpiredPendingSaveMemory 移除已超时的待处理 SaveMemory 任务
func (m *Manager) RemoveExpiredPendingSaveMemory(deviceIDs []string) {
	if m.redis == nil || !m.cfg.Redis.SessionReuseEnabled {
		return
	}
	if len(deviceIDs) == 0 {
		return
	}

	ctx := context.Background()
	key := m.pendingSaveMemoryKey()

	// 转换为 interface{} 切片
	members := make([]interface{}, len(deviceIDs))
	for i, id := range deviceIDs {
		members[i] = id
	}

	if err := m.redis.ZRem(ctx, key, members...).Err(); err != nil {
		logger.Error("failed to remove expired pending save memory",
			zap.Error(err))
	}
}

// IsDeviceConnected 检查设备是否有活跃连接
func (m *Manager) IsDeviceConnected(deviceID string) bool {
	_, ok := m.GetByDeviceID(deviceID)
	return ok
}
