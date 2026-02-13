package openclaw

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"go.uber.org/zap"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/config"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/pkg/logger"
)

// ===================== Channel Bridge 协议类型 =====================

// bridgeRequest Go → Bridge 消息
type bridgeRequest struct {
	Type      string `json:"type"`                 // "audio", "text", "abort", "ping"
	SessionID string `json:"session_id"`           // 会话 ID
	DeviceID  string `json:"device_id,omitempty"`  // 设备 ID
	Data      string `json:"data,omitempty"`       // base64 音频数据
	Text      string `json:"text,omitempty"`       // 文本内容
}

// bridgeReply Bridge → Go 消息
type bridgeReply struct {
	Type      string `json:"type"`                  // "stt", "reply_text", "reply_audio", "done", "error", "pong"
	SessionID string `json:"session_id"`
	Text      string `json:"text,omitempty"`        // STT 结果或 AI 回复
	AudioPath string `json:"audio_path,omitempty"`  // TTS 音频文件路径
	Message   string `json:"message,omitempty"`     // 错误信息
}

// ===================== VAD（语音活动检测） =====================

const (
	// vadSilenceThreshold Opus 帧大小阈值（字节），低于此视为静音
	// Opus VBR 16kHz mono 60ms: 语音 60-133 字节，静音 10-45 字节
	vadSilenceThreshold = 50

	// vadSilenceDuration 连续静音达到此时长后认为说话结束
	vadSilenceDuration = 1500 * time.Millisecond

	// vadMaxRecordDuration 单次录音最大时长（安全保护）
	vadMaxRecordDuration = 30 * time.Second

	// vadMinSpeechFrames 至少积累这么多语音帧后才启动静音检测
	// 避免 listen.start 后的背景噪音帧立刻误触发
	vadMinSpeechFrames = 5
)

// vadState 服务端 VAD 状态机
type vadState struct {
	mu           sync.Mutex
	active       bool
	speechFrames int
	silenceTimer *time.Timer
	maxTimer     *time.Timer
	onStop       func() // 检测到说话结束时的回调
	logger       *logger.SessionLogger
}

// start 激活 VAD（listen.start 时调用）
func (v *vadState) start(onStop func()) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.reset()
	v.active = true
	v.onStop = onStop

	// 最大录音时长保护
	v.maxTimer = time.AfterFunc(vadMaxRecordDuration, func() {
		v.mu.Lock()
		if !v.active {
			v.mu.Unlock()
			return
		}
		v.active = false
		cb := v.onStop
		if v.silenceTimer != nil {
			v.silenceTimer.Stop()
			v.silenceTimer = nil
		}
		v.mu.Unlock()
		if v.logger != nil {
			v.logger.Info("VAD: 达到最大录音时长，触发处理",
				zap.Int("speech_frames", v.speechFrames))
		}
		if cb != nil {
			cb()
		}
	})
}

// feedFrame 喂入一帧 Opus 数据，由 SendAudio 调用
func (v *vadState) feedFrame(frameSize int) {
	v.mu.Lock()
	defer v.mu.Unlock()

	if !v.active {
		return
	}

	isSilence := frameSize < vadSilenceThreshold

	if !isSilence {
		// 语音帧：计数，取消静音计时器
		v.speechFrames++
		if v.silenceTimer != nil {
			v.silenceTimer.Stop()
			v.silenceTimer = nil
		}
		return
	}

	// 静音帧：需要先有足够的语音帧
	if v.speechFrames < vadMinSpeechFrames {
		return
	}

	// 已有静音计时器运行中，等它超时即可
	if v.silenceTimer != nil {
		return
	}

	// 刚进入静音，启动计时器
	cb := v.onStop
	speechCount := v.speechFrames
	v.silenceTimer = time.AfterFunc(vadSilenceDuration, func() {
		v.mu.Lock()
		if !v.active {
			v.mu.Unlock()
			return
		}
		v.active = false
		if v.maxTimer != nil {
			v.maxTimer.Stop()
			v.maxTimer = nil
		}
		v.mu.Unlock()
		if v.logger != nil {
			v.logger.Info("VAD: 检测到静音，说话结束",
				zap.Int("speech_frames", speechCount),
				zap.Duration("silence_threshold", vadSilenceDuration))
		}
		if cb != nil {
			cb()
		}
	})
}

