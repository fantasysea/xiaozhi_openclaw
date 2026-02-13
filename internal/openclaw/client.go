package openclaw

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"go.uber.org/zap"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/config"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/pkg/logger"
)

// Client OpenClaw 客户端，管理 STT → Chat → TTS 流水线
type Client struct {
	cfg    *config.OpenClawConfig
	Logger *logger.SessionLogger

	// Gateway WebSocket 连接
	gwConn    *websocket.Conn
	gwMu      sync.Mutex
	connected bool

	// 音频积累缓冲
	audioBuf   [][]byte
	audioBufMu sync.Mutex

	// 状态
	speaking  bool // AI 是否正在回复
	sessionID string

	// 事件回调（兼容 Coze 回调模式）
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
		cfg:      cfg,
		audioBuf: make([][]byte, 0, 256),
	}
}

// SetLogger 设置会话日志器
func (c *Client) SetLogger(l *logger.SessionLogger) { c.Logger = l }

func (c *Client) log() *logger.SessionLogger {
	if c.Logger != nil {
		return c.Logger
	}
	return logger.NewSessionLogger("", "")
}

// --- 回调设置（兼容 Coze 接口） ---

func (c *Client) SetOnAudioDelta(fn func([]byte))              { c.onAudioDelta = fn }
func (c *Client) SetOnSTT(fn func(string, bool))               { c.onSTT = fn }
func (c *Client) SetOnTextDelta(fn func(string))                { c.onTextDelta = fn }
func (c *Client) SetOnChatCompleted(fn func())                  { c.onChatCompleted = fn }
func (c *Client) SetOnChatFailed(fn func(string))               { c.onChatFailed = fn }
func (c *Client) SetOnChatOpened(fn func())                     { c.onChatOpened = fn }
func (c *Client) SetOnSpeechStarted(fn func())                  { c.onSpeechStarted = fn }
func (c *Client) SetOnSpeechStopped(fn func())                  { c.onSpeechStopped = fn }
func (c *Client) SetOnMessageCompleted(fn func(string, string)) { c.onMessageCompleted = fn }
func (c *Client) SetOnError(fn func(error))                     { c.onError = fn }

// --- 连接管理 ---

// Connect 连接到 OpenClaw Gateway（标记就绪状态，实际连接在首次 chat 时建立）
func (c *Client) Connect() error {
	c.connected = true
	c.log().Info("OpenClaw client ready",
		zap.String("gateway", c.cfg.GatewayURL))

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
	c.gwMu.Unlock()
}

// --- 音频处理 ---

// SendAudio 接收一帧 Opus 音频，累积到缓冲区
func (c *Client) SendAudio(data []byte) {
	c.audioBufMu.Lock()
	// 复制数据避免外部修改
	frame := make([]byte, len(data))
	copy(frame, data)
	c.audioBuf = append(c.audioBuf, frame)
	c.audioBufMu.Unlock()
}

// ProcessAccumulatedAudio 处理累积的音频：STT → Chat → TTS → 回调
// 在用户停止说话后调用
func (c *Client) ProcessAccumulatedAudio() {
	// 取出缓冲区数据
	c.audioBufMu.Lock()
	frames := c.audioBuf
	c.audioBuf = make([][]byte, 0, 256)
	c.audioBufMu.Unlock()

	if len(frames) == 0 {
		c.log().Debug("no audio to process")
		return
	}

	c.log().Info("processing accumulated audio",
		zap.Int("frames", len(frames)))

	go c.runPipeline(frames)
}

// runPipeline 异步执行 STT → Chat → TTS 流水线
func (c *Client) runPipeline(frames [][]byte) {
	c.speaking = true
	defer func() {
		c.speaking = false
		if c.onChatCompleted != nil {
			c.onChatCompleted()
		}
	}()

	// 1. 将 Opus 帧写入临时文件
	audioFile, err := c.saveAudioToFile(frames)
	if err != nil {
		c.log().Error("failed to save audio file", zap.Error(err))
		c.emitError(fmt.Errorf("保存音频失败: %w", err))
		return
	}
	defer os.Remove(audioFile)

	// 2. STT：语音识别
	text, err := c.transcribe(audioFile)
	if err != nil {
		c.log().Error("STT failed", zap.Error(err))
		c.emitError(fmt.Errorf("语音识别失败: %w", err))
		return
	}
	if text == "" {
		c.log().Debug("STT returned empty text, skipping")
		return
	}

	c.log().Info("STT result", zap.String("text", text))
	if c.onSTT != nil {
		c.onSTT(text, true)
	}

	// 3. Chat：发送到 OpenClaw，获取回复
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

	// 4. TTS：文本转语音
	ttsFile, err := c.synthesize(reply)
	if err != nil {
		c.log().Error("TTS failed", zap.Error(err))
		// TTS 失败不算致命错误，文本已发送
		return
	}
	defer os.Remove(ttsFile)

	// 5. 转换为 ESP32 兼容的 Opus 帧并回调
	err = c.convertAndEmitAudio(ttsFile)
	if err != nil {
		c.log().Error("audio conversion failed", zap.Error(err))
		c.emitError(fmt.Errorf("音频转换失败: %w", err))
	}
}

