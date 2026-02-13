package protocol

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"time"
)

// Converter 协议转换器
// 负责小智协议和Coze协议之间的双向转换
type Converter struct {
	sessionID string
}

// NewConverter 创建协议转换器
func NewConverter(sessionID string) *Converter {
	return &Converter{sessionID: sessionID}
}

// ===================== 小智 -> Coze 转换 =====================

// XiaozhiAudioToCozeInput 将小智音频转换为Coze输入事件
func (c *Converter) XiaozhiAudioToCozeInput(audioData []byte) map[string]interface{} {
	return map[string]interface{}{
		"id":         generateEventID(),
		"event_type": string(CozeInputAudioBufferAppend),
		"data": map[string]interface{}{
			"delta": base64.StdEncoding.EncodeToString(audioData),
		},
	}
}

// XiaozhiListenStartToCoze 将小智listen start转换为Coze事件
func (c *Converter) XiaozhiListenStartToCoze() map[string]interface{} {
	// 小智开始监听时，Coze不需要特殊事件，音频会持续发送
	return nil
}

// XiaozhiListenStopToCoze 将小智listen stop转换为Coze完成音频事件
func (c *Converter) XiaozhiListenStopToCoze() map[string]interface{} {
	return map[string]interface{}{
		"id":         generateEventID(),
		"event_type": string(CozeInputAudioBufferComplete),
	}
}

// XiaozhiAbortToCoze 将小智abort转换为Coze取消事件
func (c *Converter) XiaozhiAbortToCoze() map[string]interface{} {
	return map[string]interface{}{
		"id":         generateEventID(),
		"event_type": string(CozeConversationChatCancel),
	}
}

// ===================== Coze -> 小智 转换 =====================

// CozeSTTToXiaozhi 将Coze语音识别结果转换为小智STT消息
func (c *Converter) CozeSTTToXiaozhi(text string) *XiaozhiSTTMessage {
	return &XiaozhiSTTMessage{
		XiaozhiBaseMessage: XiaozhiBaseMessage{
			Type:      XiaozhiMsgSTT,
			SessionID: c.sessionID,
		},
		Text: text,
	}
}

// CozeTTSStartToXiaozhi 将Coze TTS开始转换为小智TTS消息
func (c *Converter) CozeTTSStartToXiaozhi() *XiaozhiTTSMessage {
	return &XiaozhiTTSMessage{
		XiaozhiBaseMessage: XiaozhiBaseMessage{
			Type:      XiaozhiMsgTTS,
			SessionID: c.sessionID,
		},
		State: TTSStateStart,
	}
}

// CozeTTSStopToXiaozhi 将Coze TTS结束转换为小智TTS消息
func (c *Converter) CozeTTSStopToXiaozhi() *XiaozhiTTSMessage {
	return &XiaozhiTTSMessage{
		XiaozhiBaseMessage: XiaozhiBaseMessage{
			Type:      XiaozhiMsgTTS,
			SessionID: c.sessionID,
		},
		State: TTSStateStop,
	}
}

// CozeSentenceStartToXiaozhi 将Coze句子开始转换为小智TTS消息
func (c *Converter) CozeSentenceStartToXiaozhi(text string) *XiaozhiTTSMessage {
	return &XiaozhiTTSMessage{
		XiaozhiBaseMessage: XiaozhiBaseMessage{
			Type:      XiaozhiMsgTTS,
			SessionID: c.sessionID,
		},
		State: TTSStateSentenceStart,
		Text:  text,
	}
}

// CozeEmotionToXiaozhi 将Coze情绪转换为小智LLM消息
func (c *Converter) CozeEmotionToXiaozhi(emotion, text string) *XiaozhiLLMMessage {
	return &XiaozhiLLMMessage{
		XiaozhiBaseMessage: XiaozhiBaseMessage{
			Type:      XiaozhiMsgLLM,
			SessionID: c.sessionID,
		},
		Emotion: emotion,
		Text:    text,
	}
}

// ===================== 工具转换 =====================

// CozeToolCallToMCP 将Coze工具调用转换为MCP请求
func (c *Converter) CozeToolCallToMCP(toolName, arguments string, mcpID int) *XiaozhiMCPMessage {
	mcpRequest := map[string]interface{}{
		"jsonrpc": "2.0",
		"method":  "tools/call",
		"params": map[string]interface{}{
			"name":      toolName,
			"arguments": json.RawMessage(arguments),
		},
		"id": mcpID,
	}

	payload, _ := json.Marshal(mcpRequest)
	return &XiaozhiMCPMessage{
		XiaozhiBaseMessage: XiaozhiBaseMessage{
			Type:      XiaozhiMsgMCP,
			SessionID: c.sessionID,
		},
		Payload: payload,
	}
}

// MCPResultToCozeOutput 将MCP结果转换为Coze工具输出
func (c *Converter) MCPResultToCozeOutput(toolCallID string, result interface{}, isError bool) map[string]interface{} {
	var output string

	switch v := result.(type) {
	case string:
		output = v
	case error:
		output = `{"error": "` + v.Error() + `"}`
	default:
		data, _ := json.Marshal(result)
		output = string(data)
	}

	return map[string]interface{}{
		"tool_call_id": toolCallID,
		"output":       output,
	}
}

// ===================== 辅助函数 =====================

// ParseXiaozhiMessage 解析小智消息
func ParseXiaozhiMessage(data []byte) (XiaozhiMessageType, interface{}, error) {
	var baseMsg XiaozhiBaseMessage
	if err := json.Unmarshal(data, &baseMsg); err != nil {
		return "", nil, err
	}

	switch baseMsg.Type {
	case XiaozhiMsgHello:
		var msg XiaozhiHelloMessage
		if err := json.Unmarshal(data, &msg); err != nil {
			return "", nil, err
		}
		return XiaozhiMsgHello, &msg, nil

	case XiaozhiMsgListen:
		var msg XiaozhiListenMessage
		if err := json.Unmarshal(data, &msg); err != nil {
			return "", nil, err
		}
		return XiaozhiMsgListen, &msg, nil

	case XiaozhiMsgAbort:
		var msg XiaozhiAbortMessage
		if err := json.Unmarshal(data, &msg); err != nil {
			return "", nil, err
		}
		return XiaozhiMsgAbort, &msg, nil

	case XiaozhiMsgMCP:
		var msg XiaozhiMCPMessage
		if err := json.Unmarshal(data, &msg); err != nil {
			return "", nil, err
		}
		return XiaozhiMsgMCP, &msg, nil

	default:
		return baseMsg.Type, &baseMsg, nil
	}
}

// 生成事件ID
func generateEventID() string {
	return fmt.Sprintf("%d", time.Now().UnixNano())
}
