package handler

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/middleware"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/model"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/service"
)

// UserHandler 用户处理器
type UserHandler struct {
	userSvc *service.UserService
}

// NewUserHandler 创建用户处理器
func NewUserHandler(userSvc *service.UserService) *UserHandler {
	return &UserHandler{userSvc: userSvc}
}

// List 获取用户列表
func (h *UserHandler) List(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	users, err := h.userSvc.List()
	if err != nil {
		http.Error(w, `{"error":"internal server error"}`, http.StatusInternalServerError)
		return
	}

	json.NewEncoder(w).Encode(map[string]interface{}{"users": users})
}

// Create 创建用户
func (h *UserHandler) Create(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	var req model.CreateUserRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid request body"}`, http.StatusBadRequest)
		return
	}

	if req.Username == "" || req.Password == "" {
		http.Error(w, `{"error":"username and password required"}`, http.StatusBadRequest)
		return
	}

	// 验证角色
	if req.Role == "" {
		req.Role = model.RoleViewer
	}
	if req.Role != model.RoleAdmin && req.Role != model.RoleOperator && req.Role != model.RoleViewer {
		http.Error(w, `{"error":"invalid role"}`, http.StatusBadRequest)
		return
	}

	ctx := r.Context()
	operatorID := middleware.GetUserID(ctx)
	operatorName := middleware.GetUsername(ctx)
	clientIP := getClientIP(r)

	user, err := h.userSvc.Create(&req, operatorID, operatorName, clientIP)
	if err != nil {
		if err == service.ErrUsernameExists {
			http.Error(w, `{"error":"username already exists"}`, http.StatusConflict)
			return
		}
		http.Error(w, `{"error":"internal server error"}`, http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(user)
}

// Update 更新用户
func (h *UserHandler) Update(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	// 从 URL 提取用户 ID
	id, err := extractIDFromPath(r.URL.Path, "/admin/users/")
	if err != nil {
		http.Error(w, `{"error":"invalid user id"}`, http.StatusBadRequest)
		return
	}

	var req model.UpdateUserRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid request body"}`, http.StatusBadRequest)
		return
	}

	// 验证角色
	if req.Role != nil {
		if *req.Role != model.RoleAdmin && *req.Role != model.RoleOperator && *req.Role != model.RoleViewer {
			http.Error(w, `{"error":"invalid role"}`, http.StatusBadRequest)
			return
		}
	}

	ctx := r.Context()
	operatorID := middleware.GetUserID(ctx)
	operatorName := middleware.GetUsername(ctx)
	clientIP := getClientIP(r)

	user, err := h.userSvc.Update(id, &req, operatorID, operatorName, clientIP)
	if err != nil {
		switch err {
		case service.ErrUserNotFound:
			http.Error(w, `{"error":"user not found"}`, http.StatusNotFound)
		case service.ErrCannotDisableSelf:
			http.Error(w, `{"error":"cannot disable yourself"}`, http.StatusBadRequest)
		default:
			http.Error(w, `{"error":"internal server error"}`, http.StatusInternalServerError)
		}
		return
	}

	json.NewEncoder(w).Encode(user)
}

// Delete 删除用户
func (h *UserHandler) Delete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	id, err := extractIDFromPath(r.URL.Path, "/admin/users/")
	if err != nil {
		http.Error(w, `{"error":"invalid user id"}`, http.StatusBadRequest)
		return
	}

	ctx := r.Context()
	operatorID := middleware.GetUserID(ctx)
	operatorName := middleware.GetUsername(ctx)
	clientIP := getClientIP(r)

	if err := h.userSvc.Delete(id, operatorID, operatorName, clientIP); err != nil {
		switch err {
		case service.ErrUserNotFound:
			http.Error(w, `{"error":"user not found"}`, http.StatusNotFound)
		case service.ErrCannotDeleteSelf:
			http.Error(w, `{"error":"cannot delete yourself"}`, http.StatusBadRequest)
		default:
			http.Error(w, `{"error":"internal server error"}`, http.StatusInternalServerError)
		}
		return
	}

	json.NewEncoder(w).Encode(map[string]string{"message": "user deleted"})
}

// extractIDFromPath 从路径提取 ID
func extractIDFromPath(path, prefix string) (int64, error) {
	idStr := strings.TrimPrefix(path, prefix)
	idStr = strings.TrimSuffix(idStr, "/")
	return strconv.ParseInt(idStr, 10, 64)
}
