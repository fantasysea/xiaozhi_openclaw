# Design Document - Admin System

## Architecture Overview

```
┌─────────────────────────────────────────────────────────────────┐
│                        Main Process                              │
│  ┌─────────────────┐    ┌─────────────────────────────────────┐ │
│  │   Main Server   │    │         Admin System (Plugin)       │ │
│  │   (Port 8000)   │    │           (Port 8001)               │ │
│  │                 │    │  ┌─────────┐  ┌─────────────────┐   │ │
│  │  ┌───────────┐  │    │  │  HTTP   │  │   SQLite Store  │   │ │
│  │  │ WebSocket │  │    │  │ Server  │  │  (admin.db)     │   │ │
│  │  │  Handler  │  │    │  └────┬────┘  └────────┬────────┘   │ │
│  │  └─────┬─────┘  │    │       │                │            │ │
│  │        │        │    │  ┌────┴────────────────┴────┐       │ │
│  │  ┌─────┴─────┐  │    │  │      Admin Service       │       │ │
│  │  │  Session  │──┼────┼──│  - Auth / User / Role    │       │ │
│  │  │  Manager  │  │    │  │  - Session Monitor       │       │ │
│  │  └─────┬─────┘  │    │  │  - Stats Aggregator      │       │ │
│  │        │        │    │  └────────────┬─────────────┘       │ │
│  │  ┌─────┴─────┐  │    │               │                     │ │
│  │  │  Event    │──┼────┼───────────────┘                     │ │
│  │  │   Bus     │  │    │         (Subscribe)                 │ │
│  │  └───────────┘  │    └─────────────────────────────────────┘ │
│  └─────────────────┘                                            │
└─────────────────────────────────────────────────────────────────┘
```

## Design Decisions

### 1. 插拔式架构实现

**决策**: 使用接口注入 + 环境变量控制

**原因**: 
- 主服务通过接口与管理系统交互，不直接依赖具体实现
- `ADMIN_ENABLED=false` 时注入空实现（NoopEventBus）
- 管理系统代码可以完全不编译进二进制（使用 build tags）

**实现方式**:
```go
// 事件总线接口 - 主服务只依赖这个接口
type EventBus interface {
    Publish(event Event)
    Subscribe(handler EventHandler) func()
}

// 空实现 - ADMIN_ENABLED=false 时使用
type NoopEventBus struct{}
func (n *NoopEventBus) Publish(event Event) {}
func (n *NoopEventBus) Subscribe(handler EventHandler) func() { return func(){} }
```

### 2. 故障隔离策略

**决策**: 独立 goroutine + recover + 带缓冲 channel

**实现要点**:
- Admin HTTP Server 在独立 goroutine 运行
- 所有 HTTP handler 使用 recover middleware
- EventBus 使用 buffered channel (容量 1000)
- channel 满时丢弃事件，不阻塞主服务


### 3. 数据存储策略

**决策**: SQLite 持久化 + 内存缓存

**原因**:
- SQLite 嵌入式，无需外部依赖
- 实时会话数据存内存（从 SessionManager 读取）
- 统计数据、用户信息、审计日志存 SQLite

### 4. 认证方案

**决策**: JWT + bcrypt

**原因**:
- JWT 无状态，适合单机部署
- bcrypt 安全性高，自带盐值
- Token 黑名单存内存（重启后失效可接受）

---

## Component Interfaces

### EventBus Interface

```go
package admin

// Event 事件类型
type EventType string

const (
    EventDeviceConnected    EventType = "device.connected"
    EventDeviceDisconnected EventType = "device.disconnected"
    EventSessionCreated     EventType = "session.created"
    EventSessionEnded       EventType = "session.ended"
    EventChatCompleted      EventType = "chat.completed"
)

// Event 事件结构
type Event struct {
    Type      EventType              `json:"type"`
    Timestamp time.Time              `json:"timestamp"`
    SessionID string                 `json:"session_id,omitempty"`
    DeviceID  string                 `json:"device_id,omitempty"`
    ClientIP  string                 `json:"client_ip,omitempty"`
    Data      map[string]interface{} `json:"data,omitempty"`
}

// EventHandler 事件处理函数
type EventHandler func(event Event)

// EventBus 事件总线接口
type EventBus interface {
    // Publish 发布事件（非阻塞）
    Publish(event Event)
    // Subscribe 订阅事件，返回取消订阅函数
    Subscribe(handler EventHandler) func()
    // Close 关闭事件总线
    Close()
}
```

