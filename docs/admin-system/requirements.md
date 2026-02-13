# Requirements Document

## Introduction

为 xiaozhi-server-go 设计一个轻量级、插拔式的管理系统。该系统用于监控设备连接、查看会话状态、统计分析等运维功能。核心原则是：不引入外部依赖（除嵌入式 SQLite）、不影响主业务、故障隔离、可热插拔。

## Glossary

- **Admin_System**: 管理系统，提供 HTTP API 和可选的 Web UI，用于运维监控
- **Main_Server**: 主 WebSocket 服务器，处理设备连接和 Coze 通信的核心业务
- **Session**: 设备会话，表示一个 ESP32 设备的连接状态
- **Event_Bus**: 事件总线，用于主服务向管理系统单向推送事件，解耦两个系统
- **SQLite_Store**: SQLite 存储，管理系统的数据存储层，使用嵌入式 SQLite 数据库
- **Plugin**: 插件，管理系统作为可选插件加载，可通过配置启用/禁用
- **User**: 管理系统用户，可登录管理后台进行操作
- **Role**: 用户角色，定义用户的权限级别（admin/operator/viewer）
- **JWT_Token**: JSON Web Token，用于用户认证的令牌

## Requirements

### Requirement 1: 插拔式架构

**User Story:** As a 运维人员, I want 管理系统可以随时启用或禁用, so that 不影响主业务的正常运行。

#### Acceptance Criteria

1. WHEN 环境变量 `ADMIN_ENABLED=false` THEN THE Main_Server SHALL 正常启动且不加载任何管理模块
2. WHEN 环境变量 `ADMIN_ENABLED=true` THEN THE Admin_System SHALL 在独立端口启动 HTTP 服务
3. WHEN Admin_System 启动失败 THEN THE Main_Server SHALL 继续正常运行并记录警告日志
4. WHEN Admin_System 运行时发生 panic THEN THE Main_Server SHALL 不受影响继续处理设备连接
5. THE Admin_System SHALL 通过接口注入方式与 Main_Server 交互，不直接修改核心业务代码

### Requirement 2: 故障隔离

**User Story:** As a 系统管理员, I want 管理系统的任何异常都不影响主服务, so that 保证设备连接的稳定性。

#### Acceptance Criteria

1. THE Admin_System SHALL 在独立的 goroutine 中运行，与主服务隔离
2. WHEN Admin_System 的 HTTP 请求处理发生错误 THEN THE Admin_System SHALL 返回错误响应但不影响其他请求
3. THE Event_Bus SHALL 使用带缓冲的 channel，WHEN 缓冲区满时 SHALL 丢弃事件而非阻塞主服务
4. THE Admin_System SHALL 使用 recover 捕获所有 panic，防止崩溃传播到主服务
5. WHEN Admin_System 停止响应超过 30 秒 THEN THE Main_Server SHALL 自动断开与 Admin_System 的事件推送

### Requirement 3: SQLite 嵌入式存储

**User Story:** As a 部署人员, I want 管理系统使用嵌入式 SQLite, so that 无需额外部署数据库服务。

#### Acceptance Criteria

1. THE SQLite_Store SHALL 使用嵌入式 SQLite 数据库存储用户、权限、统计数据
2. THE SQLite_Store SHALL 在首次启动时自动创建数据库文件和表结构
3. THE SQLite_Store SHALL 支持配置数据库文件路径（默认 ./data/admin.db）
4. WHEN 数据库文件不存在 THEN THE Admin_System SHALL 自动初始化并创建默认管理员账户
5. THE SQLite_Store SHALL 使用连接池管理数据库连接，避免并发问题
6. THE Admin_System SHALL 同时使用内存缓存存储实时会话数据，SQLite 存储持久化数据

### Requirement 4: 事件驱动的数据采集

**User Story:** As a 开发者, I want 管理系统通过事件订阅获取数据, so that 不侵入主业务代码。

#### Acceptance Criteria

1. THE Main_Server SHALL 在关键节点发布事件：设备连接、设备断开、会话创建、会话结束、对话完成
2. THE Event_Bus SHALL 支持多个订阅者，Admin_System 作为可选订阅者
3. WHEN 没有订阅者时 THE Event_Bus SHALL 不执行任何操作（空实现）
4. THE 事件发布 SHALL 是异步非阻塞的，不影响主流程执行时间
5. THE Event_Bus SHALL 提供注册和注销订阅者的方法，支持运行时动态添加/移除

