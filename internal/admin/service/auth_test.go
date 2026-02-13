package service

import (
	"os"
	"testing"
	"time"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/model"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/store"
)

func setupTestAuthService(t *testing.T) (*AuthService, *store.UserStore, func()) {
	// 创建临时数据库
	tmpFile, err := os.CreateTemp("", "test_auth_*.db")
	if err != nil {
		t.Fatal(err)
	}
	dbPath := tmpFile.Name()
	tmpFile.Close()

	// 初始化存储
	s, err := store.New(dbPath, nil)
	if err != nil {
		os.Remove(dbPath)
		t.Fatal(err)
	}

	userStore := store.NewUserStore(s.DB())
	auditStore := store.NewAuditStore(s.DB())

	// 创建 AuthService
	authSvc := NewAuthService(userStore, auditStore, "test-secret", 24*time.Hour)

	cleanup := func() {
		s.Close()
		os.Remove(dbPath)
	}

	return authSvc, userStore, cleanup
}

func TestAuthService_LoginSuccess(t *testing.T) {
	authSvc, _, cleanup := setupTestAuthService(t)
	defer cleanup()

	// 使用默认管理员账户登录
	resp, err := authSvc.Login("admin", "admin123", "127.0.0.1")
	if err != nil {
		t.Fatalf("login failed: %v", err)
	}

	if resp.Token == "" {
		t.Error("expected non-empty token")
	}

	if resp.User == nil {
		t.Error("expected user info in response")
	}

	if resp.User.Username != "admin" {
		t.Errorf("expected username 'admin', got '%s'", resp.User.Username)
	}

	if resp.User.Role != model.RoleAdmin {
		t.Errorf("expected role 'admin', got '%s'", resp.User.Role)
	}

	if resp.ExpiresAt.Before(time.Now()) {
		t.Error("token should not be expired")
	}
}

func TestAuthService_LoginWrongPassword(t *testing.T) {
	authSvc, _, cleanup := setupTestAuthService(t)
	defer cleanup()

	_, err := authSvc.Login("admin", "wrongpassword", "127.0.0.1")
	if err != ErrInvalidCredentials {
		t.Errorf("expected ErrInvalidCredentials, got %v", err)
	}
}

func TestAuthService_LoginUserNotFound(t *testing.T) {
	authSvc, _, cleanup := setupTestAuthService(t)
	defer cleanup()

	_, err := authSvc.Login("nonexistent", "password", "127.0.0.1")
	if err != ErrInvalidCredentials {
		t.Errorf("expected ErrInvalidCredentials, got %v", err)
	}
}

func TestAuthService_LoginDisabledUser(t *testing.T) {
	authSvc, userStore, cleanup := setupTestAuthService(t)
	defer cleanup()

	// 创建禁用用户
	hash, _ := authSvc.HashPassword("test123")
	user := &model.User{
		Username:     "disabled_user",
		PasswordHash: hash,
		Role:         model.RoleViewer,
		IsActive:     false,
	}
	userStore.Create(user)

	_, err := authSvc.Login("disabled_user", "test123", "127.0.0.1")
	if err != ErrUserDisabled {
		t.Errorf("expected ErrUserDisabled, got %v", err)
	}
}

func TestAuthService_ValidateToken(t *testing.T) {
	authSvc, _, cleanup := setupTestAuthService(t)
	defer cleanup()

	// 登录获取 Token
	resp, err := authSvc.Login("admin", "admin123", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}

	// 验证 Token
	claims, err := authSvc.ValidateToken(resp.Token)
	if err != nil {
		t.Fatalf("token validation failed: %v", err)
	}

	if claims.Username != "admin" {
		t.Errorf("expected username 'admin', got '%s'", claims.Username)
	}

	if claims.Role != model.RoleAdmin {
		t.Errorf("expected role 'admin', got '%s'", claims.Role)
	}
}

func TestAuthService_ValidateInvalidToken(t *testing.T) {
	authSvc, _, cleanup := setupTestAuthService(t)
	defer cleanup()

	_, err := authSvc.ValidateToken("invalid.token.here")
	if err != ErrTokenInvalid {
		t.Errorf("expected ErrTokenInvalid, got %v", err)
	}
}

func TestAuthService_TokenBlacklist(t *testing.T) {
	authSvc, _, cleanup := setupTestAuthService(t)
	defer cleanup()

	// 登录获取 Token
	resp, err := authSvc.Login("admin", "admin123", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}

	// Token 应该有效
	_, err = authSvc.ValidateToken(resp.Token)
	if err != nil {
		t.Fatalf("token should be valid before logout: %v", err)
	}

	// 登出
	err = authSvc.Logout(resp.Token, resp.User.ID, resp.User.Username, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}

	// Token 应该失效
	_, err = authSvc.ValidateToken(resp.Token)
	if err != ErrTokenBlacklisted {
		t.Errorf("expected ErrTokenBlacklisted after logout, got %v", err)
	}
}

func TestAuthService_ChangePassword(t *testing.T) {
	authSvc, _, cleanup := setupTestAuthService(t)
	defer cleanup()

	// 登录获取用户 ID
	resp, err := authSvc.Login("admin", "admin123", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}

	// 修改密码
	err = authSvc.ChangePassword(resp.User.ID, "admin123", "newpassword", "127.0.0.1")
	if err != nil {
		t.Fatalf("change password failed: %v", err)
	}

	// 使用旧密码应该失败
	_, err = authSvc.Login("admin", "admin123", "127.0.0.1")
	if err != ErrInvalidCredentials {
		t.Error("old password should not work after change")
	}

	// 使用新密码应该成功
	_, err = authSvc.Login("admin", "newpassword", "127.0.0.1")
	if err != nil {
		t.Errorf("new password should work: %v", err)
	}
}

func TestAuthService_ChangePasswordWrongOld(t *testing.T) {
	authSvc, _, cleanup := setupTestAuthService(t)
	defer cleanup()

	// 登录获取用户 ID
	resp, err := authSvc.Login("admin", "admin123", "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}

	// 使用错误的旧密码
	err = authSvc.ChangePassword(resp.User.ID, "wrongpassword", "newpassword", "127.0.0.1")
	if err != ErrInvalidCredentials {
		t.Errorf("expected ErrInvalidCredentials, got %v", err)
	}
}

func TestAuthService_HashPassword(t *testing.T) {
	authSvc, _, cleanup := setupTestAuthService(t)
	defer cleanup()

	password := "testpassword"
	hash, err := authSvc.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}

	if hash == "" {
		t.Error("expected non-empty hash")
	}

	if hash == password {
		t.Error("hash should not equal password")
	}

	// 相同密码应产生不同 hash (因为 salt)
	hash2, _ := authSvc.HashPassword(password)
	if hash == hash2 {
		t.Error("same password should produce different hash due to salt")
	}
}
