package coze

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gorilla/websocket"
	"go.uber.org/zap"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/config"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/protocol"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/pkg/logger"
)

// Client Coze WebSocket客户端
type Client struct {
	cfg       *config.CozeConfig
	conn      *websocket.Conn
	mu        sync.RWMutex
	writeMu   sync.Mutex // 写入锁，确保并发写入安全
	connected bool
	ctx       context.Context
	cancel    context.CancelFunc

	// 会话级别日志器（自动携带 session_id, device_id, trace_id）
	Logger *logger.SessionLogger

	// 发送队列 - 参考官方SDK，使用带缓冲channel避免阻塞
	sendChan chan []byte

	// 处理等待组 - 用于优雅关闭
	processing sync.WaitGroup

	// 事件处理器
	onAudioDelta         func(data []byte)
	onTextDelta          func(text string)
	onSTT                func(text string, completed bool)
	onChatOpened         func()                              // chat.created 事件（Coze连接成功）
	onChatCreated        func(conversationID, chatID string) // conversation.chat.created 事件
	onChatUpdated        func()
	onChatInProgress     func()
	onChatCompleted      func()
	onChatFailed         func(errMsg string)
	onChatCanceled       func()
	onRequiresAction     func(chatID string, toolCalls []ToolCall)
	onSpeechStarted      func()
	onSpeechStopped      func()
	onAudioSentenceStart func(text string)
	onAudioCompleted     func()
	onMessageCompleted   func(role, content string) // role: user/assistant
	onError              func(err error)

	// 会话信息
	conversationID string
	chatID         string
	isSpeaking     bool // 标记AI是否正在说话
}

// ToolCall 工具调用
type ToolCall struct {
	ID       string           `json:"id"`
	Type     string           `json:"type"`
	Function ToolCallFunction `json:"function"`
}

// ToolCallFunction 工具函数
type ToolCallFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// ToolOutput 工具输出
type ToolOutput struct {
	ToolCallID string `json:"tool_call_id"`
	Output     string `json:"output"`
}

// SetLogger 设置会话级别日志器
func (c *Client) SetLogger(l *logger.SessionLogger) {
	c.Logger = l
}

// log 获取日志器（如果未设置则使用全局日志）
func (c *Client) log() *logger.SessionLogger {
	if c.Logger != nil {
		return c.Logger
	}
	// 回退到全局日志（创建一个空的 SessionLogger）
	return logger.NewSessionLogger("", "")
}

// NewClient 创建Coze客户端
func NewClient(cfg *config.CozeConfig) *Client {
	ctx, cancel := context.WithCancel(context.Background())
	return &Client{
		cfg:      cfg,
		ctx:      ctx,
		cancel:   cancel,
		sendChan: make(chan []byte, 1000), // 参考官方SDK，使用带缓冲channel
	}
}

// Connect 连接到Coze WebSocket服务
func (c *Client) Connect() error {
	c.mu.Lock()
	if c.connected {
		c.mu.Unlock()
		return nil // 已连接，直接返回（不报错）
	}

	// 创建新的 context（支持重连）
	ctx, cancel := context.WithCancel(context.Background())
	c.ctx = ctx
	c.cancel = cancel

	// 重新创建发送通道（每次连接都创建新的，确保干净）
	c.sendChan = make(chan []byte, 1000)

	// 构建WebSocket URL
	baseURL := c.cfg.BaseURL
	u, err := url.Parse(baseURL)
	if err != nil {
		c.mu.Unlock()
		return fmt.Errorf("invalid base URL: %w", err)
	}

	// 转换为WebSocket URL
	if u.Scheme == "http" {
		u.Scheme = "ws"
	} else if u.Scheme == "https" {
		u.Scheme = "wss"
	}
	if u.Host == "api.coze.cn" {
		u.Host = "ws.coze.cn"
	} else if u.Host == "api.coze.com" {
		u.Host = "ws.coze.com"
	}

	u.Path = "/v1/chat"

	// 添加查询参数
	q := u.Query()
	q.Set("bot_id", c.cfg.BotID)
	if c.cfg.WorkflowID != "" {
		q.Set("workflow_id", c.cfg.WorkflowID)
	}
	u.RawQuery = q.Encode()

	// 设置请求头
	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+c.cfg.APIToken)
	headers.Set("User-Agent", "xiaozhi-server-go/1.0")

	// 连接WebSocket
	dialer := websocket.Dialer{
		HandshakeTimeout: 10 * time.Second,
	}

	c.log().Info("connecting to Coze WebSocket",
		zap.String("url", u.String()))

	conn, _, err := dialer.Dial(u.String(), headers)
	if err != nil {
		c.mu.Unlock()
		return fmt.Errorf("failed to connect: %w", err)
	}

	c.conn = conn
	c.connected = true
	c.mu.Unlock() // 在调用sendChatUpdate之前释放锁

	// 启动发送和接收协程 - 参考官方SDK的设计
	go c.sendLoop()
	go c.receiveLoop()

	// 发送chat.update初始化配置
	c.log().Debug("sending chat.update")
	if err := c.sendChatUpdate(); err != nil {
		c.Close()
		return fmt.Errorf("failed to send chat update: %w", err)
	}
	c.log().Debug("chat.update sent successfully")

	return nil
}