### AdminPlugin Interface

```go
package admin

// Plugin 管理系统插件接口
type Plugin interface {
    // Start 启动管理系统
    Start() error
    // Stop 停止管理系统
    Stop(ctx context.Context) error
    // GetEventBus 获取事件总线（供主服务发布事件）
    GetEventBus() EventBus
    // IsRunning 检查是否运行中
    IsRunning() bool
}

// SessionProvider 会话数据提供者接口（主服务实现）
type SessionProvider interface {
    // GetAllSessions 获取所有活跃会话
    GetAllSessions() []SessionInfo
    // GetSession 获取指定会话
    GetSession(sessionID string) (*SessionInfo, bool)
    // DisconnectSession 断开指定会话
    DisconnectSession(sessionID string) error
}

// SessionInfo 会话信息（用于管理系统展示）
type SessionInfo struct {
    ID           string    `json:"id"`
    DeviceID     string    `json:"device_id"`
    ClientID     string    `json:"client_id"`
    ClientIP     string    `json:"client_ip"`
    State        string    `json:"state"`
    CreatedAt    time.Time `json:"created_at"`
    LastActiveAt time.Time `json:"last_active_at"`
}
```

---

## Data Models

### SQLite Schema

```sql
-- 用户表
CREATE TABLE IF NOT EXISTS users (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    username      TEXT UNIQUE NOT NULL,
    password_hash TEXT NOT NULL,
    role          TEXT NOT NULL DEFAULT 'viewer',  -- admin, operator, viewer
    created_at    DATETIME DEFAULT CURRENT_TIMESTAMP,
    updated_at    DATETIME DEFAULT CURRENT_TIMESTAMP,
    last_login_at DATETIME,
    is_active     INTEGER DEFAULT 1
);

-- 创建默认管理员（密码: admin123）
INSERT OR IGNORE INTO users (username, password_hash, role) 
VALUES ('admin', '$2a$10$...', 'admin');

-- 统计数据表（按小时聚合）
CREATE TABLE IF NOT EXISTS stats_hourly (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    hour            DATETIME NOT NULL,  -- 精确到小时 (2024-01-01 14:00:00)
    connections     INTEGER DEFAULT 0,  -- 新连接数
    disconnections  INTEGER DEFAULT 0,  -- 断开数
    chats           INTEGER DEFAULT 0,  -- 对话数
    unique_devices  INTEGER DEFAULT 0,  -- 独立设备数
    created_at      DATETIME DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(hour)
);

-- 统计数据表（按天聚合）
CREATE TABLE IF NOT EXISTS stats_daily (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    date            DATE NOT NULL,      -- 日期 (2024-01-01)
    connections     INTEGER DEFAULT 0,
    disconnections  INTEGER DEFAULT 0,
    chats           INTEGER DEFAULT 0,
    unique_devices  INTEGER DEFAULT 0,
    peak_concurrent INTEGER DEFAULT 0,  -- 峰值并发
    created_at      DATETIME DEFAULT CURRENT_TIMESTAMP,
    UNIQUE(date)
);

-- 告警表
CREATE TABLE IF NOT EXISTS alerts (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    type TEXT NOT NULL,
    title TEXT NOT NULL,
    description TEXT,
    status TEXT NOT NULL DEFAULT 'new',
    severity TEXT NOT NULL DEFAULT 'medium',
    target TEXT,
    data TEXT,
    created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
    resolved_at DATETIME
);

-- 操作审计日志表
CREATE TABLE IF NOT EXISTS audit_logs (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    user_id     INTEGER REFERENCES users(id),
    username    TEXT NOT NULL,
    action      TEXT NOT NULL,  -- login, logout, disconnect_session, ban_ip, etc.
    target      TEXT,           -- 操作目标（session_id, ip, user_id 等）
    details     TEXT,           -- JSON 格式的详细信息
    client_ip   TEXT,
    created_at  DATETIME DEFAULT CURRENT_TIMESTAMP
);

-- 索引
CREATE INDEX IF NOT EXISTS idx_stats_hourly_hour ON stats_hourly(hour);
CREATE INDEX IF NOT EXISTS idx_stats_daily_date ON stats_daily(date);
CREATE INDEX IF NOT EXISTS idx_alerts_status ON alerts(status);
CREATE INDEX IF NOT EXISTS idx_alerts_type ON alerts(type);
CREATE INDEX IF NOT EXISTS idx_alerts_severity ON alerts(severity);
CREATE INDEX IF NOT EXISTS idx_alerts_created_at ON alerts(created_at);
CREATE INDEX IF NOT EXISTS idx_audit_logs_created ON audit_logs(created_at);
CREATE INDEX IF NOT EXISTS idx_audit_logs_user ON audit_logs(user_id);
```


