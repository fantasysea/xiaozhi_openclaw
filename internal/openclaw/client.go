package openclaw

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"go.uber.org/zap"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/config"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/pkg/logger"
)

// ===================== Gateway WebSocket 协议类型 =====================

// gwFrame Gateway 消息帧
type gwFrame struct {
	Type    string          `json:"type"`              // "req", "res", "event"
	ID      string          `json:"id,omitempty"`      // 请求/响应 ID
	Method  string          `json:"method,omitempty"`  // 请求方法
	Params  json.RawMessage `json:"params,omitempty"`  // 请求参数
	Event   string          `json:"event,omitempty"`   // 事件名
	Seq     int64           `json:"seq,omitempty"`     // 事件序号
	Ok      *bool           `json:"ok,omitempty"`      // 响应是否成功
	Payload json.RawMessage `json:"payload,omitempty"` // 响应/事件数据
	Error   *gwError        `json:"error,omitempty"`   // 错误信息
}

type gwError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// chatEventPayload chat 事件的 payload
type chatEventPayload struct {
	RunID      string      `json:"runId"`
	SessionKey string      `json:"sessionKey"`
	State      string      `json:"state"` // "delta", "final", "aborted", "error"
	Message    *chatMsg    `json:"message,omitempty"`
	ErrMessage string      `json:"errorMessage,omitempty"`
	Delta      *chatDelta  `json:"delta,omitempty"`
}

type chatMsg struct {
	Role    string        `json:"role"`
	Content []chatContent `json:"content"`
}

type chatContent struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

type chatDelta struct {
	Text string `json:"text,omitempty"`
}

// ===================== Client =====================

// Client OpenClaw 客户端，管理 Gateway 连接 + STT → Chat → TTS 流水线
type Client struct {
	cfg    *config.OpenClawConfig
	Logger *logger.SessionLogger

	// Gateway WebSocket
	gwConn    *websocket.Conn
	gwMu      sync.Mutex
	gwConnected bool
	reqID     atomic.Int64

	// Gateway 事件分发：reqID → 响应 channel
	pendingReqs   map[string]chan *gwFrame
	pendingReqsMu sync.Mutex

	// chat 事件流：runID → channel
	chatStreams   map[string]chan *chatEventPayload
	chatStreamsMu sync.Mutex

	// 音频积累缓冲
	audioBuf   [][]byte
	audioBufMu sync.Mutex

	// 状态
	connected bool // 逻辑就绪状态
	speaking  bool
	sessionID string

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
	onError            func(err error)
}

// NewClient 创建 OpenClaw 客户端
func NewClient(cfg *config.OpenClawConfig) *Client {
	return &Client{
		cfg:         cfg,
		audioBuf:    make([][]byte, 0, 256),
		pendingReqs: make(map[string]chan *gwFrame),
		chatStreams: make(map[string]chan *chatEventPayload),
	}
}

func (c *Client) SetLogger(l *logger.SessionLogger)               { c.Logger = l }
func (c *Client) SetOnAudioDelta(fn func([]byte))                 { c.onAudioDelta = fn }
func (c *Client) SetOnSTT(fn func(string, bool))                  { c.onSTT = fn }
func (c *Client) SetOnTextDelta(fn func(string))                  { c.onTextDelta = fn }
func (c *Client) SetOnChatCompleted(fn func())                    { c.onChatCompleted = fn }
func (c *Client) SetOnChatFailed(fn func(string))                 { c.onChatFailed = fn }
func (c *Client) SetOnChatOpened(fn func())                       { c.onChatOpened = fn }
func (c *Client) SetOnSpeechStarted(fn func())                    { c.onSpeechStarted = fn }
func (c *Client) SetOnSpeechStopped(fn func())                    { c.onSpeechStopped = fn }
func (c *Client) SetOnMessageCompleted(fn func(string, string))   { c.onMessageCompleted = fn }
func (c *Client) SetOnError(fn func(error))                       { c.onError = fn }

