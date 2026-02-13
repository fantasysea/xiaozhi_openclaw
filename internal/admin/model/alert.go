package model

import "time"

// AlertType 告警类型
type AlertType string

const (
	AlertTypeHighConnection AlertType = "high_connection" // 高连接数
	AlertTypeAbnormalIP     AlertType = "abnormal_ip"     // 异常IP行为
	AlertTypeSystemError    AlertType = "system_error"    // 系统错误
	AlertTypeThreshold      AlertType = "threshold"       // 阈值告警
)

// AlertStatus 告警状态
type AlertStatus string

const (
	AlertStatusNew       AlertStatus = "new"
	AlertStatusProcessing AlertStatus = "processing"
	AlertStatusResolved   AlertStatus = "resolved"
	AlertStatusIgnored    AlertStatus = "ignored"
)

// Alert 告警模型
type Alert struct {
	ID          int64       `json:"id"`
	Type        AlertType   `json:"type"`
	Title       string      `json:"title"`
	Description string      `json:"description"`
	Status      AlertStatus `json:"status"`
	Severity    string      `json:"severity"` // low, medium, high, critical
	Target      string      `json:"target"`   // 相关目标（如IP、会话ID等）
	Data        interface{} `json:"data"`     // 额外数据
	CreatedAt   time.Time   `json:"created_at"`
	ResolvedAt  *time.Time  `json:"resolved_at,omitempty"`
}

// CreateAlertRequest 创建告警请求
type CreateAlertRequest struct {
	Type        AlertType   `json:"type"`
	Title       string      `json:"title"`
	Description string      `json:"description"`
	Severity    string      `json:"severity"`
	Target      string      `json:"target"`
	Data        interface{} `json:"data"`
}

// UpdateAlertRequest 更新告警请求
type UpdateAlertRequest struct {
	Status *AlertStatus `json:"status,omitempty"`
}

// ListAlertsRequest 查询告警请求
type ListAlertsRequest struct {
	Page     int         `json:"page"`
	Limit    int         `json:"limit"`
	Status   *string     `json:"status,omitempty"`
	Type     *string     `json:"type,omitempty"`
	Severity *string     `json:"severity,omitempty"`
	Target   *string     `json:"target,omitempty"`
	Order    string      `json:"order"` // created_at, severity
	Sort     string      `json:"sort"`  // asc, desc
}