---

## API Specifications

### Authentication APIs

#### POST /admin/auth/login
登录获取 Token

**Request:**
```json
{
    "username": "admin",
    "password": "admin123"
}
```

**Response (200):**
```json
{
    "token": "eyJhbGciOiJIUzI1NiIs...",
    "expires_at": "2024-01-02T10:00:00Z",
    "user": {
        "id": 1,
        "username": "admin",
        "role": "admin"
    }
}
```

**Response (401):**
```json
{
    "error": "invalid credentials"
}
```

#### POST /admin/auth/logout
登出（使 Token 失效）

**Headers:** `Authorization: Bearer <token>`

**Response (200):**
```json
{
    "message": "logged out successfully"
}
```

#### GET /admin/auth/me
获取当前用户信息

**Headers:** `Authorization: Bearer <token>`

**Response (200):**
```json
{
    "id": 1,
    "username": "admin",
    "role": "admin",
    "last_login_at": "2024-01-01T10:00:00Z"
}
```

#### PUT /admin/auth/password
修改密码

**Headers:** `Authorization: Bearer <token>`

**Request:**
```json
{
    "old_password": "admin123",
    "new_password": "newpassword"
}
```

**Response (200):**
```json
{
    "message": "password changed successfully"
}
```

---

### User Management APIs (admin only)

#### GET /admin/users
获取用户列表

**Headers:** `Authorization: Bearer <token>`

**Response (200):**
```json
{
    "users": [
        {
            "id": 1,
            "username": "admin",
            "role": "admin",
            "is_active": true,
            "created_at": "2024-01-01T00:00:00Z",
            "last_login_at": "2024-01-01T10:00:00Z"
        }
    ]
}
```

#### POST /admin/users
创建用户

**Request:**
```json
{
    "username": "operator1",
    "password": "password123",
    "role": "operator"
}
```

**Response (201):**
```json
{
    "id": 2,
    "username": "operator1",
    "role": "operator"
}
```

#### PUT /admin/users/:id
更新用户

**Request:**
```json
{
    "role": "viewer",
    "is_active": false
}
```

#### DELETE /admin/users/:id
删除用户

**Response (200):**
```json
{
    "message": "user deleted"
}
```

---

### Session Monitoring APIs (viewer+)

#### GET /admin/sessions
获取活跃会话列表

**Query Parameters:**
- `page`: 页码 (default: 1)
- `limit`: 每页数量 (default: 20, max: 100)
- `device_id`: 按设备ID过滤

**Response (200):**
```json
{
    "total": 150,
    "page": 1,
    "limit": 20,
    "sessions": [
        {
            "id": "uuid-xxx",
            "device_id": "device-001",
            "client_id": "client-001",
            "client_ip": "192.168.1.100",
            "state": "listening",
            "created_at": "2024-01-01T10:00:00Z",
            "last_active_at": "2024-01-01T10:05:00Z",
            "idle_seconds": 30
        }
    ]
}
```

#### GET /admin/sessions/:id
获取会话详情