// stop 手动停止 VAD（abort 或 listen.stop 时调用）
func (v *vadState) stop() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.reset()
}

// reset 内部重置（必须持锁调用）
func (v *vadState) reset() {
	v.active = false
	v.speechFrames = 0
	if v.silenceTimer != nil {
		v.silenceTimer.Stop()
		v.silenceTimer = nil
	}
	if v.maxTimer != nil {
		v.maxTimer.Stop()
		v.maxTimer = nil
	}
}

// ===================== Client =====================

// Client OpenClaw Channel Bridge 客户端
type Client struct {
	cfg    *config.OpenClawConfig
	Logger *logger.SessionLogger

	// Channel Bridge WebSocket
	bridgeConn      *websocket.Conn
	bridgeMu        sync.Mutex
	bridgeConnected bool

	// 音频累积缓冲
	audioBuf   [][]byte
	audioBufMu sync.Mutex

	// 接收回复的 channel（按 session_id 分发）
	replyCh chan *bridgeReply

	// VAD
	vad vadState

	// 状态
	connected bool
	speaking  bool
	sessionID string
	deviceID  string

	// 事件回调
	onAudioDelta       func(data []byte)
	onSTT              func(text string, completed bool)
	onTextDelta        func(text string)
	onChatCompleted    func()
	onChatFailed       func(errMsg string)
	onChatOpened       func()
	onSpeechStarted    func()
	onSpeechStopped    func()
	onMessageCompleted func(role, content string)
	onVADStopped       func() // VAD 检测到说话结束
	onError            func(err error)
}

// NewClient 创建 OpenClaw Channel Bridge 客户端
func NewClient(cfg *config.OpenClawConfig) *Client {
	c := &Client{
		cfg:      cfg,
		audioBuf: make([][]byte, 0, 256),
		replyCh:  make(chan *bridgeReply, 32),
	}
	return c
}

func (c *Client) SetLogger(l *logger.SessionLogger)             { c.Logger = l }
func (c *Client) SetOnAudioDelta(fn func([]byte))               { c.onAudioDelta = fn }
func (c *Client) SetOnSTT(fn func(string, bool))                { c.onSTT = fn }
func (c *Client) SetOnTextDelta(fn func(string))                { c.onTextDelta = fn }
func (c *Client) SetOnChatCompleted(fn func())                  { c.onChatCompleted = fn }
func (c *Client) SetOnChatFailed(fn func(string))               { c.onChatFailed = fn }
func (c *Client) SetOnChatOpened(fn func())                     { c.onChatOpened = fn }
func (c *Client) SetOnSpeechStarted(fn func())                  { c.onSpeechStarted = fn }
func (c *Client) SetOnSpeechStopped(fn func())                  { c.onSpeechStopped = fn }
func (c *Client) SetOnMessageCompleted(fn func(string, string)) { c.onMessageCompleted = fn }
func (c *Client) SetOnVADStopped(fn func())                     { c.onVADStopped = fn }
func (c *Client) SetOnError(fn func(error))                     { c.onError = fn }

func (c *Client) log() *logger.SessionLogger {
	if c.Logger != nil {
		return c.Logger
	}
	return logger.NewSessionLogger("", "")
}

// ===================== 连接管理 =====================

// Connect 连接到 Channel Bridge WebSocket
func (c *Client) Connect() error {
	bridgeURL := c.cfg.BridgeURL
	if bridgeURL == "" {
		bridgeURL = "ws://127.0.0.1:8765"
	}

	c.log().Info("connecting to Channel Bridge", zap.String("url", bridgeURL))

	conn, _, err := websocket.DefaultDialer.Dial(bridgeURL, nil)
	if err != nil {
		return fmt.Errorf("Bridge 连接失败: %w", err)
	}

	c.bridgeMu.Lock()
	c.bridgeConn = conn
	c.bridgeConnected = true
	c.bridgeMu.Unlock()

	c.connected = true
	c.log().Info("Channel Bridge connected")

	// 启动消息接收循环
	go c.bridgeReadLoop()

	if c.onChatOpened != nil {
		c.onChatOpened()
	}
	return nil
}

// IsConnected 是否已连接
func (c *Client) IsConnected() bool { return c.connected }

