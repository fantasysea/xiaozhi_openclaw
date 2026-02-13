package config

import (
	"os"
	"strconv"
	"time"
)

// Config 服务配置
type Config struct {
	Server   ServerConfig   `yaml:"server"`
	OpenClaw OpenClawConfig `yaml:"openclaw"`
	Redis    RedisConfig    `yaml:"redis"`
	Log      LogConfig      `yaml:"log"`
	Admin    AdminConfig    `yaml:"admin"`
}

// ServerConfig WebSocket 服务器配置
type ServerConfig struct {
	Host             string        `yaml:"host"`
	Port             int           `yaml:"port"`
	PublicHost       string        `yaml:"public_host"`
	ReadBufferSize   int           `yaml:"read_buffer_size"`
	WriteBufferSize  int           `yaml:"write_buffer_size"`
	MaxConnections   int           `yaml:"max_connections"`
	PingInterval     time.Duration `yaml:"ping_interval"`
	PongWait         time.Duration `yaml:"pong_wait"`
	WriteWait        time.Duration `yaml:"write_wait"`
	HandshakeTimeout time.Duration `yaml:"handshake_timeout"`
	// 连接数告警阈值（例如 0.8 表示 80%）
	ConnectionAlertThreshold float64 `yaml:"connection_alert_threshold"`
	// 会话不活跃超时
	SessionInactiveTimeout time.Duration `yaml:"session_inactive_timeout"`
	// 后台清理任务间隔
	CleanupInterval time.Duration `yaml:"cleanup_interval"`
}

// OpenClawConfig OpenClaw 集成配置
type OpenClawConfig struct {
	GatewayURL   string `yaml:"gateway_url"`   // Gateway 地址，如 http://127.0.0.1:18789
	GatewayToken string `yaml:"gateway_token"` // Gateway 认证 Token

	STT STTConfig `yaml:"stt"` // 语音识别
	TTS TTSConfig `yaml:"tts"` // 语音合成
}

// STTConfig 语音识别配置（OpenAI Whisper 兼容 API）
type STTConfig struct {
	URL    string `yaml:"url"`     // API 地址
	APIKey string `yaml:"api_key"` // API Key
	Model  string `yaml:"model"`   // 模型名
}

// TTSConfig 语音合成配置
type TTSConfig struct {
	Provider string `yaml:"provider"` // "edge" 或 "openai"
	Voice    string `yaml:"voice"`    // 音色
	URL      string `yaml:"url"`      // API 地址（provider=openai）
	APIKey   string `yaml:"api_key"`  // API Key（provider=openai）
	Model    string `yaml:"model"`    // 模型名（provider=openai）
}

// RedisConfig Redis 配置（可选，用于分布式部署）
type RedisConfig struct {
	Enabled bool   `yaml:"enabled"`
	Addr    string `yaml:"addr"`
	Password string `yaml:"password"`
	DB       int    `yaml:"db"`
}

// LogConfig 日志配置
type LogConfig struct {
	Level        string `yaml:"level"`
	Format       string `yaml:"format"`
	OutputPath   string `yaml:"output_path"`
	AlsoToStdout bool   `yaml:"also_to_stdout"`
}

// AdminConfig 管理系统配置
type AdminConfig struct {
	Enabled     bool          `yaml:"enabled"`
	Port        int           `yaml:"port"`
	JWTSecret   string        `yaml:"jwt_secret"`
	TokenExpire time.Duration `yaml:"token_expire"`
	DBPath      string        `yaml:"db_path"`
	UIEnabled   bool          `yaml:"ui_enabled"`
}

// Load 从环境变量加载配置
func Load() *Config {
	return &Config{
		Server: ServerConfig{
			Host:                     getEnvStr("SERVER_HOST", "0.0.0.0"),
			Port:                     getEnvInt("SERVER_PORT", 8000),
			PublicHost:               getEnvStr("SERVER_PUBLIC_HOST", ""),
			ReadBufferSize:           getEnvInt("SERVER_READ_BUFFER_SIZE", 4096),
			WriteBufferSize:          getEnvInt("SERVER_WRITE_BUFFER_SIZE", 4096),
			MaxConnections:           getEnvInt("SERVER_MAX_CONNECTIONS", 10000),
			PingInterval:             getEnvDuration("SERVER_PING_INTERVAL", 30*time.Second),
			PongWait:                 getEnvDuration("SERVER_PONG_WAIT", 60*time.Second),
			WriteWait:                getEnvDuration("SERVER_WRITE_WAIT", 10*time.Second),
			HandshakeTimeout:         getEnvDuration("SERVER_HANDSHAKE_TIMEOUT", 10*time.Second),
			ConnectionAlertThreshold: getEnvFloat("SERVER_CONNECTION_ALERT_THRESHOLD", 0.8),
			SessionInactiveTimeout:   getEnvDuration("SERVER_SESSION_INACTIVE_TIMEOUT", 2*time.Minute),
			CleanupInterval:          getEnvDuration("SERVER_CLEANUP_INTERVAL", 30*time.Second),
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
		Redis: RedisConfig{
			Enabled:  getEnvBool("REDIS_ENABLED", false),
			Addr:     getEnvStr("REDIS_ADDR", "localhost:6379"),
			Password: getEnvStr("REDIS_PASSWORD", ""),
			DB:       getEnvInt("REDIS_DB", 0),
		},
		Log: LogConfig{
			Level:        getEnvStr("LOG_LEVEL", "info"),
			Format:       getEnvStr("LOG_FORMAT", "json"),
			OutputPath:   getEnvStr("LOG_OUTPUT_PATH", "stdout"),
			AlsoToStdout: getEnvBool("LOG_ALSO_TO_STDOUT", true),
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
		if d, err := time.ParseDuration(val); err == nil {
			return d
		}
		if seconds, err := strconv.ParseInt(val, 10, 64); err == nil && seconds > 0 {
			return time.Duration(seconds) * time.Second
		}
	}
	return defaultVal
}
