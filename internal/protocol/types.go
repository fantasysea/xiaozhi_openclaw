package protocol

import "encoding/json"

// ===================== 小智协议消息类型 =====================

// XiaozhiMessageType 小智消息类型
type XiaozhiMessageType string

const (
	XiaozhiMsgHello   XiaozhiMessageType = "hello"
	XiaozhiMsgListen  XiaozhiMessageType = "listen"
	XiaozhiMsgAbort   XiaozhiMessageType = "abort"
	XiaozhiMsgSTT     XiaozhiMessageType = "stt"
	XiaozhiMsgLLM     XiaozhiMessageType = "llm"
	XiaozhiMsgTTS     XiaozhiMessageType = "tts"
	XiaozhiMsgMic     XiaozhiMessageType = "mic"
	XiaozhiMsgMicStop XiaozhiMessageType = "mic_stop" // 设备确认已停止发送音频
	XiaozhiMsgMCP     XiaozhiMessageType = "mcp"
	XiaozhiMsgSystem  XiaozhiMessageType = "system"
	XiaozhiMsgCustom  XiaozhiMessageType = "custom"
)

// ListenState 监听状态
type ListenState string

const (
	ListenStateStart  ListenState = "start"
	ListenStateStop   ListenState = "stop"
	ListenStateDetect ListenState = "detect"
)

// ListenMode 监听模式
type ListenMode string

const (
	ListenModeAuto     ListenMode = "auto"
	ListenModeManual   ListenMode = "manual"
	ListenModeRealtime ListenMode = "realtime"
)

// TTSState TTS状态
type TTSState string

const (
	TTSStateStart         TTSState = "start"
	TTSStateStop          TTSState = "stop"
	TTSStateSentenceStart TTSState = "sentence_start"
)

// ===================== 小智协议消息结构 =====================

// XiaozhiBaseMessage 基础消息结构
type XiaozhiBaseMessage struct {
	Type      XiaozhiMessageType `json:"type"`
	SessionID string             `json:"session_id,omitempty"`
}

// XiaozhiHelloMessage 设备Hello消息
type XiaozhiHelloMessage struct {
	XiaozhiBaseMessage
	Version     int                 `json:"version"`
	Transport   string              `json:"transport"`
	Features    *XiaozhiFeatures    `json:"features,omitempty"`
	AudioParams *XiaozhiAudioParams `json:"audio_params,omitempty"`
}

// XiaozhiFeatures 设备特性
type XiaozhiFeatures struct {
	MCP bool `json:"mcp,omitempty"`
	AEC bool `json:"aec,omitempty"`
}

// XiaozhiAudioParams 音频参数
type XiaozhiAudioParams struct {
	Format        string `json:"format"`         // opus
	SampleRate    int    `json:"sample_rate"`    // 16000
	Channels      int    `json:"channels"`       // 1
	FrameDuration int    `json:"frame_duration"` // 60
}

// XiaozhiServerHello 服务器Hello响应
type XiaozhiServerHello struct {
	XiaozhiBaseMessage
	Transport   string              `json:"transport"`
	AudioParams *XiaozhiAudioParams `json:"audio_params,omitempty"`
}

// XiaozhiListenMessage 监听消息
type XiaozhiListenMessage struct {
	XiaozhiBaseMessage
	State ListenState `json:"state"`
	Mode  ListenMode  `json:"mode,omitempty"`
	Text  string      `json:"text,omitempty"` // 唤醒词
}

// XiaozhiAbortMessage 终止消息
type XiaozhiAbortMessage struct {
	XiaozhiBaseMessage
	Reason string `json:"reason,omitempty"`
}

// XiaozhiSTTMessage STT结果消息
type XiaozhiSTTMessage struct {
	XiaozhiBaseMessage
	Text string `json:"text"`
}

// XiaozhiLLMMessage LLM表情消息
type XiaozhiLLMMessage struct {
	XiaozhiBaseMessage
	Emotion string `json:"emotion,omitempty"`
	Text    string `json:"text,omitempty"`
}

// XiaozhiTTSMessage TTS消息
type XiaozhiTTSMessage struct {
	XiaozhiBaseMessage
	State TTSState `json:"state"`
	Text  string   `json:"text,omitempty"`
}