// saveAudioToFile 将 Opus 帧写入 OGG/Opus 临时文件
func (c *Client) saveAudioToFile(frames [][]byte) (string, error) {
	tmpFile, err := os.CreateTemp("", "xiaozhi-audio-*.opus")
	if err != nil {
		return "", err
	}
	defer tmpFile.Close()

	// 直接写入原始 Opus 帧（ffmpeg 可以处理裸 Opus 数据）
	for _, frame := range frames {
		if _, err := tmpFile.Write(frame); err != nil {
			os.Remove(tmpFile.Name())
			return "", err
		}
	}
	return tmpFile.Name(), nil
}

// --- STT（语音识别）---

// transcribe 调用 OpenAI 兼容的 Whisper API（支持 Groq 免费 API / 本地 Whisper）
func (c *Client) transcribe(audioFile string) (string, error) {
	if c.cfg.STT.URL == "" {
		return "", fmt.Errorf("STT URL not configured")
	}

	// 构建 multipart 请求
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)

	// 添加音频文件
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

	// 添加模型参数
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
		return "", fmt.Errorf("failed to decode STT response: %w", err)
	}
	return result.Text, nil
}

// --- Chat（对话）---

// chat 通过 OpenClaw Gateway HTTP API 发送消息
func (c *Client) chat(text string) (string, error) {
	// 使用 HTTP API 发送聊天请求（比 WebSocket 更简单可靠）
	url := fmt.Sprintf("%s/api/chat", c.cfg.GatewayURL)

	reqBody, _ := json.Marshal(map[string]interface{}{
		"message":        text,
		"sessionKey":     c.sessionID,
		"idempotencyKey": fmt.Sprintf("xiaozhi-%d", time.Now().UnixNano()),
	})

	req, err := http.NewRequest("POST", url, bytes.NewReader(reqBody))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.cfg.GatewayToken != "" {
		req.Header.Set("Authorization", "Bearer "+c.cfg.GatewayToken)
	}

	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("chat request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("chat returned %d: %s", resp.StatusCode, string(respBody))
	}

	var result struct {
		Reply string `json:"reply"`
		Text  string `json:"text"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", fmt.Errorf("failed to decode chat response: %w", err)
	}

	reply := result.Reply
	if reply == "" {
		reply = result.Text
	}
	return reply, nil
}

// --- TTS（语音合成）---

// synthesize 使用 Edge TTS 将文本转为音频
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

// edgeTTS 调用 edge-tts CLI（需要已安装 pip install edge-tts）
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

// openaiTTS 调用 OpenAI 兼容 TTS API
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

// --- 音频转换 ---

// convertAndEmitAudio 将 TTS 输出转换为 ESP32 兼容的 Opus 帧并逐帧回调
func (c *Client) convertAndEmitAudio(audioFile string) error {
	if c.onAudioDelta == nil {
		return nil
	}

	// 使用 ffmpeg 转换为 ESP32 兼容的原始 Opus 帧
	// ESP32 期望: 16kHz, 单声道, Opus, 60ms 帧, ~24kbps CBR
	outFile := audioFile + ".opus"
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

	// 读取转换后的 Opus 文件并分帧发送
	data, err := os.ReadFile(outFile)
	if err != nil {
		return err
	}

	// Opus 文件是 OGG 容器格式，需要提取原始帧
	// 简化处理：按固定大小分块发送（ESP32 端会处理）
	frameSize := 960 // 60ms @ 16kHz 的 Opus 帧大约 120-180 bytes, 这里按固定块发送
	_ = frameSize

	// 直接发送整个文件数据，让 ESP32 端的 Opus 解码器处理
	// 对于 OGG/Opus 容器，ESP32 需要能解析 OGG 页面
	// 实际场景中可能需要更精细的帧提取
	chunkSize := 960 // 每次发送的字节数（约一帧 Opus 数据的大小）
	for i := 0; i < len(data); i += chunkSize {
		end := i + chunkSize
		if end > len(data) {
			end = len(data)
		}
		c.onAudioDelta(data[i:end])
	}

	return nil
}

// --- 工具方法 ---

func (c *Client) emitError(err error) {
	if c.onChatFailed != nil {
		c.onChatFailed(err.Error())
	}
	if c.onError != nil {
		c.onError(err)
	}
}

// IsSpeaking AI 是否正在说话
func (c *Client) IsSpeaking() bool { return c.speaking }

// SetSessionID 设置会话 ID
func (c *Client) SetSessionID(id string) { c.sessionID = id }

// ClearAudioBuffer 清空音频缓冲区
func (c *Client) ClearAudioBuffer() {
	c.audioBufMu.Lock()
	c.audioBuf = c.audioBuf[:0]
	c.audioBufMu.Unlock()
}

func truncate(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}
