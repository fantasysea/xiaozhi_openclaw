package admin

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/model"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/service"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/store"
	"go.uber.org/zap"
)

// Mock SessionProvider
type mockSessionProvider struct{}

func (m *mockSessionProvider) GetAllSessions() []model.SessionInfo             { return []model.SessionInfo{} }
func (m *mockSessionProvider) GetSession(id string) (*model.SessionInfo, bool) { return nil, false }
func (m *mockSessionProvider) DisconnectSession(id string) error               { return nil }

// Mock StatsProvider
type mockStatsProvider struct{}

func (m *mockStatsProvider) GetCurrentConnections() int64 { return 100 }
func (m *mockStatsProvider) GetMaxConnections() int64     { return 1000 }
func (m *mockStatsProvider) GetUniqueIPCount() int        { return 50 }

func setupTestPlugin(t *testing.T) (*Plugin, func()) {
	// Create temp DB
	tmpFile, err := os.CreateTemp("", "test_admin_integration_*.db")
	if err != nil {
		t.Fatal(err)
	}
	dbPath := tmpFile.Name()
	tmpFile.Close()

	// Config
	cfg := &Config{
		Enabled:     true,
		Port:        0, // Not used in this test
		JWTSecret:   "test-secret",
		TokenExpire: time.Hour,
		DBPath:      dbPath,
		UIEnabled:   false,
	}

	logger := zap.NewNop()
	p := NewPlugin(cfg, logger)

	// Utils cleanup
	cleanup := func() {
		if p.store != nil {
			p.store.Close()
		}
		os.Remove(dbPath)
	}

	// Manual Init similar to Start()
	p.store, err = store.New(cfg.DBPath, logger)
	if err != nil {
		cleanup()
		t.Fatal(err)
	}

	db := p.store.DB()
	p.userStore = store.NewUserStore(db)
	p.statsStore = store.NewStatsStore(db)
	p.auditStore = store.NewAuditStore(db)

	p.authSvc = service.NewAuthService(p.userStore, p.auditStore, cfg.JWTSecret, cfg.TokenExpire)
	p.userSvc = service.NewUserService(p.userStore, p.auditStore, p.authSvc)
	p.statsSvc = service.NewStatsService(p.statsStore, logger)

	p.eventBus = NewEventBus(logger)

	// Set Mocks
	p.sessionProvider = &mockSessionProvider{}
	p.statsProvider = &mockStatsProvider{}

	return p, cleanup
}

func TestIntegration_AuthFlow(t *testing.T) {
	p, cleanup := setupTestPlugin(t)
	defer cleanup()

	// Setup Routes
	handler := p.setupRoutes()
	server := httptest.NewServer(handler)
	defer server.Close()

	client := server.Client()

	// 1. Login (Success) - Default Admin
	loginReq := model.LoginRequest{
		Username: "admin",
		Password: "admin123", // Default password created by store.New
	}
	body, _ := json.Marshal(loginReq)
	resp, err := client.Post(server.URL+"/admin/auth/login", "application/json", bytes.NewBuffer(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("login failed: status %d", resp.StatusCode)
	}

	var loginResp model.LoginResponse
	if err := json.NewDecoder(resp.Body).Decode(&loginResp); err != nil {
		t.Fatal(err)
	}

	if loginResp.Token == "" {
		t.Error("expected token in login response")
	}

	token := loginResp.Token

	// 2. Get Me (Protected)
	req, _ := http.NewRequest("GET", server.URL+"/admin/auth/me", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("get me failed: status %d", resp.StatusCode)
	}

	// Me endpoint returns map[string]interface{}
	var meResp map[string]interface{}
	if err := json.NewDecoder(resp.Body).Decode(&meResp); err != nil {
		t.Fatal(err)
	}
	if meResp["username"] != "admin" {
		t.Errorf("expected username admin, got %v", meResp["username"])
	}

	// 3. Login (Fail)
	failReq := model.LoginRequest{Username: "admin", Password: "wrongpassword"}
	body, _ = json.Marshal(failReq)
	resp, err = client.Post(server.URL+"/admin/auth/login", "application/json", bytes.NewBuffer(body))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("expected 401 for wrong password, got %d", resp.StatusCode)
	}
}

func TestIntegration_RBAC(t *testing.T) {
	p, cleanup := setupTestPlugin(t)
	defer cleanup()

	handler := p.setupRoutes()
	server := httptest.NewServer(handler)
	defer server.Close()
	client := server.Client()

	// 1. Login as Admin
	loginReq := model.LoginRequest{Username: "admin", Password: "admin123"}
	body, _ := json.Marshal(loginReq)
	resp, _ := client.Post(server.URL+"/admin/auth/login", "application/json", bytes.NewBuffer(body))
	var adminLoginResp model.LoginResponse
	json.NewDecoder(resp.Body).Decode(&adminLoginResp)
	adminToken := adminLoginResp.Token
	resp.Body.Close()

	// 2. Create Viewer User via API (Admin Only)
	createReq := model.CreateUserRequest{
		Username: "viewer",
		Password: "viewer123",
		Role:     model.RoleViewer,
	}
	body, _ = json.Marshal(createReq)
	req, _ := http.NewRequest("POST", server.URL+"/admin/users", bytes.NewBuffer(body))
	req.Header.Set("Authorization", "Bearer "+adminToken)
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated {
		t.Errorf("failed to create user: status %d", resp.StatusCode)
	}

	// 3. Login as Viewer
	loginReq = model.LoginRequest{Username: "viewer", Password: "viewer123"}
	body, _ = json.Marshal(loginReq)
	resp, _ = client.Post(server.URL+"/admin/auth/login", "application/json", bytes.NewBuffer(body))
	var viewerLoginResp model.LoginResponse
	json.NewDecoder(resp.Body).Decode(&viewerLoginResp)
	viewerToken := viewerLoginResp.Token
	resp.Body.Close()

	// 4. Try to Create User as Viewer (Should Fail - 403)
	body, _ = json.Marshal(createReq)
	req, _ = http.NewRequest("POST", server.URL+"/admin/users", bytes.NewBuffer(body))
	req.Header.Set("Authorization", "Bearer "+viewerToken)
	req.Header.Set("Content-Type", "application/json")

	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("viewer should be forbidden from creating users, got status %d", resp.StatusCode)
	}

	// 5. Try to Access Sessions (Viewer Allowed)
	req, _ = http.NewRequest("GET", server.URL+"/admin/sessions", nil)
	req.Header.Set("Authorization", "Bearer "+viewerToken)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Errorf("viewer should be able to list sessions, got status %d", resp.StatusCode)
	}
}

func TestIntegration_Unauth(t *testing.T) {
	p, cleanup := setupTestPlugin(t)
	defer cleanup()

	handler := p.setupRoutes()
	server := httptest.NewServer(handler)
	defer server.Close()
	client := server.Client()

	// Try to access protected resource without token
	req, _ := http.NewRequest("GET", server.URL+"/admin/auth/me", nil)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()

	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("expected 401 unauth, got %d", resp.StatusCode)
	}
}
