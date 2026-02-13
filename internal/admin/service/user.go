package service

import (
	"errors"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/model"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/store"
)

var (
	ErrUserNotFound      = errors.New("user not found")
	ErrUsernameExists    = errors.New("username already exists")
	ErrCannotDeleteSelf  = errors.New("cannot delete yourself")
	ErrCannotDisableSelf = errors.New("cannot disable yourself")
)

// UserService 用户服务
type UserService struct {
	userStore  *store.UserStore
	auditStore *store.AuditStore
	authSvc    *AuthService
}

// NewUserService 创建用户服务
func NewUserService(userStore *store.UserStore, auditStore *store.AuditStore, authSvc *AuthService) *UserService {
	return &UserService{
		userStore:  userStore,
		auditStore: auditStore,
		authSvc:    authSvc,
	}
}

// List 获取用户列表
func (s *UserService) List() ([]*model.User, error) {
	return s.userStore.List()
}

// Get 获取用户
func (s *UserService) Get(id int64) (*model.User, error) {
	user, err := s.userStore.GetByID(id)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, ErrUserNotFound
	}
	return user, nil
}

// Create 创建用户
func (s *UserService) Create(req *model.CreateUserRequest, operatorID int64, operatorName, clientIP string) (*model.User, error) {
	// 检查用户名是否已存在
	existing, err := s.userStore.GetByUsername(req.Username)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		return nil, ErrUsernameExists
	}

	// 生成密码 hash
	hash, err := s.authSvc.HashPassword(req.Password)
	if err != nil {
		return nil, err
	}

	user := &model.User{
		Username:     req.Username,
		PasswordHash: hash,
		Role:         req.Role,
		IsActive:     true,
	}

	if err := s.userStore.Create(user); err != nil {
		return nil, err
	}

	// 记录审计日志
	s.auditStore.Log(operatorID, operatorName, model.AuditActionCreateUser, req.Username, "", clientIP)

	return user, nil
}

// Update 更新用户
func (s *UserService) Update(id int64, req *model.UpdateUserRequest, operatorID int64, operatorName, clientIP string) (*model.User, error) {
	user, err := s.userStore.GetByID(id)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, ErrUserNotFound
	}

	// 不能禁用自己
	if req.IsActive != nil && !*req.IsActive && id == operatorID {
		return nil, ErrCannotDisableSelf
	}

	if req.Role != nil {
		user.Role = *req.Role
	}
	if req.IsActive != nil {
		user.IsActive = *req.IsActive
	}

	if err := s.userStore.Update(user); err != nil {
		return nil, err
	}

	// 记录审计日志
	s.auditStore.Log(operatorID, operatorName, model.AuditActionUpdateUser, user.Username, "", clientIP)

	return user, nil
}

// Delete 删除用户
func (s *UserService) Delete(id int64, operatorID int64, operatorName, clientIP string) error {
	// 不能删除自己
	if id == operatorID {
		return ErrCannotDeleteSelf
	}

	user, err := s.userStore.GetByID(id)
	if err != nil {
		return err
	}
	if user == nil {
		return ErrUserNotFound
	}

	if err := s.userStore.Delete(id); err != nil {
		return err
	}

	// 记录审计日志
	s.auditStore.Log(operatorID, operatorName, model.AuditActionDeleteUser, user.Username, "", clientIP)

	return nil
}
