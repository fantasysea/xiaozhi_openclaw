package store

import (
	"database/sql"
	"time"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/model"
)

// AuditStore 审计日志存储
type AuditStore struct {
	db *sql.DB
}

// NewAuditStore 创建审计存储
func NewAuditStore(db *sql.DB) *AuditStore {
	return &AuditStore{db: db}
}

// Log 记录审计日志
func (s *AuditStore) Log(userID int64, username, action, target, details, clientIP string) error {
	_, err := s.db.Exec(`
		INSERT INTO audit_logs (user_id, username, action, target, details, client_ip, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, userID, username, action, target, details, clientIP, time.Now())
	return err
}

// List 获取审计日志列表
func (s *AuditStore) List(page, limit int) ([]*model.AuditLog, int64, error) {
	// 获取总数
	var total int64
	err := s.db.QueryRow("SELECT COUNT(*) FROM audit_logs").Scan(&total)
	if err != nil {
		return nil, 0, err
	}

	offset := (page - 1) * limit
	rows, err := s.db.Query(`
		SELECT id, user_id, username, action, target, details, client_ip, created_at
		FROM audit_logs
		ORDER BY created_at DESC
		LIMIT ? OFFSET ?
	`, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var logs []*model.AuditLog
	for rows.Next() {
		log := &model.AuditLog{}
		var target, details, clientIP sql.NullString
		err := rows.Scan(&log.ID, &log.UserID, &log.Username, &log.Action,
			&target, &details, &clientIP, &log.CreatedAt)
		if err != nil {
			return nil, 0, err
		}
		if target.Valid {
			log.Target = target.String
		}
		if details.Valid {
			log.Details = details.String
		}
		if clientIP.Valid {
			log.ClientIP = clientIP.String
		}
		logs = append(logs, log)
	}
	return logs, total, rows.Err()
}
