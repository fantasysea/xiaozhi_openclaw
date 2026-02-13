package admin

import (
	"os"
	"time"
)

// Config Admin 系统配置
type Config struct {
	Enabled     bool          `yaml:"enabled"`      // 是否启用管理系统
	Port        int           `yaml:"port"`         // 管理系统端口
	JWTSecret   string        `yaml:"jwt_secret"`   // JWT 签名密钥
	TokenExpire time.Duration `yaml:"token_expire"` // Token 过期时间
	DBPath      string        `yaml:"db_path"`      // SQLite 数据库路径
	UIEnabled   bool          `yaml:"ui_enabled"`   // 是否启用 Web UI
	ExportDir   string        `yaml:"export_dir"`   // 导出文件目录
}

// DefaultConfig 返回默认配置
func DefaultConfig() *Config {
	return &Config{
		Enabled:     false,
		Port:        8001,
		JWTSecret:   "",
		TokenExpire: 24 * time.Hour,
		DBPath:      "./data/admin.db",
		UIEnabled:   true,
		ExportDir:   "./data/export",
	}
}

// LoadConfig 从环境变量加载配置
func LoadConfig() *Config {
	cfg := DefaultConfig()

	if v := os.Getenv("ADMIN_ENABLED"); v == "true" {
		cfg.Enabled = true
	}
	if v := os.Getenv("ADMIN_PORT"); v != "" {
		var port int
		if _, err := parseEnvInt(v, &port); err == nil {
			cfg.Port = port
		}
	}
	if v := os.Getenv("ADMIN_JWT_SECRET"); v != "" {
		cfg.JWTSecret = v
	}
	if v := os.Getenv("ADMIN_TOKEN_EXPIRE"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			cfg.TokenExpire = d
		}
	}
	if v := os.Getenv("ADMIN_DB_PATH"); v != "" {
		cfg.DBPath = v
	}
	if v := os.Getenv("ADMIN_UI_ENABLED"); v == "false" {
		cfg.UIEnabled = false
	}
	if v := os.Getenv("ADMIN_EXPORT_DIR"); v != "" {
		cfg.ExportDir = v
	}

	return cfg
}

func parseEnvInt(s string, out *int) (int, error) {
	var v int
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, nil
		}
		v = v*10 + int(c-'0')
	}
	*out = v
	return v, nil
}
