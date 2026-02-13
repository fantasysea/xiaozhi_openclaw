package store

import (
	"database/sql"
	"time"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/model"
)

// UserStore 用户存储
type UserStore struct {
	db *sql.DB
}

// NewUserStore 创建用户存储
func NewUserStore(db *sql.DB) *UserStore {
	return &UserStore{db: db}
}

// GetByID 根据 ID 获取用户
func (s *UserStore) GetByID(id int64) (*model.User, error) {
	user := &model.User{}
	var lastLogin sql.NullTime

	err := s.db.QueryRow(`
		SELECT id, username, password_hash, role, is_active, created_at, updated_at, last_login_at
		FROM users WHERE id = ?
	`, id).Scan(
		&user.ID, &user.Username, &user.PasswordHash, &user.Role,
		&user.IsActive, &user.CreatedAt, &user.UpdatedAt, &lastLogin,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if lastLogin.Valid {
		user.LastLoginAt = &lastLogin.Time
	}
	return user, nil
}

// GetByUsername 根据用户名获取用户
func (s *UserStore) GetByUsername(username string) (*model.User, error) {
	user := &model.User{}
	var lastLogin sql.NullTime

	err := s.db.QueryRow(`
		SELECT id, username, password_hash, role, is_active, created_at, updated_at, last_login_at
		FROM users WHERE username = ?
	`, username).Scan(
		&user.ID, &user.Username, &user.PasswordHash, &user.Role,
		&user.IsActive, &user.CreatedAt, &user.UpdatedAt, &lastLogin,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if lastLogin.Valid {
		user.LastLoginAt = &lastLogin.Time
	}
	return user, nil
}

// List 获取用户列表
func (s *UserStore) List() ([]*model.User, error) {
	rows, err := s.db.Query(`
		SELECT id, username, password_hash, role, is_active, created_at, updated_at, last_login_at
		FROM users ORDER BY id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var users []*model.User
	for rows.Next() {
		user := &model.User{}
		var lastLogin sql.NullTime
		err := rows.Scan(
			&user.ID, &user.Username, &user.PasswordHash, &user.Role,
			&user.IsActive, &user.CreatedAt, &user.UpdatedAt, &lastLogin,
		)
		if err != nil {
			return nil, err
		}
		if lastLogin.Valid {
			user.LastLoginAt = &lastLogin.Time
		}
		users = append(users, user)
	}
	return users, rows.Err()
}

// Create 创建用户
func (s *UserStore) Create(user *model.User) error {
	result, err := s.db.Exec(`
		INSERT INTO users (username, password_hash, role, is_active, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
	`, user.Username, user.PasswordHash, user.Role, user.IsActive, time.Now(), time.Now())
	if err != nil {
		return err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return err
	}
	user.ID = id
	return nil
}

// Update 更新用户
func (s *UserStore) Update(user *model.User) error {
	_, err := s.db.Exec(`
		UPDATE users SET role = ?, is_active = ?, updated_at = ? WHERE id = ?
	`, user.Role, user.IsActive, time.Now(), user.ID)
	return err
}

// UpdatePassword 更新密码
func (s *UserStore) UpdatePassword(id int64, passwordHash string) error {
	_, err := s.db.Exec(`
		UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ?
	`, passwordHash, time.Now(), id)
	return err
}

// UpdateLastLogin 更新最后登录时间
func (s *UserStore) UpdateLastLogin(id int64) error {
	_, err := s.db.Exec(`
		UPDATE users SET last_login_at = ? WHERE id = ?
	`, time.Now(), id)
	return err
}

// Delete 删除用户（软删除）
func (s *UserStore) Delete(id int64) error {
	_, err := s.db.Exec(`
		UPDATE users SET is_active = 0, updated_at = ? WHERE id = ?
	`, time.Now(), id)
	return err
}
