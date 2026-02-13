package session

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/config"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/protocol"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/pkg/logger"
)

// AudioFlowControl 音频流控状态
type AudioFlowControl struct {
	startTime     time.Time
	packetCount   int
	frameDuration int  // 帧时长(ms)
	muted         bool // abort 后跳过剩余音频
}

// Session 表示一个设备会话
type Session struct {
	ID              string                       `json:"id"`
	DeviceID        string                       `json:"device_id"`
	ClientID        string                       `json:"client_id"`
	ClientIP        string                       `json:"client_ip"`
	State           protocol.DeviceState         `json:"state"`
	ProtocolVersion int                          `json:"protocol_version"`
	Features        *protocol.XiaozhiFeatures    `json:"features,omitempty"`
	AudioParams     *protocol.XiaozhiAudioParams `json:"audio_params,omitempty"`
	CreatedAt       time.Time                    `json:"created_at"`
	LastActiveAt    time.Time                    `json:"last_active_at"`

	Logger *logger.SessionLogger `json:"-"`

	// WebSocket 连接
	deviceConn *websocket.Conn

	// 对话统计
	ChatCount   int       `json:"chat_count"`
	FailedChats int       `json:"failed_chats"`
	LastChatAt  time.Time `json:"last_chat_at,omitempty"`

	// 音频流控
	audioFlowControl *AudioFlowControl
	audioFlowMu      sync.Mutex

	// 音频发送队列
	audioSendChan chan []byte

	// 音频队列追踪
	audioPending      int64
	audioPendingMu    sync.Mutex
	audioDrainChan    chan struct{}
	audioDrainWaiting bool

	// 取消与发送
	cancel   context.CancelFunc
	ctx      context.Context
	sendChan chan []byte

	// 关闭标志
	closed  bool
	closeMu sync.RWMutex

	// WebSocket 写锁
	writeMu sync.Mutex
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
		audioSendChan:  make(chan []byte, 500),
		audioDrainChan: make(chan struct{}, 1),
		Logger:         logger.NewSessionLogger(sessID, deviceID),
	}
	go sess.audioSendLoop()
	return sess
}

func (s *Session) Context() context.Context { return s.ctx }

func (s *Session) Close() {
	s.closeMu.Lock()
	if s.closed {
		s.closeMu.Unlock()
		return
	}
	s.closed = true
	s.closeMu.Unlock()

	s.cancel()
	close(s.sendChan)
	if s.deviceConn != nil {
		s.deviceConn.Close()
	}
}

func (s *Session) IsClosed() bool {
	s.closeMu.RLock()
	defer s.closeMu.RUnlock()
	return s.closed
}

// ===================== 消息发送 =====================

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

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	err = conn.WriteMessage(websocket.TextMessage, data)
	conn.SetWriteDeadline(time.Time{})
	return err
}

func (s *Session) SendBinaryToDevice(data []byte) error {
	s.closeMu.RLock()
	if s.closed || s.deviceConn == nil {
		s.closeMu.RUnlock()
		return nil
	}
	conn := s.deviceConn
	s.closeMu.RUnlock()

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	err := conn.WriteMessage(websocket.BinaryMessage, data)
	conn.SetWriteDeadline(time.Time{})
	return err
}

func (s *Session) SendPing() error {
	s.closeMu.RLock()
	if s.closed || s.deviceConn == nil {
		s.closeMu.RUnlock()
		return nil
	}
	conn := s.deviceConn
	s.closeMu.RUnlock()

	s.writeMu.Lock()
	defer s.writeMu.Unlock()

	conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	err := conn.WriteMessage(websocket.PingMessage, nil)
	conn.SetWriteDeadline(time.Time{})
	return err
}

func (s *Session) GetSendChan() <-chan []byte   { return s.sendChan }
func (s *Session) GetDeviceConn() *websocket.Conn { return s.deviceConn }
func (s *Session) UpdateLastActive()             { s.LastActiveAt = time.Now() }
func (s *Session) GetLastActiveAt() time.Time    { return s.LastActiveAt }
func (s *Session) GetClientIP() string           { return s.ClientIP }
func (s *Session) SetClientIP(ip string)         { s.ClientIP = ip }

func (s *Session) GetState() protocol.DeviceState { return s.State }
func (s *Session) SetState(state protocol.DeviceState) {
	s.State = state
	s.Logger.Debug("state changed", zap.String("state", state.String()))
}

// ===================== 音频流控 =====================

func (s *Session) ResetAudioFlowControl(frameDuration int) {
	s.audioFlowMu.Lock()
	defer s.audioFlowMu.Unlock()
	s.audioFlowControl = &AudioFlowControl{
		startTime:     time.Now(),
		frameDuration: frameDuration,
	}
}

func (s *Session) MuteAudio() {
	s.audioFlowMu.Lock()
	if s.audioFlowControl != nil {
		s.audioFlowControl.muted = true
	}
	s.audioFlowMu.Unlock()

	dropped := 0
	for {
		select {
		case <-s.audioSendChan:
			dropped++
		default:
			goto done
		}
	}
done:
	if dropped > 0 {
		s.audioPendingMu.Lock()
		s.audioPending -= int64(dropped)
		if s.audioPending < 0 {
			s.audioPending = 0
		}
		if s.audioPending <= 0 && s.audioDrainWaiting {
			select {
			case s.audioDrainChan <- struct{}{}:
			default:
			}
			s.audioDrainWaiting = false
		}
		s.audioPendingMu.Unlock()
	}
}