func (c *Client) log() *logger.SessionLogger {
	if c.Logger != nil {
		return c.Logger
	}
	return logger.NewSessionLogger("", "")
}

// ===================== 连接管理 =====================

// Connect 连接到 OpenClaw Gateway WebSocket 并完成握手
func (c *Client) Connect() error {
	if err := c.connectGateway(); err != nil {
		return fmt.Errorf("Gateway 连接失败: %w", err)
	}
	c.connected = true
	c.log().Info("OpenClaw Gateway connected")
	if c.onChatOpened != nil {
		c.onChatOpened()
	}
	return nil
}

// IsConnected 是否已连接
func (c *Client) IsConnected() bool { return c.connected }

// Close 关闭连接
func (c *Client) Close() {
	c.connected = false
	c.gwMu.Lock()
	if c.gwConn != nil {
		c.gwConn.Close()
		c.gwConn = nil
	}
	c.gwConnected = false
	c.gwMu.Unlock()
}

// connectGateway 建立 WebSocket 连接并完成 challenge → connect 握手
func (c *Client) connectGateway() error {
	// 构建 WebSocket URL
	gwURL := c.cfg.GatewayURL
	wsURL := strings.Replace(gwURL, "http://", "ws://", 1)
	wsURL = strings.Replace(wsURL, "https://", "wss://", 1)

	u, err := url.Parse(wsURL)
	if err != nil {
		return fmt.Errorf("invalid gateway URL: %w", err)
	}

	c.log().Info("connecting to OpenClaw Gateway", zap.String("url", u.String()))

	conn, _, err := websocket.DefaultDialer.Dial(u.String(), nil)
	if err != nil {
		return fmt.Errorf("WebSocket dial failed: %w", err)
	}

	c.gwMu.Lock()
	c.gwConn = conn
	c.gwMu.Unlock()

	// 1. 等待 connect.challenge 事件
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	_, msg, err := conn.ReadMessage()
	if err != nil {
		conn.Close()
		return fmt.Errorf("failed to read challenge: %w", err)
	}

	var challenge gwFrame
	if err := json.Unmarshal(msg, &challenge); err != nil || challenge.Event != "connect.challenge" {
		conn.Close()
		return fmt.Errorf("unexpected first message: %s", string(msg))
	}
	c.log().Debug("received connect.challenge")

	// 2. 发送 connect 请求
	connectID := c.nextReqID()
	connectParams, _ := json.Marshal(map[string]interface{}{
		"minProtocol": 3,
		"maxProtocol": 3,
		"client": map[string]interface{}{
			"id":          "gateway-client",
			"displayName": "小智语音助手",
			"version":     "1.0.0",
			"platform":    "server",
			"mode":        "backend",
		},
		"auth": map[string]interface{}{
			"token": c.cfg.GatewayToken,
		},
		"role":   "operator",
		"scopes": []string{"operator.admin"},
	})

	connectReq := gwFrame{
		Type:   "req",
		ID:     connectID,
		Method: "connect",
		Params: connectParams,
	}

	if err := conn.WriteJSON(connectReq); err != nil {
		conn.Close()
		return fmt.Errorf("failed to send connect: %w", err)
	}

	// 3. 等待 hello-ok 响应
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	_, msg, err = conn.ReadMessage()
	if err != nil {
		conn.Close()
		return fmt.Errorf("failed to read hello-ok: %w", err)
	}

	var helloResp gwFrame
	if err := json.Unmarshal(msg, &helloResp); err != nil {
		conn.Close()
		return fmt.Errorf("failed to parse hello-ok: %w", err)
	}

	if helloResp.Ok == nil || !*helloResp.Ok {
		conn.Close()
		errMsg := "unknown error"
		if helloResp.Error != nil {
			errMsg = helloResp.Error.Message
		}
		return fmt.Errorf("connect rejected: %s", errMsg)
	}

	c.log().Info("Gateway handshake complete")
	conn.SetReadDeadline(time.Time{}) // 取消超时

	c.gwConnected = true

	// 4. 启动消息接收循环
	go c.gwReadLoop()

	return nil
}