// sendChatUpdate 发送chat.update事件
func (c *Client) sendChatUpdate() error {
	return c.sendChatUpdateWithConfig(nil)
}

// UpdateChatConfig 动态更新对话配置
func (c *Client) UpdateChatConfig(chatConfig map[string]interface{}) error {
	c.mu.RLock()
	connected := c.connected
	c.mu.RUnlock()
	if !connected {
		return fmt.Errorf("not connected")
	}
	return c.sendChatUpdateWithConfig(chatConfig)
}

func (c *Client) sendChatUpdateWithConfig(chatConfig map[string]interface{}) error {
	// 构建chat.update事件
	// 根据Coze官方SDK配置音频格式和帧大小
	data := map[string]interface{}{
		"input_audio": map[string]interface{}{
			"format":      "pcm",
			"codec":       "opus", // ESP32发送的是opus编码
			"sample_rate": c.cfg.InputSampleRate,
			"channel":     1,
		},
		"output_audio": map[string]interface{}{
			"codec":    "opus", // ESP32接收的也是Opus编码
			"voice_id": c.cfg.VoiceID,
			// Opus配置: 匹配ESP32端的参数 (16kHz, 24kbps, 60ms)
			"opus_config": map[string]interface{}{
				"sample_rate":   16000, // 16kHz采样率
				"bitrate":       24000, // 24kbps比特率
				"frame_size_ms": 60,    // 每个Opus帧长60ms
				"use_cbr":       true,  // 使用CBR编码，帧大小更稳定
			},
		},
		"turn_detection": map[string]interface{}{
			"type": c.cfg.TurnDetectionType,
		},
		"need_play_prologue": c.cfg.NeedPlayPrologue,
	}

	if chatConfig != nil {
		data["chat_config"] = chatConfig
		if params, ok := chatConfig["parameters"]; ok {
			data["parameters"] = params
		}
		if vars, ok := chatConfig["custom_variables"]; ok {
			data["custom_variables"] = vars
		}
		if meta, ok := chatConfig["meta_data"]; ok {
			data["meta_data"] = meta
		}
	}

	// 如果有预设的 conversation_id，传递给 Coze 以复用对话
	c.mu.RLock()
	convID := c.conversationID
	c.mu.RUnlock()
	if convID != "" {
		data["conversation_id"] = convID
		c.log().Info("sending chat.update with existing conversation_id",
			zap.String("conversation_id", convID))
	}

	event := map[string]interface{}{
		"id":         generateEventID(),
		"event_type": "chat.update",
		"data":       data,
	}

	return c.sendEvent(event)
}

// SendAudio 发送音频数据
func (c *Client) SendAudio(data []byte) error {
	c.mu.RLock()
	if !c.connected {
		c.mu.RUnlock()
		return fmt.Errorf("not connected")
	}
	c.mu.RUnlock()

	// 构建input_audio_buffer.append事件
	event := map[string]interface{}{
		"id":         generateEventID(),
		"event_type": "input_audio_buffer.append",
		"data": map[string]interface{}{
			"delta": base64.StdEncoding.EncodeToString(data),
		},
	}

	return c.sendEvent(event)
}

// CompleteAudio 完成音频输入
func (c *Client) CompleteAudio() error {
	event := map[string]interface{}{
		"id":         generateEventID(),
		"event_type": "input_audio_buffer.complete",
	}
	return c.sendEvent(event)
}

// ClearAudio 清除音频缓冲区
func (c *Client) ClearAudio() error {
	event := map[string]interface{}{
		"id":         generateEventID(),
		"event_type": "input_audio_buffer.clear",
	}
	return c.sendEvent(event)
}

