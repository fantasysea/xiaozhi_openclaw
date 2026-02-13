package middleware

import (
	"net/http"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/model"
)

// RequireAdmin 要求 admin 角色
func RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		role := r.Context().Value(ContextKeyRole)
		if role == nil || role.(model.Role) != model.RoleAdmin {
			http.Error(w, `{"error":"admin permission required"}`, http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RequireOperator 要求 operator 或 admin 角色
func RequireOperator(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		role := r.Context().Value(ContextKeyRole)
		if role == nil {
			http.Error(w, `{"error":"operator permission required"}`, http.StatusForbidden)
			return
		}
		userRole := role.(model.Role)
		if userRole != model.RoleAdmin && userRole != model.RoleOperator {
			http.Error(w, `{"error":"operator permission required"}`, http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RequireViewer 要求 viewer 或更高角色
func RequireViewer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		role := r.Context().Value(ContextKeyRole)
		if role == nil {
			http.Error(w, `{"error":"viewer permission required"}`, http.StatusForbidden)
			return
		}
		// viewer, operator, admin 都可以
		next.ServeHTTP(w, r)
	})
}
