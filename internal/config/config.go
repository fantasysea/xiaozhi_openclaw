package config

import (
	"os"
	"strconv"
	"time"
)

// Config 服务配置
type Config struct {
	// LLM 后端提供商: "coze" 或 "openclaw"
	Provider string `yaml:"provider"`

	Server     ServerConfig     `yaml:"server"`
	Coze       CozeConfig       `yaml:"coze"`
	OpenClaw   OpenClawConfig   `yaml:"openclaw"`
	Redis      RedisConfig      `yaml:"redis"`
	Log        LogConfig        `yaml:"log"`
	ChatReport ChatReportConfig `yaml:"chat_report"`
	Prompt     PromptConfig     `yaml:"prompt"`
	Admin      AdminConfig      `yaml:"admin"`
}

// OpenClawConfig OpenClaw 集成配置
type OpenClawConfig struct {
	GatewayURL   string `yaml:"gateway_url"`   // Gateway HTTP 地址，如 http://127.0.0.1:18789
	GatewayToken string `yaml:"gateway_token"` // Gateway 认证 Token

	// STT 语音识别配置（OpenAI Whisper 兼容 API）
	STT STTConfig `yaml:"stt"`

	// TTS 语音合成配置
	TTS TTSConfig `yaml:"tts"`
}

// STTConfig 语音识别配置
type STTConfig struct {
	URL    string `yaml:"url"`     // API 地址，如 https://api.groq.com/openai/v1/audio/transcriptions
	APIKey string `yaml:"api_key"` // API Key（Groq 免费 Key）
	Model  string `yaml:"model"`   // 模型名，如 whisper-large-v3-turbo
}

// TTSConfig 语音合成配置
type TTSConfig struct {
	Provider string `yaml:"provider"` // "edge"（免费）或 "openai"
	Voice    string `yaml:"voice"`    // 音色，如 zh-CN-XiaoxiaoNeural
	URL      string `yaml:"url"`      // OpenAI TTS API 地址（provider=openai 时使用）
	APIKey   string `yaml:"api_key"`  // API Key（provider=openai 时使用）
	Model    string `yaml:"model"`    // 模型名（provider=openai 时使用）
}

// AdminConfig 管理系统配置
type AdminConfig struct {
	Enabled     bool          `yaml:"enabled"`      // 是否启用管理系统
	Port        int           `yaml:"port"`         // 管理系统端口
	JWTSecret   string        `yaml:"jwt_secret"`   // JWT 签名密钥
	TokenExpire time.Duration `yaml:"token_expire"` // Token 过期时间
	DBPath      string        `yaml:"db_path"`      // SQLite 数据库路径
	UIEnabled   bool          `yaml:"ui_enabled"`   // 是否启用 Web UI
}

// ServerConfig WebSocket服务器配置
type ServerConfig struct {
	Host             string        `yaml:"host"`
	Port             int           `yaml:"port"`
	PublicHost       string        `yaml:"public_host"`    // 对外暴露的地址（域名或公网IP），用于OTA等返回给客户端
	ReminderToken    string        `yaml:"reminder_token"` // 定时提醒触发接口的鉴权token
	ReadBufferSize   int           `yaml:"read_buffer_size"`
	WriteBufferSize  int           `yaml:"write_buffer_size"`
	MaxConnections   int           `yaml:"max_connections"`
	PingInterval     time.Duration `yaml:"ping_interval"`
	PongWait         time.Duration `yaml:"pong_wait"`
	WriteWait        time.Duration `yaml:"write_wait"`
	HandshakeTimeout time.Duration `yaml:"handshake_timeout"`
	// 用户停止说话后一段时间自动关闭麦克风（发送 mic stop），0 表示不启用
	MicAutoStopTimeout time.Duration `yaml:"mic_auto_stop_timeout"`
	// 连接数告警阈值（例如 0.8 表示 80%）
	ConnectionAlertThreshold float64 `yaml:"connection_alert_threshold"`
	// 会话不活跃超时（清理僵尸会话），建议 >= PongWait
	SessionInactiveTimeout time.Duration `yaml:"session_inactive_timeout"`
	// 后台清理任务间隔（清理僵尸会话 + 处理待执行 SaveMemory）
	CleanupInterval time.Duration `yaml:"cleanup_interval"`
}