// XiaozhiMicMessage 麦克风控制消息（例如 state: "stop"）
type XiaozhiMicMessage struct {
	XiaozhiBaseMessage
	State string `json:"state"`
}

// XiaozhiMCPMessage MCP消息
type XiaozhiMCPMessage struct {
	XiaozhiBaseMessage
	Payload json.RawMessage `json:"payload"`
}

// XiaozhiSystemMessage 系统消息
type XiaozhiSystemMessage struct {
	XiaozhiBaseMessage
	Command string `json:"command"`
}

// ===================== 二进制协议 =====================

// BinaryProtocolVersion 二进制协议版本
type BinaryProtocolVersion int

const (
	BinaryProtocolV1 BinaryProtocolVersion = 1
	BinaryProtocolV2 BinaryProtocolVersion = 2
	BinaryProtocolV3 BinaryProtocolVersion = 3
)

// BinaryProtocol2Header V2协议头
type BinaryProtocol2Header struct {
	Version     uint16 // 协议版本
	Type        uint16 // 消息类型 (0: OPUS, 1: JSON)
	Reserved    uint32 // 保留字段
	Timestamp   uint32 // 时间戳（毫秒）
	PayloadSize uint32 // 负载大小
}

// BinaryProtocol3Header V3协议头
type BinaryProtocol3Header struct {
	Type        uint8  // 消息类型
	Reserved    uint8  // 保留字段
	PayloadSize uint16 // 负载大小
}

// ===================== Coze事件类型映射 =====================

// CozeEventType Coze事件类型
type CozeEventType string

