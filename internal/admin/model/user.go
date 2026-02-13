package model

import "time"

// Role 用户角色
type Role string

const (
	RoleAdmin    Role = "admin"    // 管理员：所有权限
	RoleOperator Role = "operator" // 操作员：管理操作 + 查看
	RoleViewer   Role = "viewer"   // 只读：仅查看
)

// User 用户模型
type User struct {
	ID           int64      `json:"id"`
	Username     string     `json:"username"`
	PasswordHash string     `json:"-"` // 不序列化到 JSON
	Role         Role       `json:"role"`
	IsActive     bool       `json:"is_active"`
	CreatedAt    time.Time  `json:"created_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
	LastLoginAt  *time.Time `json:"last_login_at,omitempty"`
}

// CanManageUsers 是否可以管理用户
func (u *User) CanManageUsers() bool {
	return u.Role == RoleAdmin
}

// CanOperate 是否可以执行管理操作
func (u *User) CanOperate() bool {
	return u.Role == RoleAdmin || u.Role == RoleOperator
}

// CanView 是否可以查看数据
func (u *User) CanView() bool {
	return u.Role == RoleAdmin || u.Role == RoleOperator || u.Role == RoleViewer
}

// CreateUserRequest 创建用户请求
type CreateUserRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Role     Role   `json:"role"`
}

// UpdateUserRequest 更新用户请求
type UpdateUserRequest struct {
	Role     *Role `json:"role,omitempty"`
	IsActive *bool `json:"is_active,omitempty"`
}

// LoginRequest 登录请求
type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// LoginResponse 登录响应
type LoginResponse struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
	User      *User     `json:"user"`
}

// ChangePasswordRequest 修改密码请求
type ChangePasswordRequest struct {
	OldPassword string `json:"old_password"`
	NewPassword string `json:"new_password"`
}
