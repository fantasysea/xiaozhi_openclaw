package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/model"
)

// AlertStore 告警存储
type AlertStore struct {
	db *sql.DB
}

// NewAlertStore 创建告警存储
func NewAlertStore(db *sql.DB) *AlertStore {
	return &AlertStore{db: db}
}

// Create 创建告警
func (s *AlertStore) Create(alert *model.Alert) error {
	var dataJSON []byte
	if alert.Data != nil {
		var err error
		dataJSON, err = json.Marshal(alert.Data)
		if err != nil {
			return fmt.Errorf("failed to marshal alert data: %w", err)
		}
	}

	result, err := s.db.Exec(`
		INSERT INTO alerts (type, title, description, status, severity, target, data, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
	`, alert.Type, alert.Title, alert.Description, alert.Status, alert.Severity, alert.Target, dataJSON, alert.CreatedAt)

	if err != nil {
		return fmt.Errorf("failed to insert alert: %w", err)
	}

	id, err := result.LastInsertId()
	if err != nil {
		return fmt.Errorf("failed to get last insert id: %w", err)
	}

	alert.ID = id

	return nil
}

// GetByID 根据ID获取告警
func (s *AlertStore) GetByID(id int64) (*model.Alert, error) {
	row := s.db.QueryRow(`
		SELECT id, type, title, description, status, severity, target, data, created_at, resolved_at
		FROM alerts WHERE id = ?
	`, id)

	var alert model.Alert
	var dataJSON []byte
	var resolvedAt sql.NullTime

	err := row.Scan(
		&alert.ID,
		&alert.Type,
		&alert.Title,
		&alert.Description,
		&alert.Status,
		&alert.Severity,
		&alert.Target,
		&dataJSON,
		&alert.CreatedAt,
		&resolvedAt,
	)

	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to scan alert: %w", err)
	}

	if dataJSON != nil {
		if err := json.Unmarshal(dataJSON, &alert.Data); err != nil {
			return nil, fmt.Errorf("failed to unmarshal alert data: %w", err)
		}
	}

	if resolvedAt.Valid {
		alert.ResolvedAt = &resolvedAt.Time
	}

	return &alert, nil
}

// List 查询告警列表
func (s *AlertStore) List(page, limit int, status, alertType, severity, target *string) ([]*model.Alert, error) {
	offset := (page - 1) * limit
	if limit > 100 {
		limit = 100 // 限制最大返回数量
	}

	query := `SELECT id, type, title, description, status, severity, target, data, created_at, resolved_at FROM alerts WHERE 1=1`
	args := []interface{}{}

	if status != nil {
		query += ` AND status = ?`
		args = append(args, *status)
	}
	if alertType != nil {
		query += ` AND type = ?`
		args = append(args, *alertType)
	}
	if severity != nil {
		query += ` AND severity = ?`
		args = append(args, *severity)
	}
	if target != nil {
		query += ` AND target LIKE ?`
		args = append(args, "%"+*target+"%")
	}

	query += ` ORDER BY created_at DESC LIMIT ? OFFSET ?`
	args = append(args, limit, offset)

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query alerts: %w", err)
	}
	defer rows.Close()

	var alerts []*model.Alert
	for rows.Next() {
		var alert model.Alert
		var dataJSON []byte
		var resolvedAt sql.NullTime

		err := rows.Scan(
			&alert.ID,
			&alert.Type,
			&alert.Title,
			&alert.Description,
			&alert.Status,
			&alert.Severity,
			&alert.Target,
			&dataJSON,
			&alert.CreatedAt,
			&resolvedAt,
		)

		if err != nil {
			return nil, fmt.Errorf("failed to scan alert: %w", err)
		}

		if dataJSON != nil {
			if err := json.Unmarshal(dataJSON, &alert.Data); err != nil {
				return nil, fmt.Errorf("failed to unmarshal alert data: %w", err)
			}
		}

		if resolvedAt.Valid {
			alert.ResolvedAt = &resolvedAt.Time
		}

		alerts = append(alerts, &alert)
	}

	return alerts, rows.Err()
}

// UpdateStatus 更新告警状态
func (s *AlertStore) UpdateStatus(id int64, status model.AlertStatus) error {
	var resolvedAt *time.Time
	if status == model.AlertStatusResolved {
		now := time.Now()
		resolvedAt = &now
	} else {
		resolvedAt = nil
	}

	_, err := s.db.Exec(`
		UPDATE alerts SET status = ?, resolved_at = ? WHERE id = ?
	`, status, resolvedAt, id)

	if err != nil {
		return fmt.Errorf("failed to update alert status: %w", err)
	}

	return nil
}

// CountByStatus 按状态统计告警数量
func (s *AlertStore) CountByStatus() (map[string]int64, error) {
	rows, err := s.db.Query(`SELECT status, COUNT(*) FROM alerts GROUP BY status`)
	if err != nil {
		return nil, fmt.Errorf("failed to count alerts by status: %w", err)
	}
	defer rows.Close()

	counts := make(map[string]int64)
	for rows.Next() {
		var status string
		var count int64
		err := rows.Scan(&status, &count)
		if err != nil {
			return nil, fmt.Errorf("failed to scan count: %w", err)
		}
		counts[status] = count
	}

	return counts, rows.Err()
}

// CreateAlertsTable 创建告警表
func (s *AlertStore) CreateAlertsTable() error {
	_, err := s.db.Exec(`
		CREATE TABLE IF NOT EXISTS alerts (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			type TEXT NOT NULL,
			title TEXT NOT NULL,
			description TEXT,
			status TEXT NOT NULL DEFAULT 'new',
			severity TEXT NOT NULL DEFAULT 'medium',
			target TEXT,
			data TEXT,
			created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			resolved_at DATETIME
		);

		CREATE INDEX IF NOT EXISTS idx_alerts_status ON alerts(status);
		CREATE INDEX IF NOT EXISTS idx_alerts_type ON alerts(type);
		CREATE INDEX IF NOT EXISTS idx_alerts_severity ON alerts(severity);
		CREATE INDEX IF NOT EXISTS idx_alerts_created_at ON alerts(created_at);
	`)

	if err != nil {
		return fmt.Errorf("failed to create alerts table: %w", err)
	}

	return nil
}