const (
	// ==================== 通用事件 ====================
	CozeClientError CozeEventType = "client_error" // SDK错误
	CozeClosed      CozeEventType = "closed"       // 连接关闭
	CozeError       CozeEventType = "error"        // 服务端错误

	// ==================== v1/audio/speech 语音合成事件 ====================
	// 客户端请求
	CozeSpeechUpdate            CozeEventType = "speech.update"              // 更新语音合成配置
	CozeInputTextBufferAppend   CozeEventType = "input_text_buffer.append"   // 流式输入文字
	CozeInputTextBufferComplete CozeEventType = "input_text_buffer.complete" // 提交文字
	// 服务端响应
	CozeSpeechCreated            CozeEventType = "speech.created"              // 语音合成连接成功
	CozeSpeechUpdated            CozeEventType = "speech.updated"              // 配置更新完成
	CozeInputTextBufferCompleted CozeEventType = "input_text_buffer.completed" // 文字提交完成
	CozeSpeechAudioUpdate        CozeEventType = "speech.audio.update"         // 合成增量语音
	CozeSpeechAudioCompleted     CozeEventType = "speech.audio.completed"      // 合成完成

	// ==================== v1/audio/transcriptions 语音识别事件 ====================
	// 客户端请求
	CozeTranscriptionsUpdate     CozeEventType = "transcriptions.update"       // 更新语音识别配置
	CozeInputAudioBufferAppend   CozeEventType = "input_audio_buffer.append"   // 流式上传音频片段
	CozeInputAudioBufferComplete CozeEventType = "input_audio_buffer.complete" // 提交音频
	CozeInputAudioBufferClear    CozeEventType = "input_audio_buffer.clear"    // 清除缓冲区音频
	// 服务端响应
	CozeTranscriptionsCreated          CozeEventType = "transcriptions.created"           // 连接成功
	CozeTranscriptionsUpdated          CozeEventType = "transcriptions.updated"           // 配置更新成功
	CozeInputAudioBufferCompleted      CozeEventType = "input_audio_buffer.completed"     // 音频提交完成
	CozeInputAudioBufferCleared        CozeEventType = "input_audio_buffer.cleared"       // 音频清除成功
	CozeTranscriptionsMessageUpdate    CozeEventType = "transcriptions.message.update"    // 识别出文字
	CozeTranscriptionsMessageCompleted CozeEventType = "transcriptions.message.completed" // 识别完成

	// ==================== v1/chat 实时对话事件 ====================
	// 客户端请求
	CozeChatUpdate                        CozeEventType = "chat.update"                           // 更新对话配置
	CozeConversationMessageCreate         CozeEventType = "conversation.message.create"           // 手动提交对话内容
	CozeConversationClear                 CozeEventType = "conversation.clear"                    // 清除上下文
	CozeConversationChatSubmitToolOutputs CozeEventType = "conversation.chat.submit_tool_outputs" // 提交端插件执行结果
	CozeConversationChatCancel            CozeEventType = "conversation.chat.cancel"              // 打断智能体输出
	CozeInputTextGenerateAudio            CozeEventType = "input_text.generate_audio"             // 文本生成语音
	// 服务端响应
	CozeChatCreated                          CozeEventType = "chat.created"                            // 对话连接成功
	CozeChatUpdated                          CozeEventType = "chat.updated"                            // 对话配置成功
	CozeConversationChatCreated              CozeEventType = "conversation.chat.created"               // 对话开始
	CozeConversationChatInProgress           CozeEventType = "conversation.chat.in_progress"           // 对话正在处理
	CozeConversationMessageDelta             CozeEventType = "conversation.message.delta"              // 增量消息
	CozeConversationAudioSentenceStart       CozeEventType = "conversation.audio.sentence_start"       // 增量语音字幕
	CozeConversationAudioDelta               CozeEventType = "conversation.audio.delta"                // 增量语音
	CozeConversationMessageCompleted         CozeEventType = "conversation.message.completed"          // 消息完成
	CozeConversationAudioCompleted           CozeEventType = "conversation.audio.completed"            // 语音回复完成
	CozeConversationChatCompleted            CozeEventType = "conversation.chat.completed"             // 对话完成
	CozeConversationChatFailed               CozeEventType = "conversation.chat.failed"                // 对话失败
	CozeConversationCleared                  CozeEventType = "conversation.cleared"                    // 上下文清除完成
	CozeConversationChatCanceled             CozeEventType = "conversation.chat.canceled"              // 智能体输出中断
	CozeConversationAudioTranscriptUpdate    CozeEventType = "conversation.audio_transcript.update"    // 用户语音识别字幕
	CozeConversationAudioTranscriptCompleted CozeEventType = "conversation.audio_transcript.completed" // 用户语音识别完成
	CozeConversationChatRequiresAction       CozeEventType = "conversation.chat.requires_action"       // 端插件请求
	CozeInputAudioBufferSpeechStarted        CozeEventType = "input_audio_buffer.speech_started"       // 用户开始说话
	CozeInputAudioBufferSpeechStopped        CozeEventType = "input_audio_buffer.speech_stopped"       // 用户结束说话

	// ==================== v1/audio/simult_interpretation 同声传译事件 ====================
	// 客户端请求
	CozeSimultInterpretationUpdate CozeEventType = "simult_interpretation.update" // 更新同声传译配置
	// 服务端响应
	CozeSimultInterpretationCreated            CozeEventType = "simult_interpretation.created"             // 同声传译连接成功
	CozeSimultInterpretationUpdated            CozeEventType = "simult_interpretation.updated"             // 配置更新完成
	CozeSimultInterpretationAudioDelta         CozeEventType = "simult_interpretation.audio.delta"         // 增量语音
	CozeSimultInterpretationTranscriptionDelta CozeEventType = "simult_interpretation.transcription.delta" // 增量转写文本
	CozeSimultInterpretationTranslationDelta   CozeEventType = "simult_interpretation.translation.delta"   // 增量翻译文本
	CozeSimultInterpretationMessageCompleted   CozeEventType = "simult_interpretation.message.completed"   // 消息完成

	// ==================== 其他事件 ====================
	CozeDumpAudio CozeEventType = "dump.audio" // 音频转储
)

// ===================== 设备状态 =====================

// DeviceState 设备状态
type DeviceState int

const (
	DeviceStateIdle       DeviceState = iota // 空闲
	DeviceStateConnecting                    // 连接中
	DeviceStateListening                     // 监听中
	DeviceStateSpeaking                      // 播放中
)

func (s DeviceState) String() string {
	switch s {
	case DeviceStateIdle:
		return "idle"
	case DeviceStateConnecting:
		return "connecting"
	case DeviceStateListening:
		return "listening"
	case DeviceStateSpeaking:
		return "speaking"
	default:
		return "unknown"
	}
}
