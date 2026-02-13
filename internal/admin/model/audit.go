package model

import "time"

// AuditLog 审计日志
type AuditLog struct {
	ID        int64     `json:"id"`
	UserID    int64     `json:"user_id"`
	Username  string    `json:"username"`
	Action    string    `json:"action"`
	Target    string    `json:"target,omitempty"`
	Details   string    `json:"details,omitempty"`
	ClientIP  string    `json:"client_ip,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// 审计动作常量
const (
	AuditActionLogin             = "login"
	AuditActionLogout            = "logout"
	AuditActionLoginFailed       = "login_failed"
	AuditActionChangePassword    = "change_password"
	AuditActionCreateUser        = "create_user"
	AuditActionUpdateUser        = "update_user"
	AuditActionDeleteUser        = "delete_user"
	AuditActionDisconnectSession = "disconnect_session"
)