func (s *Session) SendAudioWithFlowControl(data []byte) error {
	s.closeMu.RLock()
	if s.closed {
		s.closeMu.RUnlock()
		return nil
	}
	s.closeMu.RUnlock()

	s.audioFlowMu.Lock()
	if s.audioFlowControl != nil && s.audioFlowControl.muted {
		s.audioFlowMu.Unlock()
		return nil
	}
	s.audioFlowMu.Unlock()

	s.audioPendingMu.Lock()
	s.audioPending++
	s.audioPendingMu.Unlock()

	select {
	case s.audioSendChan <- data:
		return nil
	case <-s.ctx.Done():
		s.audioPendingMu.Lock()
		s.audioPending--
		s.audioPendingMu.Unlock()
		return s.ctx.Err()
	default:
		s.Logger.SampledDebug(100, "audio queue full, waiting...")
		select {
		case s.audioSendChan <- data:
			return nil
		case <-s.ctx.Done():
			s.audioPendingMu.Lock()
			s.audioPending--
			s.audioPendingMu.Unlock()
			return s.ctx.Err()
		case <-time.After(100 * time.Millisecond):
			s.Logger.SampledDebug(100, "audio queue full, dropping")
			s.audioPendingMu.Lock()
			s.audioPending--
			s.audioPendingMu.Unlock()
			return nil
		}
	}
}

func (s *Session) audioSendLoop() {
	for {
		select {
		case data := <-s.audioSendChan:
			s.sendAudioPacketWithFlowControl(data)
			s.audioPendingMu.Lock()
			s.audioPending--
			if s.audioPending <= 0 && s.audioDrainWaiting {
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

func (s *Session) WaitAudioDrain(timeout time.Duration) bool {
	s.audioPendingMu.Lock()
	if s.audioPending <= 0 {
		s.audioPendingMu.Unlock()
		return true
	}
	s.audioDrainWaiting = true
	s.audioPendingMu.Unlock()

	select {
	case <-s.audioDrainChan:
		return true
	case <-time.After(timeout):
		s.audioPendingMu.Lock()
		s.audioDrainWaiting = false
		s.audioPendingMu.Unlock()
		return false
	case <-s.ctx.Done():
		return false
	}
}

func (s *Session) sendAudioPacketWithFlowControl(data []byte) {
	s.audioFlowMu.Lock()

	if s.audioFlowControl == nil {
		s.audioFlowControl = &AudioFlowControl{
			startTime:     time.Now(),
			frameDuration: 60,
		}
	}

	fc := s.audioFlowControl
	if fc.muted {
		s.audioFlowMu.Unlock()
		return
	}

	expectedTime := fc.startTime.Add(time.Duration(fc.packetCount*fc.frameDuration) * time.Millisecond)
	now := time.Now()

	if now.Sub(expectedTime) > time.Second {
		fc.startTime = now
		fc.packetCount = 0
		expectedTime = now
	}

	if now.Before(expectedTime) {
		delay := expectedTime.Sub(now)
		s.audioFlowMu.Unlock()
		time.Sleep(delay)
		s.audioFlowMu.Lock()
		if s.audioFlowControl != nil && s.audioFlowControl.muted {
			s.audioFlowMu.Unlock()
			return
		}
	}

	fc.packetCount++
	s.audioFlowMu.Unlock()

	if err := s.SendBinaryToDevice(data); err != nil {
		s.Logger.SampledDebug(50, "send audio failed", zap.Error(err))
	}
}

// ===================== 统计 =====================

func (s *Session) IncrementChatCount() {
	s.closeMu.Lock()
	defer s.closeMu.Unlock()
	s.ChatCount++
	s.LastChatAt = time.Now()
}

func (s *Session) IncrementFailedChats() {
	s.closeMu.Lock()
	defer s.closeMu.Unlock()
	s.FailedChats++
}

// ===================== Manager 会话管理器 =====================

type Manager struct {
	sessions sync.Map
	redis    *redis.Client
	cfg      *config.Config
}

func NewManager(cfg *config.Config) *Manager {
	m := &Manager{cfg: cfg}
	if cfg.Redis.Enabled {
		m.redis = redis.NewClient(&redis.Options{
			Addr:     cfg.Redis.Addr,
			Password: cfg.Redis.Password,
			DB:       cfg.Redis.DB,
		})
	}
	return m
}

func (m *Manager) Add(sess *Session) {
	m.sessions.Store(sess.ID, sess)
	sess.Logger.Info("session added")
}

func (m *Manager) Get(sessionID string) (*Session, bool) {
	if v, ok := m.sessions.Load(sessionID); ok {
		return v.(*Session), true
	}
	return nil, false
}

func (m *Manager) GetByDeviceID(deviceID string) (*Session, bool) {
	var found *Session
	m.sessions.Range(func(key, value interface{}) bool {
		s := value.(*Session)
		if s.DeviceID == deviceID {
			found = s
			return false
		}
		return true
	})
	return found, found != nil
}

func (m *Manager) Remove(sessionID string) {
	if v, ok := m.sessions.LoadAndDelete(sessionID); ok {
		s := v.(*Session)
		s.Logger.Info("session removed")
		s.Close()
	}
}

func (m *Manager) Count() int {
	count := 0
	m.sessions.Range(func(key, value interface{}) bool {
		count++
		return true
	})
	return count
}

func (m *Manager) Range(f func(*Session) bool) {
	m.sessions.Range(func(key, value interface{}) bool {
		return f(value.(*Session))
	})
}

func (m *Manager) CleanupInactive(timeout time.Duration) {
	now := time.Now()
	m.sessions.Range(func(key, value interface{}) bool {
		s := value.(*Session)
		if now.Sub(s.LastActiveAt) > timeout {
			m.Remove(s.ID)
		}
		return true
	})
}

func (m *Manager) Close() {
	m.sessions.Range(func(key, value interface{}) bool {
		value.(*Session).Close()
		return true
	})
	if m.redis != nil {
		m.redis.Close()
	}
}