// CozeConfig Coze API配置
type CozeConfig struct {
	BaseURL    string `yaml:"base_url"`
	APIToken   string `yaml:"api_token"`
	BotID      string `yaml:"bot_id"`
	VoiceID    string `yaml:"voice_id"`
	WorkflowID string `yaml:"workflow_id"`
	// 音频配置
	InputAudioFormat string `yaml:"input_audio_format"` // pcm, opus
	InputSampleRate  int    `yaml:"input_sample_rate"`  // 16000, 24000, 48000
	OutputAudioCodec string `yaml:"output_audio_codec"` // pcm, opus
	OutputSampleRate int    `yaml:"output_sample_rate"` // 24000
	// 对话配置
	TurnDetectionType string `yaml:"turn_detection_type"` // server_vad, client_interrupt
	NeedPlayPrologue  bool   `yaml:"need_play_prologue"`
	// Coze 连接空闲超时（用户连上后一直没说话，超时后断开 Coze 连接，省钱）
	// 0 表示不启用
	IdleTimeout time.Duration `yaml:"idle_timeout"`

	// Coze 断开策略配置
	// DisconnectWithDevice: 断开 Coze 时是否同时断开设备连接
	// - true: 断开 Coze 时同时断开设备连接（适用于不支持 mic_stop 确认的设备）
	// - false: 保持设备连接，使用 mic_stop 确认机制（默认）
	DisconnectWithDevice bool `yaml:"disconnect_with_device"`

	// MicStopConfirmTimeout: 等待设备 mic_stop 确认的超时时间
	// 超时后恢复允许重连，0 表示永远等待
	MicStopConfirmTimeout time.Duration `yaml:"mic_stop_confirm_timeout"`

	// EnableSTTCallback: 是否启用 STT 回调（语音识别结果回调到设备）
	// false: 不发送 STT 消息到设备
	// true: 发送 STT 消息到设备（默认）
	EnableSTTCallback bool `yaml:"enable_stt_callback"`
}

// RedisConfig Redis配置（用于分布式部署）
type RedisConfig struct {
	Enabled  bool   `yaml:"enabled"`
	Addr     string `yaml:"addr"`
	Password string `yaml:"password"`
	DB       int    `yaml:"db"`
	// 会话复用配置（用于设备意外断开后重连复用 conversation_id）
	SessionReuseEnabled bool          `yaml:"session_reuse_enabled"` // 是否启用会话复用
	SessionReuseTTL     time.Duration `yaml:"session_reuse_ttl"`     // 会话状态在 Redis 中的过期时间
	ReconnectWindow     time.Duration `yaml:"reconnect_window"`      // 重连窗口时间（在此时间内重连可复用会话）
}

// LogConfig 日志配置
type LogConfig struct {
	Level        string `yaml:"level"`          // debug, info, warn, error
	Format       string `yaml:"format"`         // json, console
	OutputPath   string `yaml:"output_path"`    // stdout, file path
	AlsoToStdout bool   `yaml:"also_to_stdout"` // 写文件时同时输出到控制台
}

// ChatReportConfig 聊天日志上报配置
type ChatReportConfig struct {
	Enabled        bool          `yaml:"enabled"`          // 是否启用聊天日志上报
	BaseURL        string        `yaml:"base_url"`         // 上报接口基础URL，例如 http://localhost:8081
	Path           string        `yaml:"path"`             // 上报接口路径，默认 /xiaozhi/agent/chat-history/report
	SaveMemoryPath string        `yaml:"save_memory_path"` // 会话结束接口路径，默认 /xiaozhi/agent/saveMemory/
	Timeout        time.Duration `yaml:"timeout"`          // 请求超时时间
}

// PromptConfig 动态提示词配置
type PromptConfig struct {
	BaseURL string        `yaml:"base_url"` // 提示词接口基础URL，例如 http://localhost:8081
	Path    string        `yaml:"path"`     // 提示词接口路径，默认 /xiaozhi/agent/prompt/companion
	Token   string        `yaml:"token"`    // 直连接口token
	Timeout time.Duration `yaml:"timeout"`  // 请求超时时间
}

