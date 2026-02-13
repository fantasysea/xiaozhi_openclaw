# Implementation Tasks - Admin System

## Task 1: 基础架构搭建

### 1.1 创建 Admin 模块目录结构
- [x] 创建 `internal/admin/` 目录
- [x] 创建子目录: `handler/`, `middleware/`, `service/`, `store/`, `model/`

### 1.2 实现 Admin 配置
- [x] 创建 `internal/admin/config.go`
- [x] 定义 AdminConfig 结构体
- [x] 从环境变量加载配置
- [x] 在 `internal/config/config.go` 中集成 AdminConfig

### 1.3 实现 EventBus
- [x] 创建 `internal/admin/eventbus.go` - 完整实现
- [x] 创建 `internal/admin/eventbus_noop.go` - 空实现
- [x] 定义 Event 类型和 EventHandler
- [x] 实现带缓冲 channel 的发布/订阅

---

## Task 2: SQLite 存储层

### 2.1 SQLite 初始化
- [x] 创建 `internal/admin/store/sqlite.go`
- [x] 实现数据库连接和初始化
- [x] 自动创建表结构
- [x] 创建默认管理员账户

### 2.2 用户存储
- [x] 创建 `internal/admin/store/user.go`
- [x] 实现 CRUD 操作
- [x] 实现按用户名查询

### 2.3 统计存储
- [x] 创建 `internal/admin/store/stats.go`
- [x] 实现小时级统计的增量更新
- [x] 实现日级统计的聚合
- [x] 实现数据清理（保留最近24小时/30天）

### 2.4 审计日志存储
- [x] 创建 `internal/admin/store/audit.go`
- [x] 实现日志写入
- [x] 实现日志查询（分页）

---

## Task 3: 认证与授权

### 3.1 JWT 服务
- [x] 创建 `internal/admin/service/auth.go`
- [x] 实现 Token 生成
- [x] 实现 Token 验证
- [x] 实现 Token 黑名单（内存）

### 3.2 认证中间件
- [x] 创建 `internal/admin/middleware/auth.go`
- [x] 从 Header 提取 Token
- [x] 验证 Token 并注入用户信息到 context

### 3.3 RBAC 中间件
- [x] 创建 `internal/admin/middleware/rbac.go`
- [x] 实现角色权限检查
- [x] 定义各 API 所需权限

---

## Task 4: HTTP Handlers

### 4.1 认证 Handler
- [x] 创建 `internal/admin/handler/auth.go`
- [x] POST /admin/auth/login
- [x] POST /admin/auth/logout
- [x] GET /admin/auth/me
- [x] PUT /admin/auth/password

### 4.2 用户管理 Handler
- [x] 创建 `internal/admin/handler/user.go`
- [x] GET /admin/users
- [x] POST /admin/users
- [x] PUT /admin/users/:id
- [x] DELETE /admin/users/:id

### 4.3 会话监控 Handler
- [x] 创建 `internal/admin/handler/session.go`
- [x] GET /admin/sessions
- [x] GET /admin/sessions/:id
- [x] POST /admin/sessions/:id/disconnect

### 4.4 统计 Handler
- [x] 创建 `internal/admin/handler/stats.go`
- [x] GET /admin/stats
- [x] GET /admin/stats/hourly
- [x] GET /admin/stats/daily

---

## Task 5: Admin Plugin 主入口

### 5.1 Plugin 实现
- [x] 创建 `internal/admin/admin.go`
- [x] 实现 Plugin 接口
- [x] 实现 HTTP Server 启动/停止
- [x] 实现路由注册
- [x] 实现 recover 中间件

### 5.2 统计聚合服务
- [x] 创建 `internal/admin/service/stats.go`
- [x] 订阅 EventBus 事件
- [x] 实时更新统计数据
- [x] 定时聚合到 SQLite

---

## Task 6: 主服务集成

### 6.1 SessionProvider 实现
- [x] 创建 `internal/admin/provider.go` 适配器
- [x] 实现 GetAllSessions 方法
- [x] 实现 DisconnectSession 方法

### 6.2 EventBus 集成
- [x] 在 `internal/server/server.go` 中添加 EventBus 字段
- [x] 在关键节点发布事件:
  - [x] 设备连接 (handleWebSocket)
  - [x] 设备断开 (handleSession defer)

### 6.3 启动集成
- [x] 修改 Server.New() 初始化 Admin
- [x] 根据 ADMIN_ENABLED 决定是否启动 Admin
- [x] Admin 启动失败时记录警告但继续运行

---

## Task 7: 测试

### 7.1 单元测试
- [x] EventBus 测试
- [x] JWT 服务测试
- [x] 用户存储测试
- [ ] 统计存储测试

### 7.2 集成测试
- [ ] 认证流程测试
- [ ] 权限控制测试
- [ ] 会话监控测试

---

## Task 8: 可选 - Web UI

### 8.1 静态文件嵌入
- [x] 创建 `web/admin/` 目录
- [x] 使用 embed 嵌入静态文件
- [x] 配置静态文件服务

### 8.2 基础页面
- [x] 登录页面
- [x] 仪表盘（实时连接数、统计图表）
- [x] 会话列表
- [x] 用户管理（admin）

---

## Implementation Order

建议按以下顺序实现：

1. **Phase 1 - 基础** (Task 1, 2)
   - 目录结构、配置、EventBus、SQLite 存储

2. **Phase 2 - 认证** (Task 3, 4.1)
   - JWT、认证中间件、登录/登出 API

3. **Phase 3 - 核心功能** (Task 4.2-4.4, 5)
   - 用户管理、会话监控、统计
   - Admin Plugin 主入口

4. **Phase 4 - 集成** (Task 6)
   - 主服务集成、EventBus 事件发布

5. **Phase 5 - 测试** (Task 7)
   - 单元测试、集成测试

6. **Phase 6 - UI** (Task 8, 可选)
   - Web UI 开发
