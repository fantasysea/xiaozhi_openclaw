package store

import (
	"os"
	"testing"
	"time"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/model"
)

func setupTestStore(t *testing.T) (*Store, func()) {
	tmpFile, err := os.CreateTemp("", "test_store_*.db")
	if err != nil {
		t.Fatal(err)
	}
	dbPath := tmpFile.Name()
	tmpFile.Close()

	s, err := New(dbPath, nil)
	if err != nil {
		os.Remove(dbPath)
		t.Fatal(err)
	}

	cleanup := func() {
		s.Close()
		os.Remove(dbPath)
	}

	return s, cleanup
}

func TestUserStore_GetByID(t *testing.T) {
	s, cleanup := setupTestStore(t)
	defer cleanup()

	userStore := NewUserStore(s.DB())

	// 默认管理员应该存在 (ID=1)
	user, err := userStore.GetByID(1)
	if err != nil {
		t.Fatal(err)
	}

	if user == nil {
		t.Fatal("default admin user should exist")
	}

	if user.Username != "admin" {
		t.Errorf("expected username 'admin', got '%s'", user.Username)
	}

	if user.Role != model.RoleAdmin {
		t.Errorf("expected role 'admin', got '%s'", user.Role)
	}
}

func TestUserStore_GetByUsername(t *testing.T) {
	s, cleanup := setupTestStore(t)
	defer cleanup()

	userStore := NewUserStore(s.DB())

	user, err := userStore.GetByUsername("admin")
	if err != nil {
		t.Fatal(err)
	}

	if user == nil {
		t.Fatal("default admin user should exist")
	}

	if user.ID != 1 {
		t.Errorf("expected ID 1, got %d", user.ID)
	}
}

func TestUserStore_GetByUsername_NotFound(t *testing.T) {
	s, cleanup := setupTestStore(t)
	defer cleanup()

	userStore := NewUserStore(s.DB())

	user, err := userStore.GetByUsername("nonexistent")
	if err != nil {
		t.Fatal(err)
	}

	if user != nil {
		t.Error("expected nil for non-existent user")
	}
}

func TestUserStore_Create(t *testing.T) {
	s, cleanup := setupTestStore(t)
	defer cleanup()

	userStore := NewUserStore(s.DB())

	user := &model.User{
		Username:     "testuser",
		PasswordHash: "hashedpassword",
		Role:         model.RoleOperator,
		IsActive:     true,
	}

	err := userStore.Create(user)
	if err != nil {
		t.Fatal(err)
	}

	if user.ID == 0 {
		t.Error("expected non-zero ID after create")
	}

	// 验证可以查询到
	retrieved, err := userStore.GetByID(user.ID)
	if err != nil {
		t.Fatal(err)
	}

	if retrieved.Username != "testuser" {
		t.Errorf("expected username 'testuser', got '%s'", retrieved.Username)
	}

	if retrieved.Role != model.RoleOperator {
		t.Errorf("expected role 'operator', got '%s'", retrieved.Role)
	}
}

func TestUserStore_Create_DuplicateUsername(t *testing.T) {
	s, cleanup := setupTestStore(t)
	defer cleanup()

	userStore := NewUserStore(s.DB())

	// 尝试创建重复用户名
	user := &model.User{
		Username:     "admin", // 已存在
		PasswordHash: "hashedpassword",
		Role:         model.RoleViewer,
		IsActive:     true,
	}

	err := userStore.Create(user)
	if err == nil {
		t.Error("expected error for duplicate username")
	}
}

func TestUserStore_List(t *testing.T) {
	s, cleanup := setupTestStore(t)
	defer cleanup()

	userStore := NewUserStore(s.DB())

	// 创建几个用户
	for i := 0; i < 3; i++ {
		user := &model.User{
			Username:     "user" + string(rune('0'+i)),
			PasswordHash: "hash",
			Role:         model.RoleViewer,
			IsActive:     true,
		}
		userStore.Create(user)
	}

	users, err := userStore.List()
	if err != nil {
		t.Fatal(err)
	}

	// 应该有 1 个默认管理员 + 3 个新创建的
	if len(users) != 4 {
		t.Errorf("expected 4 users, got %d", len(users))
	}
}

func TestUserStore_Update(t *testing.T) {
	s, cleanup := setupTestStore(t)
	defer cleanup()

	userStore := NewUserStore(s.DB())

	// 创建用户
	user := &model.User{
		Username:     "updatetest",
		PasswordHash: "hash",
		Role:         model.RoleViewer,
		IsActive:     true,
	}
	userStore.Create(user)

	// 更新角色和状态
	user.Role = model.RoleOperator
	user.IsActive = false
	err := userStore.Update(user)
	if err != nil {
		t.Fatal(err)
	}

	// 验证更新
	retrieved, _ := userStore.GetByID(user.ID)
	if retrieved.Role != model.RoleOperator {
		t.Errorf("expected role 'operator', got '%s'", retrieved.Role)
	}
	if retrieved.IsActive {
		t.Error("expected IsActive to be false")
	}
}

func TestUserStore_UpdatePassword(t *testing.T) {
	s, cleanup := setupTestStore(t)
	defer cleanup()

	userStore := NewUserStore(s.DB())

	// 创建用户
	user := &model.User{
		Username:     "pwdtest",
		PasswordHash: "oldhash",
		Role:         model.RoleViewer,
		IsActive:     true,
	}
	userStore.Create(user)

	// 更新密码
	err := userStore.UpdatePassword(user.ID, "newhash")
	if err != nil {
		t.Fatal(err)
	}

	// 验证更新
	retrieved, _ := userStore.GetByID(user.ID)
	if retrieved.PasswordHash != "newhash" {
		t.Errorf("expected new password hash, got '%s'", retrieved.PasswordHash)
	}
}

func TestUserStore_UpdateLastLogin(t *testing.T) {
	s, cleanup := setupTestStore(t)
	defer cleanup()

	userStore := NewUserStore(s.DB())

	beforeUpdate := time.Now().Add(-time.Hour)

	err := userStore.UpdateLastLogin(1) // admin user
	if err != nil {
		t.Fatal(err)
	}

	user, _ := userStore.GetByID(1)
	if user.LastLoginAt == nil {
		t.Fatal("LastLoginAt should not be nil")
	}

	if user.LastLoginAt.Before(beforeUpdate) {
		t.Error("LastLoginAt should be updated to recent time")
	}
}

func TestUserStore_Delete(t *testing.T) {
	s, cleanup := setupTestStore(t)
	defer cleanup()

	userStore := NewUserStore(s.DB())

	// 创建用户
	user := &model.User{
		Username:     "deletetest",
		PasswordHash: "hash",
		Role:         model.RoleViewer,
		IsActive:     true,
	}
	userStore.Create(user)

	// 删除（软删除）
	err := userStore.Delete(user.ID)
	if err != nil {
		t.Fatal(err)
	}

	// 用户仍然存在，但 IsActive 为 false
	retrieved, _ := userStore.GetByID(user.ID)
	if retrieved == nil {
		t.Fatal("soft-deleted user should still exist")
	}
	if retrieved.IsActive {
		t.Error("soft-deleted user should have IsActive=false")
	}
}