// gwReadLoop 持续读取 Gateway 消息并分发
func (c *Client) gwReadLoop() {
	for {
		c.gwMu.Lock()
		conn := c.gwConn
		c.gwMu.Unlock()
		if conn == nil {
			return
		}

		_, msg, err := conn.ReadMessage()
		if err != nil {
			if c.connected {
				c.log().Error("Gateway read error", zap.Error(err))
			}
			return
		}

		var frame gwFrame
		if err := json.Unmarshal(msg, &frame); err != nil {
			c.log().Error("failed to parse Gateway message", zap.Error(err))
			continue
		}

		switch frame.Type {
		case "res":
			// 响应 → 分发给等待的请求
			c.pendingReqsMu.Lock()
			if ch, ok := c.pendingReqs[frame.ID]; ok {
				ch <- &frame
				delete(c.pendingReqs, frame.ID)
			}
			c.pendingReqsMu.Unlock()

		case "event":
			c.handleGatewayEvent(&frame)
		}
	}
}

// handleGatewayEvent 处理 Gateway 事件
func (c *Client) handleGatewayEvent(frame *gwFrame) {
	switch frame.Event {
	case "chat":
		var payload chatEventPayload
		if err := json.Unmarshal(frame.Payload, &payload); err != nil {
			c.log().Error("failed to parse chat event", zap.Error(err))
			return
		}

		c.chatStreamsMu.Lock()
		if ch, ok := c.chatStreams[payload.RunID]; ok {
			ch <- &payload
		}
		c.chatStreamsMu.Unlock()

	case "tick":
		// 心跳，忽略
	}
}

// sendRequest 发送请求并等待响应
func (c *Client) sendRequest(method string, params interface{}, timeout time.Duration) (*gwFrame, error) {
	reqID := c.nextReqID()

	paramsJSON, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}

	req := gwFrame{
		Type:   "req",
		ID:     reqID,
		Method: method,
		Params: paramsJSON,
	}

	// 注册等待 channel
	respCh := make(chan *gwFrame, 1)
	c.pendingReqsMu.Lock()
	c.pendingReqs[reqID] = respCh
	c.pendingReqsMu.Unlock()

	defer func() {
		c.pendingReqsMu.Lock()
		delete(c.pendingReqs, reqID)
		c.pendingReqsMu.Unlock()
	}()

	// 发送请求
	c.gwMu.Lock()
	conn := c.gwConn
	c.gwMu.Unlock()
	if conn == nil {
		return nil, fmt.Errorf("not connected")
	}

	if err := conn.WriteJSON(req); err != nil {
		return nil, fmt.Errorf("failed to send request: %w", err)
	}

	// 等待响应
	select {
	case resp := <-respCh:
		return resp, nil
	case <-time.After(timeout):
		return nil, fmt.Errorf("request timeout: %s", method)
	}
}

func (c *Client) nextReqID() string {
	n := c.reqID.Add(1)
	return fmt.Sprintf("xiaozhi-%d", n)
}

// ===================== 音频处理 =====================

// SendAudio 接收一帧 Opus 音频，累积到缓冲区
func (c *Client) SendAudio(data []byte) {
	c.audioBufMu.Lock()
	frame := make([]byte, len(data))
	copy(frame, data)
	c.audioBuf = append(c.audioBuf, frame)
	c.audioBufMu.Unlock()
}

// ProcessAccumulatedAudio 处理累积的音频：STT → Chat → TTS → 回调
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

// ===================== Pipeline: STT → Chat → TTS =====================

