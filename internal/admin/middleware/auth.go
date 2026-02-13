package middleware

import (
	"context"
	"net/http"
	"strings"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/service"
)

type contextKey string

const (
	ContextKeyUserID   contextKey = "user_id"
	ContextKeyUsername contextKey = "username"
	ContextKeyRole     contextKey = "role"
	ContextKeyToken    contextKey = "token"
)

// Auth 认证中间件
func Auth(authSvc *service.AuthService) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// 从 Header 提取 Token
			authHeader := r.Header.Get("Authorization")
			if authHeader == "" {
				http.Error(w, `{"error":"missing authorization header"}`, http.StatusUnauthorized)
				return
			}

			// 支持 "Bearer <token>" 格式
			tokenString := authHeader
			if strings.HasPrefix(authHeader, "Bearer ") {
				tokenString = strings.TrimPrefix(authHeader, "Bearer ")
			}

			// 验证 Token
			claims, err := authSvc.ValidateToken(tokenString)
			if err != nil {
				switch err {
				case service.ErrTokenExpired:
					http.Error(w, `{"error":"token expired"}`, http.StatusUnauthorized)
				case service.ErrTokenBlacklisted:
					http.Error(w, `{"error":"token revoked"}`, http.StatusUnauthorized)
				default:
					http.Error(w, `{"error":"invalid token"}`, http.StatusUnauthorized)
				}
				return
			}

			// 将用户信息注入 context
			ctx := r.Context()
			ctx = context.WithValue(ctx, ContextKeyUserID, claims.UserID)
			ctx = context.WithValue(ctx, ContextKeyUsername, claims.Username)
			ctx = context.WithValue(ctx, ContextKeyRole, claims.Role)
			ctx = context.WithValue(ctx, ContextKeyToken, tokenString)

			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// GetUserID 从 context 获取用户 ID
func GetUserID(ctx context.Context) int64 {
	if v := ctx.Value(ContextKeyUserID); v != nil {
		return v.(int64)
	}
	return 0
}

// GetUsername 从 context 获取用户名
func GetUsername(ctx context.Context) string {
	if v := ctx.Value(ContextKeyUsername); v != nil {
		return v.(string)
	}
	return ""
}

// GetRole 从 context 获取角色
func GetRole(ctx context.Context) string {
	if v := ctx.Value(ContextKeyRole); v != nil {
		return string(v.(string))
	}
	return ""
}

// GetToken 从 context 获取 Token
func GetToken(ctx context.Context) string {
	if v := ctx.Value(ContextKeyToken); v != nil {
		return v.(string)
	}
	return ""
}
