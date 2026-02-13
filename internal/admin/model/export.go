package model

// ExportFormat 导出格式
type ExportFormat string

const (
	ExportFormatCSV ExportFormat = "csv"
	ExportFormatJSON ExportFormat = "json"
	ExportFormatPDF ExportFormat = "pdf"
)

// ExportType 导出类型
type ExportType string

const (
	ExportTypeStats    ExportType = "stats"    // 统计数据
	ExportTypeSessions ExportType = "sessions" // 会话数据
	ExportTypeAudit    ExportType = "audit"    // 审计日志
	ExportTypeUsers    ExportType = "users"    // 用户数据
	ExportTypeAlerts   ExportType = "alerts"   // 告警数据
)

// ExportRequest 导出请求
type ExportRequest struct {
	Type      ExportType    `json:"type"`
	Format    ExportFormat  `json:"format"`
	StartDate *string       `json:"start_date,omitempty"` // RFC3339 格式
	EndDate   *string       `json:"end_date,omitempty"`   // RFC3339 格式
	Filter    interface{}   `json:"filter,omitempty"`     // 特定类型的过滤条件
}

// ExportResponse 导出响应
type ExportResponse struct {
	DownloadURL string `json:"download_url"`
	Filename    string `json:"filename"`
	FileSize    int64  `json:"file_size"`
	ExpiresAt   string `json:"expires_at"` // RFC3339 格式
	Message     string `json:"message"`
}