### Requirement 5: 用户认证

**User Story:** As a 管理员, I want 用户需要登录才能访问管理系统, so that 保护系统安全。

#### Acceptance Criteria

1. WHEN 请求 `POST /admin/auth/login` 并提供正确的用户名密码 THEN THE Admin_System SHALL 返回 JWT_Token
2. WHEN 请求 `POST /admin/auth/logout` THEN THE Admin_System SHALL 使当前 Token 失效
3. WHEN 请求 `GET /admin/auth/me` 并携带有效 Token THEN THE Admin_System SHALL 返回当前用户信息
4. WHEN 请求 `PUT /admin/auth/password` THEN THE Admin_System SHALL 允许用户修改自己的密码
5. THE JWT_Token SHALL 包含用户ID、角色、过期时间，默认有效期 24 小时
6. THE Admin_System SHALL 使用 bcrypt 加密存储用户密码
7. WHEN Token 过期或无效 THEN THE Admin_System SHALL 返回 401 状态码

### Requirement 6: 用户管理

**User Story:** As a 管理员, I want 管理系统用户, so that 控制谁可以访问管理后台。

#### Acceptance Criteria

1. WHEN 请求 `GET /admin/users` THEN THE Admin_System SHALL 返回用户列表（仅 admin 角色可访问）
2. WHEN 请求 `POST /admin/users` THEN THE Admin_System SHALL 创建新用户（仅 admin 角色可访问）
3. WHEN 请求 `PUT /admin/users/:id` THEN THE Admin_System SHALL 更新用户信息（仅 admin 角色可访问）
4. WHEN 请求 `DELETE /admin/users/:id` THEN THE Admin_System SHALL 删除用户（仅 admin 角色可访问）
5. THE User SHALL 包含字段：id、username、password_hash、role、created_at、updated_at、last_login_at
6. THE Admin_System SHALL 在首次启动时创建默认管理员账户（admin/admin123），并提示修改密码

### Requirement 7: 角色权限

**User Story:** As a 管理员, I want 不同用户有不同权限, so that 实现最小权限原则。

#### Acceptance Criteria

1. THE Role SHALL 分为三个级别：admin（管理员）、operator（操作员）、viewer（只读）
2. THE admin 角色 SHALL 拥有所有权限：用户管理、系统配置、管理操作、数据查看
3. THE operator 角色 SHALL 拥有：管理操作（断开连接）、数据查看
4. THE viewer 角色 SHALL 仅拥有：数据查看（会话列表、统计数据）
5. WHEN 用户访问无权限的 API THEN THE Admin_System SHALL 返回 403 状态码
6. THE Admin_System SHALL 在每个 API 请求时验证用户角色权限

### Requirement 8: 实时监控 API

**User Story:** As a 运维人员, I want 通过 API 查看实时连接状态, so that 监控系统运行情况。

#### Acceptance Criteria

1. WHEN 请求 `GET /admin/sessions` THEN THE Admin_System SHALL 返回当前所有活跃会话列表（需 viewer 及以上权限）
### Requirement 13: 告警管理
**User Story:** As a 运维人员, I want 系统能够产生和管理告警, so that 及时发现和处理系统异常。

#### Acceptance Criteria

1. WHEN 系统检测到异常情况（如连接数超过阈值）THEN THE Admin_System SHALL 生成告警记录
2. WHEN 请求 `GET /admin/alerts` THEN THE Admin_System SHALL 返回告警列表（需 operator 及以上权限）
3. WHEN 请求 `GET /admin/alerts/:id` THEN THE Admin_System SHALL 返回指定告警详情（需 operator 及以上权限）
4. WHEN 请求 `PUT/PATCH /admin/alerts/:id` THEN THE Admin_System SHALL 更新告警状态（需 operator 及以上权限）
5. THE Alert SHALL 包含字段：id、type、title、description、status、severity、target、data、created_at、resolved_at
6. THE Alert_Type SHALL 包括：high_connection（高连接数）、abnormal_ip（异常IP行为）、system_error（系统错误）、threshold（阈值告警）
7. THE Alert_Status SHALL 包括：new（新建）、processing（处理中）、resolved（已解决）、ignored（已忽略）
8. THE Alert_Severity SHALL 包括：low（低）、medium（中）、high（高）、critical（严重）