// CancelChat 取消对话 (用于打断AI输出)
func (c *Client) CancelChat() error {
	c.log().Debug("canceling chat (interrupt)")
	event := map[string]interface{}{
		"id":         generateEventID(),
		"event_type": "conversation.chat.cancel",
	}
	return c.sendEvent(event)
}

// Interrupt 打断AI输出 (CancelChat的别名，更语义化)
func (c *Client) Interrupt() error {
	return c.CancelChat()
}

// ClearConversation 清除对话上下文
func (c *Client) ClearConversation() error {
	event := map[string]interface{}{
		"id":         generateEventID(),
		"event_type": "conversation.clear",
	}
	return c.sendEvent(event)
}

// IsSpeaking 检查AI是否正在说话
func (c *Client) IsSpeaking() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.isSpeaking
}

// SendTextMessage 发送文本消息
func (c *Client) SendTextMessage(text string, role string) error {
	event := map[string]interface{}{
		"id":         generateEventID(),
		"event_type": "conversation.message.create",
		"data": map[string]interface{}{
			"role":         role,
			"content_type": "text",
			"content":      text,
		},
	}
	return c.sendEvent(event)
}

// InputTextGenerateAudio 生成语音（不触发机器人回复）
func (c *Client) InputTextGenerateAudio(text string) error {
	data := map[string]interface{}{
		"mode": "text",
		"text": text,
	}
	event := map[string]interface{}{
		"id":         generateEventID(),
		"event_type": "input_text.generate_audio",
		"data":       data,
	}
	payload, _ := json.Marshal(event)
	c.log().Info("sending input_text.generate_audio",
		zap.Int("text_len", utf8.RuneCountInString(text)),
		zap.String("payload", string(payload)))
	return c.sendEvent(event)
}

// SubmitToolOutputs 提交工具执行结果
func (c *Client) SubmitToolOutputs(chatID string, outputs []ToolOutput) error {
	event := map[string]interface{}{
		"id":         generateEventID(),
		"event_type": "conversation.chat.submit_tool_outputs",
		"data": map[string]interface{}{
			"chat_id":      chatID,
			"tool_outputs": outputs,
		},
	}
	return c.sendEvent(event)
}

// sendEvent 发送事件 - 通过channel异步发送，避免阻塞
func (c *Client) sendEvent(event map[string]interface{}) error {
	c.mu.RLock()
	if !c.connected {
		c.mu.RUnlock()
		return fmt.Errorf("not connected")
	}
	c.mu.RUnlock()

	data, err := json.Marshal(event)
	if err != nil {
		return err
	}

	c.log().SampledDebug(50, "sending event to Coze",
		zap.String("event_type", event["event_type"].(string)))

	// 通过channel发送，避免并发写入问题
	select {
	case c.sendChan <- data:
		return nil
	case <-c.ctx.Done():
		return fmt.Errorf("context cancelled")
	default:
		// channel满时，记录警告但仍尝试发送
		c.log().Warn("send channel full, trying direct send")
		return c.directSend(data)
	}
}

// directSend 直接发送数据（channel满时的回退机制）
func (c *Client) directSend(data []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	c.mu.RLock()
	conn := c.conn
	c.mu.RUnlock()

	if conn == nil {
		return fmt.Errorf("connection closed")
	}

	// 设置写入超时
	conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	err := conn.WriteMessage(websocket.TextMessage, data)
	conn.SetWriteDeadline(time.Time{}) // 清除超时
	return err
}

// sendLoop 发送循环 - 专门的协程处理发送，避免并发写入问题
func (c *Client) sendLoop() {
	for {
		select {
		case data := <-c.sendChan:
			c.writeMu.Lock()
			c.mu.RLock()
			conn := c.conn
			c.mu.RUnlock()

			if conn == nil {
				c.writeMu.Unlock()
				return
			}

			// 设置写入超时
			conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
				c.log().Error("send event failed", zap.Error(err))
				if c.onError != nil {
					c.onError(fmt.Errorf("send failed: %w", err))
				}
			}
			conn.SetWriteDeadline(time.Time{}) // 清除超时
			c.writeMu.Unlock()

		case <-c.ctx.Done():
			return
		}
	}
}