func (c *Client) runPipeline(frames [][]byte) {
	c.speaking = true
	defer func() {
		c.speaking = false
		if c.onChatCompleted != nil {
			c.onChatCompleted()
		}
	}()

	// 1. 保存音频到临时文件
	audioFile, err := c.saveAudioToFile(frames)
	if err != nil {
		c.log().Error("save audio failed", zap.Error(err))
		c.emitError(fmt.Errorf("保存音频失败: %w", err))
		return
	}
	defer os.Remove(audioFile)

	// 2. STT 语音识别
	text, err := c.transcribe(audioFile)
	if err != nil {
		c.log().Error("STT failed", zap.Error(err))
		c.emitError(fmt.Errorf("语音识别失败: %w", err))
		return
	}
	if text == "" {
		c.log().Debug("STT returned empty, skipping")
		return
	}

	c.log().Info("STT result", zap.String("text", text))
	if c.onSTT != nil {
		c.onSTT(text, true)
	}

	// 3. Chat: 发送到 OpenClaw Gateway
	reply, err := c.chat(text)
	if err != nil {
		c.log().Error("chat failed", zap.Error(err))
		c.emitError(fmt.Errorf("对话失败: %w", err))
		return
	}

	c.log().Info("chat reply", zap.String("reply", truncate(reply, 100)))
	if c.onTextDelta != nil {
		c.onTextDelta(reply)
	}
	if c.onMessageCompleted != nil {
		c.onMessageCompleted("assistant", reply)
	}

	// 4. TTS 语音合成
	ttsFile, err := c.synthesize(reply)
	if err != nil {
		c.log().Error("TTS failed", zap.Error(err))
		return
	}
	defer os.Remove(ttsFile)

	// 5. 转换并发送音频
	if err := c.convertAndEmitAudio(ttsFile); err != nil {
		c.log().Error("audio conversion failed", zap.Error(err))
		c.emitError(fmt.Errorf("音频转换失败: %w", err))
	}
}

func (c *Client) saveAudioToFile(frames [][]byte) (string, error) {
	tmpFile, err := os.CreateTemp("", "xiaozhi-audio-*.opus")
	if err != nil {
		return "", err
	}
	defer tmpFile.Close()

	for _, frame := range frames {
		if _, err := tmpFile.Write(frame); err != nil {
			os.Remove(tmpFile.Name())
			return "", err
		}
	}
	return tmpFile.Name(), nil
}

// ===================== STT =====================

func (c *Client) transcribe(audioFile string) (string, error) {
	if c.cfg.STT.URL == "" {
		return "", fmt.Errorf("STT URL not configured")
	}

	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)

	part, err := writer.CreateFormFile("file", filepath.Base(audioFile))
	if err != nil {
		return "", err
	}
	file, err := os.Open(audioFile)
	if err != nil {
		return "", err
	}
	defer file.Close()
	if _, err := io.Copy(part, file); err != nil {
		return "", err
	}

	writer.WriteField("model", c.cfg.STT.Model)
	writer.WriteField("language", "zh")
	writer.Close()

	req, err := http.NewRequest("POST", c.cfg.STT.URL, body)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	if c.cfg.STT.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.STT.APIKey)
	}

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("STT request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("STT returned %d: %s", resp.StatusCode, string(respBody))
	}

	var result struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", fmt.Errorf("decode STT response failed: %w", err)
	}
	return result.Text, nil
}

// ===================== Chat (Gateway WebSocket) =====================