### Requirement 14: 系统监控
**User Story:** As a 运维人员, I want 查看系统资源使用情况, so that 了解服务器运行状态。

#### Acceptance Criteria

1. WHEN 请求 `GET /admin/system/stats` THEN THE Admin_System SHALL 返回系统资源统计信息（需 viewer 及以上权限）
2. THE System_Stats SHALL 包含：CPU使用率、内存使用率、磁盘使用率、进程信息、系统运行时间
3. WHEN 请求 `GET /admin/system/health` THEN THE Admin_System SHALL 返回系统健康状态（需 viewer 及以上权限）
4. THE Health_Status SHALL 包含各资源的健康状态判断（如CPU使用率<80%为健康）
5. WHEN 请求 `GET /admin/system/validate` THEN THE Admin_System SHALL 返回系统资源是否充足的验证结果（需 viewer 及以上权限）

### Requirement 15: 数据导出
**User Story:** As a 管理员, I want 导出系统数据, so that 进行离线分析和备份。

#### Acceptance Criteria

1. WHEN 请求 `POST /admin/export` THEN THE Admin_System SHALL 生成指定类型和格式的导出文件（需 viewer 及以上权限）
2. THE Export_Type SHALL 包括：stats（统计数据）、sessions（会话数据）、audit（审计日志）、users（用户数据）、alerts（告警数据）
3. THE Export_Format SHALL 包括：csv、json（pdf格式待实现）
4. WHEN 请求 `GET /admin/export/download/:filename` THEN THE Admin_System SHALL 返回导出的文件（需 viewer 及以上权限）
5. THE Exported_File SHALL 24小时后自动清理，防止占用过多存储空间
6. THE Export_Request SHALL 支持日期范围过滤和自定义筛选条件
7. THE Export_Response SHALL 包含：下载URL、文件名、文件大小、过期时间

### Requirement 9: 统计分析

**User Story:** As a 产品经理, I want 查看使用统计数据, so that 了解产品使用情况。

#### Acceptance Criteria

1. THE Admin_System SHALL 统计：总连接数、当前连接数、今日活跃设备数、总对话次数
2. THE Admin_System SHALL 按小时聚合连接数和对话数，保留最近 24 小时数据
3. THE Admin_System SHALL 按天聚合统计数据，保留最近 30 天数据
4. WHEN 请求 `GET /admin/stats/hourly` THEN THE Admin_System SHALL 返回最近 24 小时的小时级统计（需 viewer 及以上权限）
5. WHEN 请求 `GET /admin/stats/daily` THEN THE Admin_System SHALL 返回最近 30 天的日级统计（需 viewer 及以上权限）

### Requirement 10: 管理操作

**User Story:** As a 运维人员, I want 执行一些管理操作, so that 处理异常情况。

#### Acceptance Criteria

1. WHEN 请求 `POST /admin/sessions/:id/disconnect` THEN THE Admin_System SHALL 断开指定会话（需 operator 及以上权限）
2. THE 管理操作 SHALL 记录操作日志到 SQLite，包含操作时间、操作用户、操作类型、操作参数

### Requirement 11: 可选的 Web UI

**User Story:** As a 运维人员, I want 有一个简单的 Web 界面, so that 更直观地查看系统状态。

#### Acceptance Criteria

1. THE Admin_System SHALL 提供可选的静态 Web UI，通过配置启用
2. WHEN 访问 `/admin/` THEN THE Admin_System SHALL 返回 Web UI 页面
3. THE Web UI SHALL 使用纯静态文件（HTML/CSS/JS），嵌入到二进制中
4. THE Web UI SHALL 展示：登录页面、实时连接数、会话列表、统计图表、用户管理（admin）
5. WHEN `ADMIN_UI_ENABLED=false` THEN THE Admin_System SHALL 不提供 Web UI，仅提供 API

### Requirement 12: 配置管理