// receiveLoop 接收消息循环
func (c *Client) receiveLoop() {
	defer func() {
		c.mu.Lock()
		c.connected = false
		c.mu.Unlock()
	}()

	for {
		select {
		case <-c.ctx.Done():
			return
		default:
			c.mu.RLock()
			conn := c.conn
			c.mu.RUnlock()

			if conn == nil {
				return
			}

			_, message, err := conn.ReadMessage()
			if err != nil {
				if websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
					return
				}
				// 检查context是否已取消，避免关闭时的错误日志
				select {
				case <-c.ctx.Done():
					return
				default:
					c.log().Error("read message error", zap.Error(err))
					if c.onError != nil {
						c.onError(err)
					}
				}
				return
			}

			// 使用WaitGroup追踪处理中的消息
			c.processing.Add(1)
			c.handleMessage(message)
			c.processing.Done()
		}
	}
}

// handleMessage 处理接收到的消息
func (c *Client) handleMessage(message []byte) {
	var event map[string]interface{}
	if err := json.Unmarshal(message, &event); err != nil {
		c.log().Error("failed to parse event", zap.Error(err))
		return
	}

	eventType, _ := event["event_type"].(string)
	c.log().SampledDebug(50, "received event from Coze", zap.String("event_type", eventType))

	switch protocol.CozeEventType(eventType) {
	case protocol.CozeChatCreated:
		// 对话连接创建（Coze WebSocket 连接成功）
		c.log().Debug("chat.created received")
		if c.onChatOpened != nil {
			c.onChatOpened()
		}

	case protocol.CozeChatUpdated:
		// 对话配置更新完成
		c.log().Debug("chat.updated received")
		if c.onChatUpdated != nil {
			c.onChatUpdated()
		}

	case protocol.CozeConversationChatCreated:
		// 对话开始
		if data, ok := event["data"].(map[string]interface{}); ok {
			c.conversationID, _ = data["conversation_id"].(string)
			c.chatID, _ = data["id"].(string)
			c.log().Debug("conversation.chat.created",
				zap.String("conversation_id", c.conversationID),
				zap.String("chat_id", c.chatID))
			if c.onChatCreated != nil {
				c.onChatCreated(c.conversationID, c.chatID)
			}
		}

	case protocol.CozeConversationChatInProgress:
		// 对话正在处理
		c.mu.Lock()
		c.isSpeaking = true
		c.mu.Unlock()
		c.log().Debug("conversation.chat.in_progress")
		if c.onChatInProgress != nil {
			c.onChatInProgress()
		}

	case protocol.CozeConversationAudioDelta:
		// 音频数据增量（高频日志，使用采样）
		if data, ok := event["data"].(map[string]interface{}); ok {
			if content, ok := data["content"].(string); ok {
				audioData, err := base64.StdEncoding.DecodeString(content)
				if err == nil && c.onAudioDelta != nil {
					// 采样日志: 每100个包打印一次
					if len(audioData) > 8 {
						c.log().SampledDebug(50, "audio delta received",
							zap.Int("size", len(audioData)))
					}
					c.onAudioDelta(audioData)
				}
			}
		}

	case protocol.CozeConversationAudioCompleted:
		// 语音回复完成
		c.log().Debug("conversation.audio.completed")
		if c.onAudioCompleted != nil {
			c.onAudioCompleted()
		}

	case protocol.CozeConversationMessageCompleted:
		// 消息完成
		if data, ok := event["data"].(map[string]interface{}); ok {
			role, _ := data["role"].(string)
			content, _ := data["content"].(string)
			c.log().Debug("conversation.message.completed",
				zap.String("role", role),
				zap.String("content", content))
			if c.onMessageCompleted != nil {
				c.onMessageCompleted(role, content)
			}
		}

	case protocol.CozeConversationMessageDelta:
		// 文本增量
		if data, ok := event["data"].(map[string]interface{}); ok {
			if content, ok := data["content"].(string); ok {
				if c.onTextDelta != nil {
					c.onTextDelta(content)
				}
			}
		}

	case protocol.CozeConversationAudioTranscriptUpdate:
		// 语音识别更新
		if data, ok := event["data"].(map[string]interface{}); ok {
			if content, ok := data["content"].(string); ok {
				if c.onSTT != nil {
					c.onSTT(content, false)
				}
			}
		}

	case protocol.CozeConversationAudioTranscriptCompleted:
		// 语音识别完成
		if data, ok := event["data"].(map[string]interface{}); ok {
			if content, ok := data["content"].(string); ok {
				if c.onSTT != nil {
					c.onSTT(content, true)
				}
			}
		}

	case protocol.CozeConversationAudioSentenceStart:
		// 新句子开始
		logger.Debug("conversation.audio.sentence_start", zap.Any("data", event["data"]))
		if data, ok := event["data"].(map[string]interface{}); ok {
			// 尝试从 content 字段获取（Coze 可能使用 content 而不是 text）
			var text string
			if t, ok := data["text"].(string); ok {
				text = t
			} else if t, ok := data["content"].(string); ok {
				text = t
			}
			if c.onAudioSentenceStart != nil {
				c.onAudioSentenceStart(text)
			}
		}

	case protocol.CozeConversationChatCompleted:
		// 对话完成
		c.mu.Lock()
		c.isSpeaking = false
		c.mu.Unlock()
		c.log().Debug("conversation.chat.completed")
		if c.onChatCompleted != nil {
			c.onChatCompleted()
		}

	case protocol.CozeConversationChatCanceled:
		// 对话被取消/打断
		c.mu.Lock()
		c.isSpeaking = false
		c.mu.Unlock()
		c.log().Debug("conversation.chat.canceled")
		if c.onChatCanceled != nil {
			c.onChatCanceled()
		}

	case protocol.CozeConversationChatFailed:
		// 对话失败
		c.mu.Lock()
		c.isSpeaking = false
		c.mu.Unlock()
		if data, ok := event["data"].(map[string]interface{}); ok {
			var errMsg string
			if lastErr, ok := data["last_error"].(map[string]interface{}); ok {
				errMsg, _ = lastErr["msg"].(string)
			}
			c.log().Error("conversation.chat.failed", zap.String("error", errMsg))
			if c.onChatFailed != nil {
				c.onChatFailed(errMsg)
			}
		}

	case protocol.CozeConversationChatRequiresAction:
		// 需要执行端插件
		c.handleRequiresAction(event)

	case protocol.CozeInputAudioBufferSpeechStarted:
		// 检测到用户开始说话 (server_vad模式)
		// 这是实现自动打断的关键事件：当用户开始说话时，如果AI正在说话，应该打断
		c.log().Info("input_audio_buffer.speech_started - user started speaking",
			zap.Bool("is_speaking", c.isSpeaking))
		if c.onSpeechStarted != nil {
			c.onSpeechStarted()
		}

	case protocol.CozeInputAudioBufferSpeechStopped:
		// 检测到用户停止说话 (server_vad模式)
		c.log().Info("input_audio_buffer.speech_stopped - user stopped speaking")
		if c.onSpeechStopped != nil {
			c.onSpeechStopped()
		}

	case protocol.CozeInputAudioBufferCompleted:
		// 音频输入完成
		c.log().Debug("input_audio_buffer.completed")

	case protocol.CozeInputAudioBufferCleared:
		// 音频缓冲区已清除
		c.log().Debug("input_audio_buffer.cleared")

	case protocol.CozeConversationCleared:
		// 对话上下文已清除
		c.log().Debug("conversation.cleared")

	case protocol.CozeError:
		// 错误
		if data, ok := event["data"].(map[string]interface{}); ok {
			errMsg, _ := data["msg"].(string)
			if c.onError != nil {
				c.onError(fmt.Errorf("coze error: %s", errMsg))
			}
		}
	}
}

