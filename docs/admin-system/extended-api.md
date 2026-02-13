# Extended API Specifications

This document describes the additional API endpoints added to the admin system.

## Alert Management APIs

### GET /admin/alerts
获取告警列表

**Headers:** `Authorization: Bearer <token>`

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

### GET /admin/alerts/:id
获取单个告警详情

**Headers:** `Authorization: Bearer <token>`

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

### PUT/PATCH /admin/alerts/:id
更新告警状态

**Headers:** `Authorization: Bearer <token>`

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

## System Monitoring APIs

### GET /admin/system/stats
获取系统统计信息

**Headers:** `Authorization: Bearer <token>`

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

### GET /admin/system/health
获取系统健康状态

**Headers:** `Authorization: Bearer <token>`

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

### GET /admin/system/validate
验证系统资源是否充足

**Headers:** `Authorization: Bearer <token>`

**Response (200):**
```json
{
    "healthy": true,
    "message": "system resources are sufficient"
}
```

**Response (200) when unhealthy:**
```json
{
    "healthy": false,
    "error": "system resource issues detected: [CPU usage is high: 95.00%]"
}
```

## Data Export APIs

### POST /admin/export
触发数据导出

**Headers:** `Authorization: Bearer <token>`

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

### GET /admin/export/download/:filename
下载导出的文件

**Headers:** `Authorization: Bearer <token>`

**Response:** 文件下载

## Supported Export Types

- `stats`: 统计数据
- `sessions`: 会话数据
- `audit`: 审计日志
- `users`: 用户数据
- `alerts`: 告警数据

## Supported Export Formats

- `csv`: CSV格式
- `json`: JSON格式
- `pdf`: PDF格式 (待实现)

## Required Permissions

- **Alert Management APIs**: operator+ roles
- **System Monitoring APIs**: viewer+ roles
- **Data Export APIs**: viewer+ roles