// Close 关闭连接
func (c *Client) Close() {
	c.vad.stop() // 停止 VAD
	c.connected = false
	c.bridgeMu.Lock()
	if c.bridgeConn != nil {
		c.bridgeConn.Close()
		c.bridgeConn = nil
	}
	c.bridgeConnected = false
	c.bridgeMu.Unlock()
}

// bridgeReadLoop 持续读取 Bridge 消息并分发
func (c *Client) bridgeReadLoop() {
	for {
		c.bridgeMu.Lock()
		conn := c.bridgeConn
		c.bridgeMu.Unlock()
		if conn == nil {
			return
		}

		_, msg, err := conn.ReadMessage()
		if err != nil {
			if c.connected {
				c.log().Error("Bridge 读取错误", zap.Error(err))
			}
			return
		}

		var reply bridgeReply
		if err := json.Unmarshal(msg, &reply); err != nil {
			c.log().Error("Bridge 消息解析失败", zap.Error(err))
			continue
		}

		// 将消息推送到 reply channel
		select {
		case c.replyCh <- &reply:
		default:
			c.log().Warn("reply channel 已满，丢弃消息", zap.String("type", reply.Type))
		}
	}
}

// sendToBridge 发送消息到 Bridge
func (c *Client) sendToBridge(req *bridgeRequest) error {
	c.bridgeMu.Lock()
	conn := c.bridgeConn
	c.bridgeMu.Unlock()

	if conn == nil {
		return fmt.Errorf("Bridge 未连接")
	}
	return conn.WriteJSON(req)
}

// ===================== 音频处理 =====================

// StartListening 开始监听，激活 VAD（listen.start 时调用）
func (c *Client) StartListening() {
	c.ClearAudioBuffer()
	c.vad.logger = c.Logger
	c.vad.start(func() {
		// VAD 检测到说话结束
		if c.onVADStopped != nil {
			c.onVADStopped()
		}
	})
	c.log().Info("VAD 已激活，等待语音...")
}

// StopListening 停止监听（abort 或手动 listen.stop 时调用）
func (c *Client) StopListening() {
	c.vad.stop()
}

// SendAudio 接收一帧 Opus 音频，累积到缓冲区并进行 VAD 检测
func (c *Client) SendAudio(data []byte) {
	c.audioBufMu.Lock()
	frame := make([]byte, len(data))
	copy(frame, data)
	c.audioBuf = append(c.audioBuf, frame)
	c.audioBufMu.Unlock()

	// 喂入 VAD 检测
	c.vad.feedFrame(len(data))
}

// ProcessAccumulatedAudio 处理累积的音频：打包 → 发送到 Bridge → 等待回复
func (c *Client) ProcessAccumulatedAudio() {
	c.audioBufMu.Lock()
	frames := c.audioBuf
	c.audioBuf = make([][]byte, 0, 256)
	c.audioBufMu.Unlock()

	if len(frames) == 0 {
		c.log().Debug("no audio to process")
		if c.onChatCompleted != nil {
			c.onChatCompleted()
		}
		return
	}

	c.log().Info("processing accumulated audio", zap.Int("frames", len(frames)))
	go c.runPipeline(frames)
}

// ClearAudioBuffer 清空音频缓冲区
func (c *Client) ClearAudioBuffer() {
	c.audioBufMu.Lock()
	c.audioBuf = c.audioBuf[:0]
	c.audioBufMu.Unlock()
}

// IsSpeaking AI 是否正在说话
func (c *Client) IsSpeaking() bool { return c.speaking }

// SetSessionID 设置会话 ID
func (c *Client) SetSessionID(id string) { c.sessionID = id }

// SetDeviceID 设置设备 ID
func (c *Client) SetDeviceID(id string) { c.deviceID = id }

// ===================== Pipeline =====================