// handleRequiresAction 处理requires_action事件
func (c *Client) handleRequiresAction(event map[string]interface{}) {
	data, ok := event["data"].(map[string]interface{})
	if !ok {
		return
	}

	chatID, _ := data["id"].(string)
	requiredAction, ok := data["required_action"].(map[string]interface{})
	if !ok {
		return
	}

	submitToolOutputs, ok := requiredAction["submit_tool_outputs"].(map[string]interface{})
	if !ok {
		return
	}

	toolCallsRaw, ok := submitToolOutputs["tool_calls"].([]interface{})
	if !ok {
		return
	}

	var toolCalls []ToolCall
	for _, tc := range toolCallsRaw {
		tcMap, ok := tc.(map[string]interface{})
		if !ok {
			continue
		}

		toolCall := ToolCall{
			ID:   tcMap["id"].(string),
			Type: tcMap["type"].(string),
		}

		if fn, ok := tcMap["function"].(map[string]interface{}); ok {
			toolCall.Function.Name = fn["name"].(string)
			toolCall.Function.Arguments = fn["arguments"].(string)
		}

		toolCalls = append(toolCalls, toolCall)
	}

	if c.onRequiresAction != nil && len(toolCalls) > 0 {
		c.onRequiresAction(chatID, toolCalls)
	}
}

