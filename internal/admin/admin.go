package admin

import (
	"context"
	"fmt"
	"io/fs"
	"net/http"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/handler"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/middleware"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/service"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/store"
	webadmin "github.com/xiaozhi-esp32/xiaozhi-server-go/web/admin"
)

// Plugin 管理系统插件
type Plugin struct {
	cfg        *Config
	logger     *zap.Logger
	httpServer *http.Server
	eventBus   EventBus
	store      *store.Store

	// 服务
	authSvc   *service.AuthService
	userSvc   *service.UserService
	statsSvc  *service.StatsService
	alertSvc  *service.AlertService
	systemSvc *service.SystemService
	exportSvc *service.ExportService
	deviceSvc *service.DeviceService

	// 存储
	userStore   *store.UserStore
	statsStore  *store.StatsStore
	auditStore  *store.AuditStore
	alertStore  *store.AlertStore
	deviceStore *store.DeviceStore

	// 外部依赖
	sessionProvider handler.SessionProvider
	statsProvider   handler.StatsProvider

	running bool
	mu      sync.RWMutex
}

// NewPlugin 创建管理系统插件
func NewPlugin(cfg *Config, logger *zap.Logger) *Plugin {
	return &Plugin{
		cfg:    cfg,
		logger: logger,
	}
}

// SetSessionProvider 设置会话提供者
func (p *Plugin) SetSessionProvider(provider handler.SessionProvider) {
	p.sessionProvider = provider
}

// SetStatsProvider 设置统计提供者
func (p *Plugin) SetStatsProvider(provider handler.StatsProvider) {
	p.statsProvider = provider
	// 同时设置设备服务的连接统计提供者（用于获取实时连接数）
	if p.deviceSvc != nil && provider != nil {
		p.deviceSvc.SetConnectionStatsProvider(provider)
	}
}

// Start 启动管理系统
func (p *Plugin) Start() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.running {
		return nil
	}

	// 初始化存储
	var err error
	p.store, err = store.New(p.cfg.DBPath, p.logger)
	if err != nil {
		return fmt.Errorf("failed to init store: %w", err)
	}

	// 初始化子存储
	db := p.store.DB()
	p.userStore = store.NewUserStore(db)
	p.statsStore = store.NewStatsStore(db)
	p.auditStore = store.NewAuditStore(db)
	p.alertStore = store.NewAlertStore(db)
	p.deviceStore = store.NewDeviceStore(db)

	// 确保告警表存在
	if err := p.alertStore.CreateAlertsTable(); err != nil {
		return fmt.Errorf("failed to create alerts table: %w", err)
	}

	// 初始化服务
	p.authSvc = service.NewAuthService(p.userStore, p.auditStore, p.cfg.JWTSecret, p.cfg.TokenExpire)
	p.userSvc = service.NewUserService(p.userStore, p.auditStore, p.authSvc)
	p.statsSvc = service.NewStatsService(p.statsStore, p.logger)
	p.alertSvc = service.NewAlertService(p.alertStore)
	p.systemSvc = service.NewSystemService()
	p.exportSvc = service.NewExportService(p.statsStore, p.userStore, p.auditStore, p.alertStore, p.sessionProvider, p.cfg.ExportDir)
	p.deviceSvc = service.NewDeviceService(p.deviceStore, p.logger)

	// 设置连接统计提供者（在 deviceSvc 创建后）
	if p.statsProvider != nil {
		p.deviceSvc.SetConnectionStatsProvider(p.statsProvider)
	}

	// 初始化事件总线
	p.eventBus = NewEventBus(p.logger)

	// 订阅事件并转发给统计服务
	p.eventBus.Subscribe(func(event Event) {
		p.statsSvc.HandleEvent(
			service.EventType(event.Type),
			event.Timestamp,
			event.DeviceID,
		)
	})

	// 订阅事件并转发给设备服务
	p.eventBus.Subscribe(func(event Event) {
		switch event.Type {
		case EventDeviceConnected:
			p.deviceSvc.HandleDeviceConnect(event.DeviceID)
		case EventDeviceDisconnected:
			p.deviceSvc.HandleDeviceDisconnect(event.DeviceID)
		case EventChatCompleted:
			p.logger.Debug("device chat completed event",
				zap.String("device_id", event.DeviceID),
				zap.String("event_type", string(event.Type)))
			p.deviceSvc.HandleChat(event.DeviceID, true)
		case EventChatFailed:
			p.logger.Debug("device chat failed event",
				zap.String("device_id", event.DeviceID),
				zap.String("event_type", string(event.Type)))
			p.deviceSvc.HandleChat(event.DeviceID, false)
		}
	})

	// 创建 HTTP 服务器
	mux := p.setupRoutes()
	p.httpServer = &http.Server{
		Addr:         fmt.Sprintf(":%d", p.cfg.Port),
		Handler:      mux,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 30 * time.Second,
	}

	// 启动 HTTP 服务器（在独立 goroutine 中）
	go func() {
		p.logger.Info("admin system starting",
			zap.Int("port", p.cfg.Port),
			zap.String("db_path", p.cfg.DBPath))

		if err := p.httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			p.logger.Error("admin http server error", zap.Error(err))
		}
	}()

	p.running = true
	p.logger.Info("admin system started")
	return nil
}