func (c *Client) runPipeline(frames [][]byte) {
	c.speaking = true
	defer func() {
		c.speaking = false
		if c.onChatCompleted != nil {
			c.onChatCompleted()
		}
	}()

	// 1. 将 Opus 帧打包为 OGG/Opus 容器
	oggData, err := packOpusToOgg(frames)
	if err != nil {
		c.log().Error("OGG 打包失败", zap.Error(err))
		c.emitError(fmt.Errorf("音频打包失败: %w", err))
		return
	}

	// 2. 发送 base64 编码的音频到 Bridge
	audioB64 := base64.StdEncoding.EncodeToString(oggData)
	sessionID := c.sessionID
	if sessionID == "" {
		sessionID = "default"
	}

	if err := c.sendToBridge(&bridgeRequest{
		Type:      "audio",
		SessionID: sessionID,
		DeviceID:  c.deviceID,
		Data:      audioB64,
	}); err != nil {
		c.log().Error("发送音频到 Bridge 失败", zap.Error(err))
		c.emitError(fmt.Errorf("发送音频失败: %w", err))
		return
	}

	// 3. 等待 Bridge 回复
	c.waitForReply(sessionID)
}

// waitForReply 等待并处理 Bridge 的回复消息
func (c *Client) waitForReply(sessionID string) {
	timeout := time.After(120 * time.Second)

	for {
		select {
		case reply := <-c.replyCh:
			if reply.SessionID != sessionID {
				continue
			}

			switch reply.Type {
			case "stt":
				// STT 识别结果
				if c.onSTT != nil && reply.Text != "" {
					c.onSTT(reply.Text, true)
				}
				c.log().Info("STT 结果", zap.String("text", reply.Text))

			case "reply_text":
				// AI 文本回复
				if c.onTextDelta != nil && reply.Text != "" {
					c.onTextDelta(reply.Text)
				}
				if c.onMessageCompleted != nil && reply.Text != "" {
					c.onMessageCompleted("assistant", reply.Text)
				}
				c.log().Info("AI 回复", zap.String("text", truncate(reply.Text, 100)))

			case "reply_audio":
				// TTS 音频文件
				if reply.AudioPath != "" {
					c.log().Info("收到 TTS 音频", zap.String("path", reply.AudioPath))
					if err := c.convertAndEmitAudio(reply.AudioPath); err != nil {
						c.log().Error("音频转换失败", zap.Error(err))
						c.emitError(fmt.Errorf("音频转换失败: %w", err))
					}
				}

			case "done":
				c.log().Debug("Bridge 处理完成")
				return

			case "error":
				c.log().Error("Bridge 错误", zap.String("message", reply.Message))
				c.emitError(fmt.Errorf("Bridge: %s", reply.Message))
				return
			}

		case <-timeout:
			c.log().Error("等待 Bridge 回复超时")
			c.emitError(fmt.Errorf("Bridge 回复超时 (120s)"))
			return
		}
	}
}

// ===================== 音频转换 =====================

// convertAndEmitAudio 将 TTS 音频转换为 ESP32 兼容的 Opus 并分块发送
func (c *Client) convertAndEmitAudio(audioFile string) error {
	if c.onAudioDelta == nil {
		return nil
	}

	// ffmpeg 转换为 ESP32 兼容 Opus: 16kHz, mono, 24kbps CBR, 60ms frames
	outFile := audioFile + ".raw.opus"
	defer os.Remove(outFile)

	cmd := exec.Command("ffmpeg",
		"-i", audioFile,
		"-c:a", "libopus",
		"-b:a", "24000",
		"-ar", "16000",
		"-ac", "1",
		"-frame_duration", "60",
		"-vbr", "off",
		"-f", "opus",
		outFile,
		"-y",
	)
	if output, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("ffmpeg failed: %w, output: %s", err, string(output))
	}

	data, err := os.ReadFile(outFile)
	if err != nil {
		return err
	}

	// 按固定块大小发送
	chunkSize := 960
	for i := 0; i < len(data); i += chunkSize {
		end := i + chunkSize
		if end > len(data) {
			end = len(data)
		}
		c.onAudioDelta(data[i:end])
	}

	return nil
}

// ===================== OGG/Opus 封装 =====================