**Response (200):**
```json
{
    "id": "uuid-xxx",
    "device_id": "device-001",
    "client_id": "client-001",
    "client_ip": "192.168.1.100",
    "state": "speaking",
    "protocol_version": 2,
    "created_at": "2024-01-01T10:00:00Z",
    "last_active_at": "2024-01-01T10:05:00Z"
}
```

#### POST /admin/sessions/:id/disconnect (operator+)
断开指定会话

**Response (200):**
```json
{
    "message": "session disconnected"
}
```

---

### Statistics APIs (viewer+)

#### GET /admin/stats
获取实时统计

**Response (200):**
```json
{
    "current_connections": 150,
    "max_connections": 10000,
    "unique_ips": 120,
    "today": {
        "connections": 500,
        "chats": 1200,
        "unique_devices": 300
    }
}
```

#### GET /admin/stats/hourly
获取小时级统计（最近24小时）

**Response (200):**
```json
{
    "data": [
        {
            "hour": "2024-01-01T10:00:00Z",
            "connections": 50,
            "chats": 120,
            "unique_devices": 40
        }
    ]
}
```

#### GET /admin/stats/daily
获取日级统计（最近30天）

**Response (200):**
```json
{
    "data": [
        {
            "date": "2024-01-01",
            "connections": 500,
            "chats": 1200,
            "unique_devices": 300,
            "peak_concurrent": 180
        }
    ]
}
```

---

---

### Alert Management APIs (operator+)

#### GET /admin/alerts
获取告警列表

**Query Parameters:**
- `page`: 页码 (default: 1)
- `limit`: 每页数量 (default: 20, max: 100)
- `status`: 按状态过滤 (new, processing, resolved, ignored)
- `type`: 按类型过滤 (high_connection, abnormal_ip, system_error, threshold)
- `severity`: 按严重性过滤 (low, medium, high, critical)
- `target`: 按目标过滤

**Response (200):**
```json
{
    "alerts": [
        {
            "id": 1,
            "type": "high_connection",
            "title": "高连接数告警",
            "description": "当前连接数已超过阈值",
            "status": "new",
            "severity": "high",
            "target": "connections",
            "data": {
                "current_count": 1000,
                "threshold": 500,
                "max_connections": 2000
            },
            "created_at": "2024-01-01T10:00:00Z",
            "resolved_at": null
        }
    ],
    "pagination": {
        "page": 1,
        "limit": 20,
        "total": 15,
        "pages": 1
    },
    "counts": {
        "new": 5,
        "processing": 3,
        "resolved": 7
    }
}
```

#### GET /admin/alerts/:id
获取单个告警详情

**Response (200):**
```json
{
    "id": 1,
    "type": "high_connection",
    "title": "高连接数告警",
    "description": "当前连接数已超过阈值",
    "status": "new",
    "severity": "high",
    "target": "connections",
    "data": {
        "current_count": 1000,
        "threshold": 500,
        "max_connections": 2000
    },
    "created_at": "2024-01-01T10:00:00Z",
    "resolved_at": null
}
```

#### PUT/PATCH /admin/alerts/:id
更新告警状态

**Request:**
```json
{
    "status": "resolved"
}
```

**Response (200):**
```json
{
    "message": "alert updated successfully"
}
```

### System Monitoring APIs (viewer+)

#### GET /admin/system/stats
获取系统统计信息

**Response (200):**
```json
{
    "cpu": {
        "percent": 15.5,
        "count": 4,
        "model": "Intel(R) Core(TM) i7-8550U CPU @ 1.80GHz"
    },
    "memory": {
        "total": 17179869184,
        "available": 8589934592,
        "used": 8589934592,
        "used_percent": 50.0
    },
    "disk": {
        "total": 512100000000,
        "free": 256000000000,
        "used": 256000000000,
        "used_percent": 50.0,
        "path": "/"
    },
    "process": {
        "pid": 12345,
        "ppid": 1,
        "name": "xiaozhi-server",
        "status": "running",
        "memory_percent": 2.5,
        "cpu_percent": 0.8,
        "num_threads": 10,
        "create_time": 1640995200000
    },
    "uptime": 86400,
    "timestamp": 1640995200
}
```