**User Story:** As a 部署人员, I want 通过环境变量配置管理系统, so that 灵活控制功能开关。

#### Acceptance Criteria

1. THE Admin_System SHALL 支持以下配置项：
   - `ADMIN_ENABLED`: 是否启用管理系统（默认 false）
   - `ADMIN_PORT`: 管理系统端口（默认 8001）
   - `ADMIN_JWT_SECRET`: JWT 签名密钥（必填，启用时）
   - `ADMIN_UI_ENABLED`: 是否启用 Web UI（默认 true）
   - `ADMIN_DB_PATH`: SQLite 数据库路径（默认 ./data/admin.db）
   - `ADMIN_TOKEN_EXPIRE`: Token 过期时间（默认 24h）
2. WHEN 配置项缺失 THEN THE Admin_System SHALL 使用默认值
3. WHEN `ADMIN_ENABLED=true` 但 `ADMIN_JWT_SECRET` 未设置 THEN THE Admin_System SHALL 自动生成随机密钥并打印警告
4. THE Admin_System SHALL 在启动时打印当前配置（隐藏敏感信息）

### Requirement 13: 告警管理
**User Story:** As a 运维人员, I want 系统能够产生和管理告警, so that 及时发现和处理系统异常。

#### Acceptance Criteria

1. WHEN 系统检测到异常情况（如连接数超过阈值）THEN THE Admin_System SHALL 生成告警记录
2. WHEN 请求 `GET /admin/alerts` THEN THE Admin_System SHALL 返回告警列表（需 operator 及以上权限）
3. WHEN 请求 `GET /admin/alerts/:id` THEN THE Admin_System SHALL 返回指定告警详情（需 operator 及以上权限）
4. WHEN 请求 `PUT/PATCH /admin/alerts/:id` THEN THE Admin_System SHALL 更新告警状态（需 operator 及以上权限）
5. THE Alert SHALL 包含字段：id、type、title、description、status、severity、target、data、created_at、resolved_at
6. THE Alert_Type SHALL 包括：high_connection（高连接数）、abnormal_ip（异常IP行为）、system_error（系统错误）、threshold（阈值告警）
7. THE Alert_Status SHALL 包括：new（新建）、processing（处理中）、resolved（已解决）、ignored（已忽略）
8. THE Alert_Severity SHALL 包括：low（低）、medium（中）、high（高）、critical（严重）

### Requirement 14: 系统监控
**User Story:** As a 运维人员, I want 查看系统资源使用情况, so that 了解服务器运行状态。

#### Acceptance Criteria

1. WHEN 请求 `GET /admin/system/stats` THEN THE Admin_System SHALL 返回系统资源统计信息（需 viewer 及以上权限）
2. THE System_Stats SHALL 包含：CPU使用率、内存使用率、磁盘使用率、进程信息、系统运行时间
3. WHEN 请求 `GET /admin/system/health` THEN THE Admin_System SHALL 返回系统健康状态（需 viewer 及以上权限）
4. THE Health_Status SHALL 包含各资源的健康状态判断（如CPU使用率<80%为健康）
5. WHEN 请求 `GET /admin/system/validate` THEN THE Admin_System SHALL 返回系统资源是否充足的验证结果（需 viewer 及以上权限）

### Requirement 15: 数据导出
**User Story:** As a 管理员, I want 导出系统数据, so that 进行离线分析和备份。

#### Acceptance Criteria

1. WHEN 请求 `POST /admin/export` THEN THE Admin_System SHALL 生成指定类型和格式的导出文件（需 viewer 及以上权限）
2. THE Export_Type SHALL 包括：stats（统计数据）、sessions（会话数据）、audit（审计日志）、users（用户数据）、alerts（告警数据）
3. THE Export_Format SHALL 包括：csv、json（pdf格式待实现）
4. WHEN 请求 `GET /admin/export/download/:filename` THEN THE Admin_System SHALL 返回导出的文件（需 viewer 及以上权限）
5. THE Exported_File SHALL 24小时后自动清理，防止占用过多存储空间
6. THE Export_Request SHALL 支持日期范围过滤和自定义筛选条件
7. THE Export_Response SHALL 包含：下载URL、文件名、文件大小、过期时间