// packOpusToOgg 将裸 Opus 帧封装为标准 OGG/Opus 容器
// 生成的文件可被 ffmpeg、Whisper 等工具正确识别
func packOpusToOgg(frames [][]byte) ([]byte, error) {
	const (
		sampleRate   = 16000
		channels     = 1
		preSkip      = 312 // 标准 Opus pre-skip (6.5ms @ 48kHz)
		serialNumber = 0x58495A48 // "XIZH"
	)

	var buf []byte
	pageSeq := uint32(0)

	// — Page 1: OpusHead —
	opusHead := make([]byte, 19)
	copy(opusHead[0:8], "OpusHead")
	opusHead[8] = 1                                         // Version
	opusHead[9] = channels                                  // Channels
	binary.LittleEndian.PutUint16(opusHead[10:12], preSkip) // Pre-skip
	binary.LittleEndian.PutUint32(opusHead[12:16], sampleRate)
	binary.LittleEndian.PutUint16(opusHead[16:18], 0) // Output gain
	opusHead[18] = 0                                   // Channel mapping

	buf = appendOggPage(buf, opusHead, serialNumber, pageSeq, 0, 0x02) // BOS
	pageSeq++

	// — Page 2: OpusTags —
	opusTags := make([]byte, 16)
	copy(opusTags[0:8], "OpusTags")
	// Vendor string length = 0, comment count = 0 (已初始化为 0)

	buf = appendOggPage(buf, opusTags, serialNumber, pageSeq, 0, 0x00)
	pageSeq++

	// — Pages 3+: Audio data —
	// 每个 Opus 帧约 60ms = 960 samples @ 16kHz = 2880 samples @ 48kHz (Opus 内部)
	samplesPerFrame := uint64(2880) // 60ms @ 48kHz（OGG granule 以 48kHz 计）
	granulePos := uint64(0)

	for i, frame := range frames {
		granulePos += samplesPerFrame
		flags := byte(0x00)
		if i == len(frames)-1 {
			flags = 0x04 // EOS
		}
		buf = appendOggPage(buf, frame, serialNumber, pageSeq, granulePos, flags)
		pageSeq++
	}

	return buf, nil
}

// appendOggPage 追加一个 OGG 页面
func appendOggPage(buf, data []byte, serial, pageSeq uint32, granule uint64, flags byte) []byte {
	// 计算分段表
	nSegments := (len(data) + 254) / 255
	if nSegments == 0 {
		nSegments = 1
	}
	segTable := make([]byte, nSegments)
	remaining := len(data)
	for i := 0; i < nSegments; i++ {
		if remaining >= 255 {
			segTable[i] = 255
			remaining -= 255
		} else {
			segTable[i] = byte(remaining)
			remaining = 0
		}
	}

	// 构建页面头（不含 CRC）
	headerSize := 27 + len(segTable)
	page := make([]byte, headerSize+len(data))

	copy(page[0:4], "OggS")
	page[4] = 0     // Version
	page[5] = flags // Header type

	binary.LittleEndian.PutUint64(page[6:14], granule)
	binary.LittleEndian.PutUint32(page[14:18], serial)
	binary.LittleEndian.PutUint32(page[18:22], pageSeq)
	// CRC 先置 0
	binary.LittleEndian.PutUint32(page[22:26], 0)
	page[26] = byte(len(segTable))
	copy(page[27:27+len(segTable)], segTable)
	copy(page[headerSize:], data)

	// 计算并填入 CRC
	crc := oggCRC(page)
	binary.LittleEndian.PutUint32(page[22:26], crc)

	return append(buf, page...)
}

// oggCRC 计算 OGG 页面的 CRC32 校验
// OGG 使用 CRC-32 多项式 0x04C11DB7（非标准 CRC32）
func oggCRC(data []byte) uint32 {
	// OGG 使用 ISO 3309 / ITU-T V.42 (即 CRC-32)，
	// 但采用非反转(unreflected)实现。这里用预计算表。
	var crc uint32
	for _, b := range data {
		crc = (crc << 8) ^ oggCRCTable[((crc>>24)&0xFF)^uint32(b)]
	}
	return crc
}

// oggCRCTable OGG CRC-32 查找表（多项式 0x04C11DB7）
var oggCRCTable = func() [256]uint32 {
	var table [256]uint32
	poly := uint32(0x04C11DB7)
	for i := 0; i < 256; i++ {
		r := uint32(i) << 24
		for j := 0; j < 8; j++ {
			if r&0x80000000 != 0 {
				r = (r << 1) ^ poly
			} else {
				r <<= 1
			}
		}
		table[i] = r
	}
	return table
}()

// ===================== 工具 =====================

func (c *Client) emitError(err error) {
	if c.onChatFailed != nil {
		c.onChatFailed(err.Error())
	}
	if c.onError != nil {
		c.onError(err)
	}
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