// Load 从环境变量加载配置
func Load() *Config {
	cfg := &Config{
		Provider: getEnvStr("LLM_PROVIDER", "openclaw"), // 默认使用 OpenClaw
		Server: ServerConfig{
			Host:                     getEnvStr("SERVER_HOST", "0.0.0.0"),
			Port:                     getEnvInt("SERVER_PORT", 8000),
			PublicHost:               getEnvStr("SERVER_PUBLIC_HOST", ""),
			ReminderToken:            getEnvStr("REMINDER_API_TOKEN", ""),
			ReadBufferSize:           getEnvInt("SERVER_READ_BUFFER_SIZE", 4096),
			WriteBufferSize:          getEnvInt("SERVER_WRITE_BUFFER_SIZE", 4096),
			MaxConnections:           getEnvInt("SERVER_MAX_CONNECTIONS", 10000),
			PingInterval:             getEnvDuration("SERVER_PING_INTERVAL", 30*time.Second),
			PongWait:                 getEnvDuration("SERVER_PONG_WAIT", 60*time.Second),
			WriteWait:                getEnvDuration("SERVER_WRITE_WAIT", 10*time.Second),
			HandshakeTimeout:         getEnvDuration("SERVER_HANDSHAKE_TIMEOUT", 10*time.Second),
			MicAutoStopTimeout:       getEnvDuration("SERVER_MIC_AUTO_STOP_TIMEOUT", 120*time.Second),
			ConnectionAlertThreshold: getEnvFloat("SERVER_CONNECTION_ALERT_THRESHOLD", 0.8),
			SessionInactiveTimeout:   getEnvDuration("SERVER_SESSION_INACTIVE_TIMEOUT", 2*time.Minute),
			CleanupInterval:          getEnvDuration("SERVER_CLEANUP_INTERVAL", 30*time.Second),
		},
		Coze: CozeConfig{
			BaseURL:               getEnvStr("COZE_BASE_URL", "https://api.coze.cn"),
			APIToken:              getEnvStr("COZE_API_TOKEN", ""),
			BotID:                 getEnvStr("COZE_BOT_ID", ""),
			VoiceID:               getEnvStr("COZE_VOICE_ID", ""),
			WorkflowID:            getEnvStr("COZE_WORKFLOW_ID", ""),
			InputAudioFormat:      getEnvStr("COZE_INPUT_AUDIO_FORMAT", "pcm"),
			InputSampleRate:       getEnvInt("COZE_INPUT_SAMPLE_RATE", 16000),
			OutputAudioCodec:      getEnvStr("COZE_OUTPUT_AUDIO_CODEC", "opus"),
			OutputSampleRate:      getEnvInt("COZE_OUTPUT_SAMPLE_RATE", 24000),
			TurnDetectionType:     getEnvStr("COZE_TURN_DETECTION_TYPE", "server_vad"),
			NeedPlayPrologue:      getEnvBool("COZE_NEED_PLAY_PROLOGUE", false),
			IdleTimeout:           getEnvDuration("COZE_IDLE_TIMEOUT", 120*time.Second),           // 默认100s
			DisconnectWithDevice:  getEnvBool("COZE_DISCONNECT_WITH_DEVICE", false),               // 默认不断开设备
			MicStopConfirmTimeout: getEnvDuration("COZE_MIC_STOP_CONFIRM_TIMEOUT", 3*time.Second), // 默认3s超时
			EnableSTTCallback:     getEnvBool("COZE_ENABLE_STT_CALLBACK", true),                   // 默认启用STT回调
		},
		Redis: RedisConfig{
			Enabled:             getEnvBool("REDIS_ENABLED", false),
			Addr:                getEnvStr("REDIS_ADDR", "localhost:6379"),
			Password:            getEnvStr("REDIS_PASSWORD", ""),
			DB:                  getEnvInt("REDIS_DB", 0),
			SessionReuseEnabled: getEnvBool("REDIS_SESSION_REUSE_ENABLED", true),         // 默认启用会话复用
			SessionReuseTTL:     getEnvDuration("REDIS_SESSION_REUSE_TTL", 24*time.Hour), // 默认24小时（保存会话状态）
			ReconnectWindow:     getEnvDuration("REDIS_RECONNECT_WINDOW", 2*time.Minute), // 默认2分钟重连窗口
		},
		Log: LogConfig{
			Level:        getEnvStr("LOG_LEVEL", "info"),
			Format:       getEnvStr("LOG_FORMAT", "json"),
			OutputPath:   getEnvStr("LOG_OUTPUT_PATH", "stdout"),
			AlsoToStdout: getEnvBool("LOG_ALSO_TO_STDOUT", true), // 开发环境默认开启
		},
		ChatReport: ChatReportConfig{
			Enabled:        getEnvBool("CHAT_REPORT_ENABLED", false),
			BaseURL:        getEnvStr("CHAT_REPORT_BASE_URL", ""),
			Path:           getEnvStr("CHAT_REPORT_PATH", "/xiaozhi/agent/chat-history/report"),
			SaveMemoryPath: getEnvStr("CHAT_REPORT_SAVE_MEMORY_PATH", "/xiaozhi/agent/saveMemory/"),
			Timeout:        getEnvDuration("CHAT_REPORT_TIMEOUT", 5*time.Second),
		},
		Prompt: PromptConfig{
			BaseURL: resolvePromptBaseURL(),
			Path:    getEnvStr("PROMPT_PATH", "/xiaozhi/agent/prompt/companion"),
			Token:   resolvePromptToken(),
			Timeout: getEnvDuration("PROMPT_TIMEOUT", 5*time.Second),
		},
		OpenClaw: OpenClawConfig{
			GatewayURL:   getEnvStr("OPENCLAW_GATEWAY_URL", "http://127.0.0.1:18789"),
			GatewayToken: getEnvStr("OPENCLAW_GATEWAY_TOKEN", ""),
			STT: STTConfig{
				URL:    getEnvStr("OPENCLAW_STT_URL", "https://api.groq.com/openai/v1/audio/transcriptions"),
				APIKey: getEnvStr("OPENCLAW_STT_API_KEY", ""),
				Model:  getEnvStr("OPENCLAW_STT_MODEL", "whisper-large-v3-turbo"),
			},
			TTS: TTSConfig{
				Provider: getEnvStr("OPENCLAW_TTS_PROVIDER", "edge"),
				Voice:    getEnvStr("OPENCLAW_TTS_VOICE", "zh-CN-XiaoxiaoNeural"),
				URL:      getEnvStr("OPENCLAW_TTS_URL", ""),
				APIKey:   getEnvStr("OPENCLAW_TTS_API_KEY", ""),
				Model:    getEnvStr("OPENCLAW_TTS_MODEL", "tts-1"),
			},
		},
		Admin: AdminConfig{
			Enabled:     getEnvBool("ADMIN_ENABLED", false),
			Port:        getEnvInt("ADMIN_PORT", 8001),
			JWTSecret:   getEnvStr("ADMIN_JWT_SECRET", ""),
			TokenExpire: getEnvDuration("ADMIN_TOKEN_EXPIRE", 24*time.Hour),
			DBPath:      getEnvStr("ADMIN_DB_PATH", "./data/admin.db"),
			UIEnabled:   getEnvBool("ADMIN_UI_ENABLED", true),
		},
	}
	return cfg
}