// SetOnAudioDelta 设置音频数据回调
func (c *Client) SetOnAudioDelta(handler func(data []byte)) {
	c.onAudioDelta = handler
}

// SetOnTextDelta 设置文本增量回调
func (c *Client) SetOnTextDelta(handler func(text string)) {
	c.onTextDelta = handler
}

// SetOnSTT 设置STT回调
func (c *Client) SetOnSTT(handler func(text string, completed bool)) {
	c.onSTT = handler
}

// SetOnChatCompleted 设置对话完成回调
func (c *Client) SetOnChatCompleted(handler func()) {
	c.onChatCompleted = handler
}

// SetOnChatFailed 设置对话失败回调
func (c *Client) SetOnChatFailed(handler func(errMsg string)) {
	c.onChatFailed = handler
}

// SetOnRequiresAction 设置requires_action回调
func (c *Client) SetOnRequiresAction(handler func(chatID string, toolCalls []ToolCall)) {
	c.onRequiresAction = handler
}

// SetOnSpeechStarted 设置开始说话回调
func (c *Client) SetOnSpeechStarted(handler func()) {
	c.onSpeechStarted = handler
}

// SetOnSpeechStopped 设置停止说话回调
func (c *Client) SetOnSpeechStopped(handler func()) {
	c.onSpeechStopped = handler
}

// SetOnAudioSentenceStart 设置句子开始回调
func (c *Client) SetOnAudioSentenceStart(handler func(text string)) {
	c.onAudioSentenceStart = handler
}

// SetOnAudioCompleted 设置音频完成回调
func (c *Client) SetOnAudioCompleted(handler func()) {
	c.onAudioCompleted = handler
}

// SetOnMessageCompleted 设置消息完成回调
// role: "user" 或 "assistant"
func (c *Client) SetOnMessageCompleted(handler func(role, content string)) {
	c.onMessageCompleted = handler
}

// SetOnChatOpened 设置 Coze 连接成功回调（chat.created 事件）
func (c *Client) SetOnChatOpened(handler func()) {
	c.onChatOpened = handler
}

// SetOnChatCreated 设置对话创建回调（conversation.chat.created 事件）
func (c *Client) SetOnChatCreated(handler func(conversationID, chatID string)) {
	c.onChatCreated = handler
}

// SetOnChatUpdated 设置对话配置更新回调
func (c *Client) SetOnChatUpdated(handler func()) {
	c.onChatUpdated = handler
}

// SetOnChatInProgress 设置对话进行中回调
func (c *Client) SetOnChatInProgress(handler func()) {
	c.onChatInProgress = handler
}

// SetOnChatCanceled 设置对话取消回调
func (c *Client) SetOnChatCanceled(handler func()) {
	c.onChatCanceled = handler
}

// SetOnError 设置错误回调
func (c *Client) SetOnError(handler func(err error)) {
	c.onError = handler
}

// Close 关闭连接 - 优雅关闭，等待处理完成
func (c *Client) Close() error {
	c.mu.Lock()
	if !c.connected {
		c.mu.Unlock()
		return nil
	}
	c.connected = false
	c.mu.Unlock()

	// 取消context，通知所有协程退出
	c.cancel()

	// 等待正在处理的消息完成（最多等待3秒）
	done := make(chan struct{})
	go func() {
		c.processing.Wait()
		close(done)
	}()

	select {
	case <-done:
		// 处理完成
	case <-time.After(3 * time.Second):
		c.log().Warn("timeout waiting for message processing to complete")
	}

	// 关闭连接
	c.mu.Lock()
	conn := c.conn
	c.conn = nil
	c.mu.Unlock()

	if conn != nil {
		return conn.Close()
	}
	return nil
}

// IsConnected 检查是否已连接
func (c *Client) IsConnected() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.connected
}

// GetConversationID 获取会话ID
func (c *Client) GetConversationID() string {
	return c.conversationID
}

// GetChatID 获取对话ID
func (c *Client) GetChatID() string {
	return c.chatID
}

// SetConversationID 设置 conversation_id（用于复用已有对话）
func (c *Client) SetConversationID(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.conversationID = id
}

// 生成事件ID
func generateEventID() string {
	return fmt.Sprintf("%d", time.Now().UnixNano())
}