// chat 通过 OpenClaw Gateway WebSocket 发送 chat.send 并收集完整回复
func (c *Client) chat(text string) (string, error) {
	if !c.gwConnected {
		// 尝试重连
		if err := c.connectGateway(); err != nil {
			return "", fmt.Errorf("Gateway not connected: %w", err)
		}
	}

	runID := uuid.New().String()
	sessionKey := "main"
	if c.sessionID != "" {
		sessionKey = c.sessionID
	}

	// 注册 chat 事件流
	eventCh := make(chan *chatEventPayload, 32)
	c.chatStreamsMu.Lock()
	c.chatStreams[runID] = eventCh
	c.chatStreamsMu.Unlock()

	defer func() {
		c.chatStreamsMu.Lock()
		delete(c.chatStreams, runID)
		c.chatStreamsMu.Unlock()
	}()

	// 发送 chat.send 请求
	resp, err := c.sendRequest("chat.send", map[string]interface{}{
		"sessionKey":     sessionKey,
		"message":        text,
		"idempotencyKey": runID,
	}, 10*time.Second)
	if err != nil {
		return "", fmt.Errorf("chat.send failed: %w", err)
	}

	if resp.Ok == nil || !*resp.Ok {
		errMsg := "unknown error"
		if resp.Error != nil {
			errMsg = resp.Error.Message
		}
		return "", fmt.Errorf("chat.send rejected: %s", errMsg)
	}

	c.log().Debug("chat.send accepted", zap.String("runId", runID))

	// 收集 chat 事件直到 final/error/aborted
	var replyParts []string
	timeout := time.After(120 * time.Second)

	for {
		select {
		case event := <-eventCh:
			switch event.State {
			case "delta":
				// 增量文本
				if event.Delta != nil && event.Delta.Text != "" {
					replyParts = append(replyParts, event.Delta.Text)
				}
			case "final":
				// 完成 — 从 message.content 提取完整回复
				if event.Message != nil {
					for _, c := range event.Message.Content {
						if c.Type == "text" && c.Text != "" {
							return c.Text, nil
						}
					}
				}
				// 如果 message 里没有完整文本，拼接 delta
				if len(replyParts) > 0 {
					return strings.Join(replyParts, ""), nil
				}
				return "", fmt.Errorf("empty reply")

			case "error":
				return "", fmt.Errorf("chat error: %s", event.ErrMessage)

			case "aborted":
				return "", fmt.Errorf("chat aborted")
			}

		case <-timeout:
			// 超时，返回已收集的部分
			if len(replyParts) > 0 {
				return strings.Join(replyParts, ""), nil
			}
			return "", fmt.Errorf("chat timeout (120s)")
		}
	}
}

// ===================== TTS =====================

func (c *Client) synthesize(text string) (string, error) {
	if c.cfg.TTS.Provider == "" || c.cfg.TTS.Provider == "none" {
		return "", fmt.Errorf("TTS not configured")
	}

	outFile, err := os.CreateTemp("", "xiaozhi-tts-*.mp3")
	if err != nil {
		return "", err
	}
	outFile.Close()

	switch c.cfg.TTS.Provider {
	case "edge":
		return c.edgeTTS(text, outFile.Name())
	case "openai":
		return c.openaiTTS(text, outFile.Name())
	default:
		os.Remove(outFile.Name())
		return "", fmt.Errorf("unsupported TTS provider: %s", c.cfg.TTS.Provider)
	}
}

func (c *Client) edgeTTS(text, outFile string) (string, error) {
	voice := c.cfg.TTS.Voice
	if voice == "" {
		voice = "zh-CN-XiaoxiaoNeural"
	}

	cmd := exec.Command("edge-tts",
		"--voice", voice,
		"--text", text,
		"--write-media", outFile,
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		os.Remove(outFile)
		return "", fmt.Errorf("edge-tts failed: %w, output: %s", err, string(output))
	}
	return outFile, nil
}

func (c *Client) openaiTTS(text, outFile string) (string, error) {
	reqBody, _ := json.Marshal(map[string]interface{}{
		"model": c.cfg.TTS.Model,
		"input": text,
		"voice": c.cfg.TTS.Voice,
	})

	req, err := http.NewRequest("POST", c.cfg.TTS.URL, bytes.NewReader(reqBody))
	if err != nil {
		os.Remove(outFile)
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.cfg.TTS.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.TTS.APIKey)
	}

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		os.Remove(outFile)
		return "", err
	}
	defer resp.Body.Close()

	f, err := os.Create(outFile)
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := io.Copy(f, resp.Body); err != nil {
		os.Remove(outFile)
		return "", err
	}
	return outFile, nil
}

// ===================== 音频转换 =====================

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

	// 按固定块大小发送（ESP32 的 Opus 解码器处理帧对齐）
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
