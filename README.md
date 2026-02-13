# Xiaozhi OpenClaw Server

ESP32 小智语音助手 OpenClaw 服务端 — 将 ESP32 设备作为 [OpenClaw](https://github.com/nicepkg/openclaw) AI 助手的语音通讯渠道。

## 架构

```
ESP32 设备 ←── Opus/WebSocket ──→ Go 服务器 ←── HTTP ──→ OpenClaw 插件
                                   (音频中转)            (STT + AI + TTS)
```

**Go 服务器**负责：
- 管理 ESP32 设备的 WebSocket 连接
- 积累 Opus 音频帧并转发给 OpenClaw
- 接收 OpenClaw 回复的音频文件
- 转换音频格式（Opus 编码参数适配 ESP32）
- 流控发送音频到设备

**OpenClaw 插件**负责：
- 语音识别（STT，使用 OpenClaw 内置的 Whisper/Groq 等）
- AI 对话（通过 OpenClaw Agent，支持 GLM、Claude、GPT 等模型）
- 语音合成（TTS，使用 Edge TTS / OpenAI TTS 等）

## 快速开始

### 前置要求

- Go 1.24+
- [OpenClaw](https://github.com/nicepkg/openclaw) 已安装并配置
- ffmpeg（用于音频格式转换）

### 1. 配置 OpenClaw 插件

```bash
# 将插件路径添加到 OpenClaw 配置
openclaw config set plugins.load.paths '["<项目路径>/openclaw-plugin/xiaozhi-plugin.js"]'
openclaw config set plugins.entries.xiaozhi.enabled true

# 配置 TTS（免费，无需 API Key）
openclaw config set messages.tts.auto '"always"'
openclaw config set messages.tts.provider '"edge"'

# 配置 STT（按需选择）
openclaw config set tools.media.audio.enabled true
```

### 2. 配置 Go 服务器

```bash
cp .env.example .env
# 编辑 .env，填入 OpenClaw Gateway 地址和 Token
```

### 3. 启动

```bash
# 启动 OpenClaw（如果尚未运行）
openclaw up

# 启动 Go 服务器
make run
```

### 4. 连接 ESP32

ESP32 设备通过 WebSocket 连接到 `ws://<服务器地址>:8000`，即可通过语音与 OpenClaw AI 助手对话。

## 配置

环境变量说明见 [.env.example](.env.example)。

## 项目结构

```
├── cmd/server/          # 应用入口
├── internal/
│   ├── server/          # WebSocket 服务器核心
│   ├── openclaw/        # OpenClaw 客户端
│   ├── session/         # 会话管理
│   ├── audio/           # 音频处理
│   ├── protocol/        # 设备协议
│   ├── config/          # 配置管理
│   └── admin/           # 管理后台（可选）
├── pkg/                 # 共享工具
├── openclaw-plugin/     # OpenClaw Channel 插件（TypeScript）
└── deploy/              # 部署配置
```

## 开发

```bash
make build    # 编译
make run      # 运行
make test     # 测试
make lint     # 代码检查
make fmt      # 格式化
```

## 许可证

MIT
