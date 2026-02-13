package store

import (
	"database/sql"
	"os"
	"path/filepath"

	_ "github.com/mattn/go-sqlite3"
	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"
)

// Store SQLite 存储
type Store struct {
	db     *sql.DB
	logger *zap.Logger
}

// New 创建存储实例
func New(dbPath string, logger *zap.Logger) (*Store, error) {
	// 确保目录存在
	dir := filepath.Dir(dbPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}

	db, err := sql.Open("sqlite3", dbPath+"?_journal_mode=WAL&_busy_timeout=5000")
	if err != nil {
		return nil, err
	}

	// 设置连接池
	db.SetMaxOpenConns(1) // SQLite 单写
	db.SetMaxIdleConns(1)

	s := &Store{db: db, logger: logger}

	// 初始化表结构
	if err := s.initSchema(); err != nil {
		db.Close()
		return nil, err
	}

	return s, nil
}

// Close 关闭数据库连接
func (s *Store) Close() error {
	return s.db.Close()
}

// DB 获取数据库连接（供子存储使用）
func (s *Store) DB() *sql.DB {
	return s.db
}

// initSchema 初始化表结构
func (s *Store) initSchema() error {
	schema := `
	-- 用户表
	CREATE TABLE IF NOT EXISTS users (
		id            INTEGER PRIMARY KEY AUTOINCREMENT,
		username      TEXT UNIQUE NOT NULL,
		password_hash TEXT NOT NULL,
		role          TEXT NOT NULL DEFAULT 'viewer',
		is_active     INTEGER DEFAULT 1,
		created_at    DATETIME DEFAULT CURRENT_TIMESTAMP,
		updated_at    DATETIME DEFAULT CURRENT_TIMESTAMP,
		last_login_at DATETIME
	);

	-- 小时级统计表
	CREATE TABLE IF NOT EXISTS stats_hourly (
		id              INTEGER PRIMARY KEY AUTOINCREMENT,
		hour            DATETIME NOT NULL UNIQUE,
		connections     INTEGER DEFAULT 0,
		disconnections  INTEGER DEFAULT 0,
		chats           INTEGER DEFAULT 0,
		unique_devices  INTEGER DEFAULT 0,
		created_at      DATETIME DEFAULT CURRENT_TIMESTAMP
	);

	-- 日级统计表
	CREATE TABLE IF NOT EXISTS stats_daily (
		id              INTEGER PRIMARY KEY AUTOINCREMENT,
		date            DATE NOT NULL UNIQUE,
		connections     INTEGER DEFAULT 0,
		disconnections  INTEGER DEFAULT 0,
		chats           INTEGER DEFAULT 0,
		chat_started    INTEGER DEFAULT 0,
		chat_failed     INTEGER DEFAULT 0,
		unique_devices  INTEGER DEFAULT 0,
		peak_concurrent INTEGER DEFAULT 0,
		created_at      DATETIME DEFAULT CURRENT_TIMESTAMP
	);

	-- 今日设备去重表
	CREATE TABLE IF NOT EXISTS stats_today_devices (
		id        INTEGER PRIMARY KEY AUTOINCREMENT,
		date      DATE NOT NULL,
		device_id TEXT NOT NULL,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		UNIQUE(date, device_id)
	);

	-- 统计状态表（用于存储服务重启时需要恢复的状态）
	CREATE TABLE IF NOT EXISTS stats_state (
		key       TEXT PRIMARY KEY,
		value     TEXT NOT NULL,
		updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
	);

	-- 设备表
	CREATE TABLE IF NOT EXISTS devices (
		device_id        TEXT PRIMARY KEY,
		is_online        INTEGER DEFAULT 0,
		connection_count INTEGER DEFAULT 0,
		chat_count       INTEGER DEFAULT 0,
		failed_chats     INTEGER DEFAULT 0,
		total_duration   INTEGER DEFAULT 0,
		last_seen_at     DATETIME,
		last_chat_at     DATETIME,
		created_at       DATETIME DEFAULT CURRENT_TIMESTAMP,
		updated_at       DATETIME DEFAULT CURRENT_TIMESTAMP
	);

	-- 审计日志表
	CREATE TABLE IF NOT EXISTS audit_logs (
		id          INTEGER PRIMARY KEY AUTOINCREMENT,
		user_id     INTEGER,
		username    TEXT NOT NULL,
		action      TEXT NOT NULL,
		target      TEXT,
		details     TEXT,
		client_ip   TEXT,
		created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
	);

	-- 索引
	CREATE INDEX IF NOT EXISTS idx_stats_hourly_hour ON stats_hourly(hour);
	CREATE INDEX IF NOT EXISTS idx_stats_daily_date ON stats_daily(date);
	CREATE INDEX IF NOT EXISTS idx_stats_today_devices_date ON stats_today_devices(date);
	CREATE INDEX IF NOT EXISTS idx_audit_logs_created ON audit_logs(created_at);
	CREATE INDEX IF NOT EXISTS idx_audit_logs_user ON audit_logs(user_id);
	CREATE INDEX IF NOT EXISTS idx_devices_last_seen ON devices(last_seen_at);
	CREATE INDEX IF NOT EXISTS idx_devices_is_online ON devices(is_online);
	`

	if _, err := s.db.Exec(schema); err != nil {
		return err
	}

	// 数据库迁移（为已存在的数据库添加新字段）
	if err := s.migrate(); err != nil {
		return err
	}

	// 创建默认管理员账户
	return s.createDefaultAdmin()
}

// migrate 数据库迁移
func (s *Store) migrate() error {
	// 添加新列到 stats_daily 表（如果不存在）
	migrations := []string{
		"ALTER TABLE stats_daily ADD COLUMN chat_started INTEGER DEFAULT 0",
		"ALTER TABLE stats_daily ADD COLUMN chat_failed INTEGER DEFAULT 0",
	}

	for _, migration := range migrations {
		// SQLite 不支持 IF NOT EXISTS for ALTER TABLE，所以忽略错误
		s.db.Exec(migration)
	}

	return nil
}

// createDefaultAdmin 创建默认管理员账户
func (s *Store) createDefaultAdmin() error {
	// 检查是否已存在
	var count int
	err := s.db.QueryRow("SELECT COUNT(*) FROM users WHERE username = ?", "admin").Scan(&count)
	if err != nil {
		return err
	}
	if count > 0 {
		return nil
	}

	// 创建默认密码 hash
	hash, err := bcrypt.GenerateFromPassword([]byte("admin123"), bcrypt.DefaultCost)
	if err != nil {
		return err
	}

	_, err = s.db.Exec(
		"INSERT INTO users (username, password_hash, role) VALUES (?, ?, ?)",
		"admin", string(hash), "admin",
	)
	if err != nil {
		return err
	}

	if s.logger != nil {
		s.logger.Info("created default admin user (admin/admin123)")
	}
	return nil
}
