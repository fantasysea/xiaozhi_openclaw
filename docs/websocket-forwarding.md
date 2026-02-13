# WebSocket 转发核心逻辑说明

本文档描述设备端 WebSocket 与 Coze WebSocket 之间的核心转发链路、状态管理与异常处理。重点代码位于 `internal/server/server.go`、`internal/session/session.go`、`internal/coze/client.go`、`internal/mcp/bridge.go`、`internal/protocol/types.go`、`internal/audio/converter.go`。

## 1. 总体架构与数据流
- 设备端通过 WebSocket 连接服务端（`/` 或 `/xiaozhi/v1/`）。
- 服务端为每个设备创建 `Session`，并为该会话建立一个 Coze WebSocket 客户端连接。
- 设备 → 服务端：音频（二进制）和控制消息（JSON）。
- 服务端 → Coze：音频事件、对话事件、工具调用结果。
- Coze → 服务端：STT、TTS、LLM 文本、工具调用请求、音频流。
- 服务端 → 设备：STT/LLM/TTS/系统状态等 JSON，音频流（二进制）。

## 2. 连接与会话生命周期
1) 入口：`Server.Start()` 注册 WebSocket 路由，`handleWebSocket()` 处理升级请求。
2) 连接限制：`IPRateLimiter` + `ConnectionMonitor` 限流与总连接数控制。
3) 会话创建：`session.NewSession()` 分配 `session_id`，绑定设备连接。
4) 单设备唯一连接：同一 `device_id` 再次连接会踢掉旧会话。
5) 会话结束：关闭设备 WS、关闭 Coze WS、上报聊天日志、移除 Session。

## 3. 设备协议握手与控制消息
### 3.1 Hello 协议（建立会话能力）
- 设备发送：`{"type":"hello","version":2|3,...}`
- 服务端行为：
  - 记录 `ProtocolVersion`、`Features`（如 `mcp`）和 `AudioParams`。
  - 建立或复用 Coze 连接（`cozeClient.Connect()`）。
  - 若设备支持 MCP，创建 `mcp.Bridge`。
  - 返回 `server hello`，告知输出音频格式（默认 Opus、60ms 帧）。

### 3.2 Listen/Abort/Mic
- `listen.start`：进入监听状态。
- `listen.stop`：触发 `cozeClient.CompleteAudio()`，表示语音输入结束。
- `abort`：
  - 立即静音剩余音频包（`sess.MuteAudio()`）。
  - 调用 `cozeClient.CancelChat()` 打断 AI 输出。
  - 发送 `tts.stop` 通知设备停止播放。
- `mic`：设备主动开关麦克风，仅记录日志。
- `mic_stop`：设备确认停止发送音频，用于解除等待确认状态。

## 4. 音频转发与协议解析
### 4.1 设备 → 服务端 → Coze
- 二进制音频按协议版本解析：
  - V1：裸音频负载。
  - V2：`audio.ParseBinaryV2()` 提取 payload。
  - V3：`audio.ParseBinaryV3()` 提取 payload。
- `cozeClient.SendAudio()` 将 payload 以 `input_audio_buffer.append` 发送给 Coze。
- 断线时自动重连：`sess.ShouldAttemptCozeReconnect()` 5 秒节流。

### 4.2 Coze → 服务端 → 设备
- Coze 音频增量事件 `conversation.audio.delta`：
  - `sess.SendAudioWithFlowControl()` 进入音频发送队列。
  - 通过 `audioSendLoop()` 按帧节流，避免设备端缓冲溢出。
- Coze 文本/状态事件：
  - STT：`stt` 消息。
  - LLM：`llm` 消息（文本增量）。
  - TTS：`tts.start` / `tts.sentence_start` / `tts.stop`。

## 5. Coze 回调与状态机
核心回调在 `setupCozeCallbacks()` 中配置：
- `chat.created`：标记 Coze 已连接，启动空闲计时器，发送 `coze_status=connected`。
- `conversation.chat.created`：记录 conversation/chat id（用于 MCP）。
- `input_audio_buffer.speech_started`：
  - 用户讲话时自动打断 AI（`cozeClient.Interrupt()`）。
  - 取消空闲计时器、清除 mic_stop 等待状态。
- `input_audio_buffer.speech_stopped`：
  - 启动/重置麦克风自动关闭定时器（mic auto-stop）。
  - 开始 TTS 播放状态。
- `conversation.chat.completed`：等待音频队列排空后发送 `tts.stop`。
- `conversation.chat.failed`：发送 `tts.stop`，统计失败。

## 6. 空闲断开与 mic_stop 确认机制
- Coze 空闲超时：`sess.SetIdleTimer()` 触发 `onIdleTimeout`。
- 两种策略：
  1) `disconnect_with_device=true`：同时断开设备连接。
  2) `disconnect_with_device=false`：仅断开 Coze，并发送 `mic stop` 给设备，进入等待确认状态。
- 等待确认期间：
  - 设备音频会被丢弃，避免错误触发重连。
  - 超时后自动恢复正常逻辑（`CheckMicStopConfirmTimeout`）。

## 7. MCP 工具调用转发（可选）
当设备在 `hello` 中声明 `mcp=true` 时：
- Coze `requires_action` → 转换为 MCP `tools/call` 请求发送到设备。
- 设备回复 MCP JSON-RPC → 解析并回传 `conversation.chat.submit_tool_outputs` 给 Coze。
- 该桥接逻辑位于 `internal/mcp/bridge.go`。

## 8. 心跳与超时
- 设备端：`sendLoop()` 定时发送 Ping，读操作设置 `PongWait` 超时。
- Coze 端：写入使用 `sendChan` + `writeMu`，避免并发写。
- 超时或连接错误会触发会话清理和统计事件上报。

## 9. 配置关键项（环境变量）
- `SERVER_PING_INTERVAL` / `SERVER_PONG_WAIT`：设备心跳与读超时。
- `COZE_*`：Coze 连接、音频与会话行为（`COZE_IDLE_TIMEOUT`、`COZE_INPUT_SAMPLE_RATE` 等）。
- `ADMIN_*`：管理系统事件与统计（连接/断开、Coze 连接状态）。

## 10. 常用消息示例
### 设备 Hello
```json
{"type":"hello","version":3,"features":{"mcp":true},"audio_params":{"format":"opus","sample_rate":16000,"channels":1,"frame_duration":60}}
```

### 服务器 Hello
```json
{"type":"hello","session_id":"...","transport":"websocket","audio_params":{"format":"opus","sample_rate":24000,"channels":1,"frame_duration":60}}
```

### Listen Stop
```json
{"type":"listen","state":"stop"}
```

### 服务端通知 Coze 状态
```json
{"type":"coze_status","session_id":"...","coze_status":"disconnected","reason":"idle_timeout"}
```

## 11. 关键扩展点
- 设备音频协议版本拓展：`internal/audio/converter.go`。
- Coze 事件映射：`internal/protocol/types.go`。
- 设备端协议扩展：`internal/protocol/types.go` 与 `internal/protocol/converter.go`。
- 对话日志上报与统计：`internal/service/chat_reporter.go` 与 admin 事件总线。
