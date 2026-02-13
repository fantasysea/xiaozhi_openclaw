package service

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/model"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/store"
)

var (
	ErrInvalidCredentials = errors.New("invalid credentials")
	ErrUserDisabled       = errors.New("user is disabled")
	ErrTokenExpired       = errors.New("token expired")
	ErrTokenInvalid       = errors.New("invalid token")
	ErrTokenBlacklisted   = errors.New("token has been revoked")
)

// Claims JWT claims
type Claims struct {
	UserID   int64      `json:"user_id"`
	Username string     `json:"username"`
	Role     model.Role `json:"role"`
	jwt.RegisteredClaims
}

// AuthService 认证服务
type AuthService struct {
	userStore   *store.UserStore
	auditStore  *store.AuditStore
	jwtSecret   []byte
	tokenExpire time.Duration

	// Token 黑名单（内存存储，重启后失效）
	blacklist   map[string]time.Time
	blacklistMu sync.RWMutex
}

// NewAuthService 创建认证服务
func NewAuthService(userStore *store.UserStore, auditStore *store.AuditStore, jwtSecret string, tokenExpire time.Duration) *AuthService {
	secret := jwtSecret
	if secret == "" {
		// 自动生成随机密钥
		b := make([]byte, 32)
		rand.Read(b)
		secret = hex.EncodeToString(b)
	}

	s := &AuthService{
		userStore:   userStore,
		auditStore:  auditStore,
		jwtSecret:   []byte(secret),
		tokenExpire: tokenExpire,
		blacklist:   make(map[string]time.Time),
	}

	// 启动黑名单清理协程
	go s.cleanupBlacklist()

	return s
}

// Login 用户登录
func (s *AuthService) Login(username, password, clientIP string) (*model.LoginResponse, error) {
	user, err := s.userStore.GetByUsername(username)
	if err != nil {
		return nil, err
	}
	if user == nil {
		s.auditStore.Log(0, username, model.AuditActionLoginFailed, "", "user not found", clientIP)
		return nil, ErrInvalidCredentials
	}

	if !user.IsActive {
		s.auditStore.Log(user.ID, username, model.AuditActionLoginFailed, "", "user disabled", clientIP)
		return nil, ErrUserDisabled
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		s.auditStore.Log(user.ID, username, model.AuditActionLoginFailed, "", "wrong password", clientIP)
		return nil, ErrInvalidCredentials
	}

	// 生成 Token
	expiresAt := time.Now().Add(s.tokenExpire)
	claims := &Claims{
		UserID:   user.ID,
		Username: user.Username,
		Role:     user.Role,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(expiresAt),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	tokenString, err := token.SignedString(s.jwtSecret)
	if err != nil {
		return nil, err
	}

	// 更新最后登录时间
	s.userStore.UpdateLastLogin(user.ID)

	// 记录审计日志
	s.auditStore.Log(user.ID, username, model.AuditActionLogin, "", "", clientIP)

	return &model.LoginResponse{
		Token:     tokenString,
		ExpiresAt: expiresAt,
		User:      user,
	}, nil
}

// Logout 用户登出
func (s *AuthService) Logout(tokenString string, userID int64, username, clientIP string) error {
	// 将 Token 加入黑名单
	s.blacklistMu.Lock()
	s.blacklist[tokenString] = time.Now().Add(s.tokenExpire)
	s.blacklistMu.Unlock()

	// 记录审计日志
	s.auditStore.Log(userID, username, model.AuditActionLogout, "", "", clientIP)

	return nil
}

// ValidateToken 验证 Token
func (s *AuthService) ValidateToken(tokenString string) (*Claims, error) {
	// 检查黑名单
	s.blacklistMu.RLock()
	if _, ok := s.blacklist[tokenString]; ok {
		s.blacklistMu.RUnlock()
		return nil, ErrTokenBlacklisted
	}
	s.blacklistMu.RUnlock()

	// 解析 Token
	token, err := jwt.ParseWithClaims(tokenString, &Claims{}, func(token *jwt.Token) (interface{}, error) {
		return s.jwtSecret, nil
	})
	if err != nil {
		if errors.Is(err, jwt.ErrTokenExpired) {
			return nil, ErrTokenExpired
		}
		return nil, ErrTokenInvalid
	}

	claims, ok := token.Claims.(*Claims)
	if !ok || !token.Valid {
		return nil, ErrTokenInvalid
	}

	return claims, nil
}

// ChangePassword 修改密码
func (s *AuthService) ChangePassword(userID int64, oldPassword, newPassword, clientIP string) error {
	user, err := s.userStore.GetByID(userID)
	if err != nil {
		return err
	}
	if user == nil {
		return ErrInvalidCredentials
	}

	// 验证旧密码
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(oldPassword)); err != nil {
		return ErrInvalidCredentials
	}

	// 生成新密码 hash
	hash, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return err
	}

	// 更新密码
	if err := s.userStore.UpdatePassword(userID, string(hash)); err != nil {
		return err
	}

	// 记录审计日志
	s.auditStore.Log(userID, user.Username, model.AuditActionChangePassword, "", "", clientIP)

	return nil
}

// HashPassword 生成密码 hash
func (s *AuthService) HashPassword(password string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(hash), nil
}

// cleanupBlacklist 定期清理过期的黑名单条目
func (s *AuthService) cleanupBlacklist() {
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()

	for range ticker.C {
		now := time.Now()
		s.blacklistMu.Lock()
		for token, expiry := range s.blacklist {
			if now.After(expiry) {
				delete(s.blacklist, token)
			}
		}
		s.blacklistMu.Unlock()
	}
}