// setupRoutes 设置路由
func (p *Plugin) setupRoutes() http.Handler {
	mux := http.NewServeMux()

	// 创建 handlers
	authHandler := handler.NewAuthHandler(p.authSvc)
	userHandler := handler.NewUserHandler(p.userSvc)
	sessionHandler := handler.NewSessionHandler(p.sessionProvider, p.auditStore)
	statsHandler := handler.NewStatsHandler(p.statsSvc, p.statsProvider)
	alertHandler := handler.NewAlertHandler(p.alertSvc)
	systemHandler := handler.NewSystemHandler(p.systemSvc)
	exportHandler := handler.NewExportHandler(p.exportSvc, p.cfg.ExportDir)
	auditHandler := handler.NewAuditHandler(p.auditStore)
	deviceHandler := handler.NewDeviceHandler(p.deviceSvc)

	// 认证中间件
	authMw := middleware.Auth(p.authSvc)

	// 公开路由（不需要认证）
	mux.HandleFunc("/admin/auth/login", authHandler.Login)

	// 需要认证的路由
	mux.Handle("/admin/auth/logout", authMw(http.HandlerFunc(authHandler.Logout)))
	mux.Handle("/admin/auth/me", authMw(http.HandlerFunc(authHandler.Me)))
	mux.Handle("/admin/auth/password", authMw(http.HandlerFunc(authHandler.ChangePassword)))

	// 用户管理（需要 admin 权限）
	mux.Handle("/admin/users", authMw(middleware.RequireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			userHandler.List(w, r)
		case http.MethodPost:
			userHandler.Create(w, r)
		default:
			http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		}
	}))))
	mux.Handle("/admin/users/", authMw(middleware.RequireAdmin(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPut:
			userHandler.Update(w, r)
		case http.MethodDelete:
			userHandler.Delete(w, r)
		default:
			http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		}
	}))))

	// 会话监控（需要 viewer 权限）
	mux.Handle("/admin/sessions", authMw(middleware.RequireViewer(http.HandlerFunc(sessionHandler.List))))
	mux.Handle("/admin/sessions/", authMw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 检查是否是 disconnect 操作
		if len(r.URL.Path) > len("/admin/sessions/") && r.URL.Path[len(r.URL.Path)-11:] == "/disconnect" {
			middleware.RequireOperator(http.HandlerFunc(sessionHandler.Disconnect)).ServeHTTP(w, r)
		} else {
			middleware.RequireViewer(http.HandlerFunc(sessionHandler.Get)).ServeHTTP(w, r)
		}
	})))

	// 统计（需要 viewer 权限）
	mux.Handle("/admin/stats", authMw(middleware.RequireViewer(http.HandlerFunc(statsHandler.Realtime))))
	mux.Handle("/admin/stats/hourly", authMw(middleware.RequireViewer(http.HandlerFunc(statsHandler.Hourly))))
	mux.Handle("/admin/stats/daily", authMw(middleware.RequireViewer(http.HandlerFunc(statsHandler.Daily))))

	// 审计日志（仅 admin）
	mux.Handle("/admin/audit", authMw(middleware.RequireAdmin(http.HandlerFunc(auditHandler.List))))

	// 设备管理（需要 viewer 权限）
	mux.Handle("/admin/devices", authMw(middleware.RequireViewer(http.HandlerFunc(deviceHandler.List))))
	mux.Handle("/admin/devices/", authMw(middleware.RequireViewer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			deviceHandler.Get(w, r)
		case http.MethodPut:
			deviceHandler.UpdateOnlineStatus(w, r)
		default:
			http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		}
	}))))

	// 告警管理（需要 operator 权限）
	mux.Handle("/admin/alerts", authMw(middleware.RequireOperator(http.HandlerFunc(alertHandler.List))))
	mux.Handle("/admin/alerts/", authMw(middleware.RequireOperator(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			alertHandler.Get(w, r)
		case http.MethodPut, http.MethodPatch:
			alertHandler.Update(w, r)
		default:
			http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		}
	}))))

	// 系统监控（需要 viewer 权限）
	mux.Handle("/admin/system/stats", authMw(middleware.RequireViewer(http.HandlerFunc(systemHandler.GetStats))))
	mux.Handle("/admin/system/health", authMw(middleware.RequireViewer(http.HandlerFunc(systemHandler.GetHealth))))
	mux.Handle("/admin/system/validate", authMw(middleware.RequireViewer(http.HandlerFunc(systemHandler.ValidateResource))))

	// 数据导出（需要 viewer 权限）
	mux.Handle("/admin/export", authMw(middleware.RequireViewer(http.HandlerFunc(exportHandler.Export))))
	mux.Handle("/admin/export/download/", authMw(middleware.RequireViewer(http.HandlerFunc(exportHandler.Download))))

	// 健康检查
	mux.HandleFunc("/admin/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"status":"ok"}`))
	})

	// 包装 API handler (包括 JSON 中间件)
	var apiHandler http.Handler = mux
	apiHandler = middleware.JSON(apiHandler)

	// Web UI 静态文件服务
	if p.cfg.UIEnabled {
		staticFS, err := fs.Sub(webadmin.StaticFiles, ".")
		if err != nil {
			p.logger.Error("failed to create static file system", zap.Error(err))
		} else {
			fileServer := http.FileServer(http.FS(staticFS))

			// 使用 wrapper 处理路由分发
			rootHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				path := r.URL.Path

				// API 路径 - 使用带 JSON 中间件的 handler
				if strings.HasPrefix(path, "/admin/") {
					apiHandler.ServeHTTP(w, r)
					return
				}

				// 根路径重定向
				if path == "/" {
					http.Redirect(w, r, "/ui/", http.StatusFound)
					return
				}

				// 重定向 /admin 到 /ui/
				if path == "/admin" || path == "/admin/" {
					http.Redirect(w, r, "/ui/", http.StatusFound)
					return
				}

				// 静态文件路径 - 直接服务 (不经过 JSON 中间件)
				if strings.HasPrefix(path, "/ui/") {
					http.StripPrefix("/ui/", fileServer).ServeHTTP(w, r)
					return
				}

				// 其他路径 404
				http.NotFound(w, r)
			})

			// 全局中间件 (CORS, Recover)
			var handler http.Handler = rootHandler
			handler = middleware.CORS(handler)
			handler = middleware.Recover(p.logger)(handler)

			p.logger.Info("admin web UI enabled", zap.String("path", "/ui/"))
			return handler
		}
	}

	// 如果 UI 未启用，只服务 API
	var handler http.Handler = apiHandler
	handler = middleware.CORS(handler)
	handler = middleware.Recover(p.logger)(handler)

	return handler
}

// Stop 停止管理系统
func (p *Plugin) Stop(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.running {
		return nil
	}

	p.logger.Info("admin system stopping")

	// 停止统计服务
	if p.statsSvc != nil {
		p.statsSvc.Stop()
	}

	// 关闭事件总线
	if p.eventBus != nil {
		p.eventBus.Close()
	}

	// 关闭 HTTP 服务器
	if p.httpServer != nil {
		if err := p.httpServer.Shutdown(ctx); err != nil {
			p.logger.Error("failed to shutdown admin http server", zap.Error(err))
		}
	}

	// 关闭存储
	if p.store != nil {
		p.store.Close()
	}

	p.running = false
	p.logger.Info("admin system stopped")
	return nil
}

// GetEventBus 获取事件总线
func (p *Plugin) GetEventBus() EventBus {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.eventBus
}

// IsRunning 检查是否运行中
func (p *Plugin) IsRunning() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.running
}