func resolvePromptBaseURL() string {
	baseURL := getEnvStr("PROMPT_BASE_URL", "")
	if baseURL == "" {
		baseURL = getEnvStr("CHAT_REPORT_BASE_URL", "")
	}
	return baseURL
}

func resolvePromptToken() string {
	token := getEnvStr("PROMPT_API_TOKEN", "")
	if token == "" {
		token = getEnvStr("REMINDER_API_TOKEN", "")
	}
	return token
}

func getEnvStr(key, defaultVal string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return defaultVal
}

func getEnvInt(key string, defaultVal int) int {
	if val := os.Getenv(key); val != "" {
		if i, err := strconv.Atoi(val); err == nil {
			return i
		}
	}
	return defaultVal
}

func getEnvBool(key string, defaultVal bool) bool {
	if val := os.Getenv(key); val != "" {
		if b, err := strconv.ParseBool(val); err == nil {
			return b
		}
	}
	return defaultVal
}

func getEnvFloat(key string, defaultVal float64) float64 {
	if val := os.Getenv(key); val != "" {
		if f, err := strconv.ParseFloat(val, 64); err == nil {
			return f
		}
	}
	return defaultVal
}

func getEnvDuration(key string, defaultVal time.Duration) time.Duration {
	if val := os.Getenv(key); val != "" {
		// 先尝试标准 Duration 格式 (如 "100s", "1m30s")
		if d, err := time.ParseDuration(val); err == nil {
			return d
		}
		// 如果是纯数字，当作秒处理（兼容配置 100 表示 100s）
		if seconds, err := strconv.ParseInt(val, 10, 64); err == nil && seconds > 0 {
			return time.Duration(seconds) * time.Second
		}
	}
	return defaultVal
}