#### GET /admin/system/health
获取系统健康状态

**Response (200):**
```json
{
    "status": "ok",
    "cpu": {
        "percent": 15.5,
        "healthy": true
    },
    "memory": {
        "used_percent": 50.0,
        "healthy": true
    },
    "disk": {
        "used_percent": 50.0,
        "healthy": true
    },
    "timestamp": 1640995200
}
```

### Data Export APIs (viewer+)

#### POST /admin/export
触发数据导出

**Request:**
```json
{
    "type": "stats",
    "format": "csv",
    "start_date": "2024-01-01T00:00:00Z",
    "end_date": "2024-01-31T23:59:59Z",
    "filter": {
        "user_id": 123
    }
}
```

**Response (200):**
```json
{
    "download_url": "/admin/export/download/stats_20240101_120000.csv",
    "filename": "stats_20240101_120000.csv",
    "file_size": 10240,
    "expires_at": "2024-01-02T12:00:00Z",
    "message": "Export completed successfully"
}
```

#### GET /admin/export/download/:filename
下载导出的文件

**Response:** 文件下载

---

## Directory Structure

```
xiaozhi-server-go/
├── internal/
│   ├── admin/                    # 管理系统模块
│   │   ├── admin.go              # Plugin 实现，启动入口
│   │   ├── config.go             # Admin 配置
│   │   ├── eventbus.go           # EventBus 实现
│   │   ├── eventbus_noop.go      # 空实现
│   │   ├── handler/              # HTTP handlers
│   │   │   ├── auth.go           # 认证相关
│   │   │   ├── user.go           # 用户管理
│   │   │   ├── session.go        # 会话监控
│   │   │   └── stats.go          # 统计数据
│   │   ├── middleware/           # Admin 中间件
│   │   │   ├── auth.go           # JWT 认证
│   │   │   ├── rbac.go           # 角色权限
│   │   │   └── recover.go        # panic 恢复
│   │   ├── service/              # 业务逻辑
│   │   │   ├── auth.go           # 认证服务
│   │   │   ├── user.go           # 用户服务
│   │   │   └── stats.go          # 统计服务
│   │   ├── store/                # 数据存储
│   │   │   ├── sqlite.go         # SQLite 实现
│   │   │   ├── user.go           # 用户存储
│   │   │   ├── stats.go          # 统计存储
│   │   │   └── audit.go          # 审计日志
│   │   └── model/                # 数据模型
│   │       ├── user.go
│   │       ├── stats.go
│   │       └── audit.go
│   ├── server/
│   │   └── server.go             # 添加 EventBus 集成
│   └── session/
│       └── session.go            # 实现 SessionProvider
├── data/
│   └── admin.db                  # SQLite 数据库文件
└── web/                          # 可选的 Web UI
    └── admin/
        ├── index.html
        ├── css/
        └── js/
```

---

## Correctness Properties

### P1: 主服务稳定性
- Admin 系统任何异常不得导致主服务崩溃
- Admin 系统启动失败时主服务正常运行
- EventBus 满时丢弃事件，不阻塞主服务

### P2: 认证安全性
- 所有 API（除 login）必须验证 JWT
- 密码使用 bcrypt 加密存储
- Token 过期后必须重新登录

### P3: 权限控制
- viewer 只能查看数据
- operator 可以执行管理操作
- admin 可以管理用户

### P4: 数据一致性
- 统计数据按时间窗口聚合，不重复计算
- 审计日志不可删除
- 用户删除为软删除（is_active=false）

---

## Configuration

```bash
# Admin System Configuration
ADMIN_ENABLED=true              # 是否启用管理系统
ADMIN_PORT=8001                 # 管理系统端口
ADMIN_JWT_SECRET=your-secret    # JWT 签名密钥（必填）
ADMIN_TOKEN_EXPIRE=24h          # Token 过期时间
ADMIN_DB_PATH=./data/admin.db   # SQLite 数据库路径
ADMIN_UI_ENABLED=true           # 是否启用 Web UI
ADMIN_EXPORT_DIR=./data/export  # 导出文件目录
```
