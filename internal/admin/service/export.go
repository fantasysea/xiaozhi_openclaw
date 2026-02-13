package service

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/model"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/store"
)

// ExportService 导出服务
type ExportService struct {
	statsStore     *store.StatsStore
	userStore      *store.UserStore
	auditStore     *store.AuditStore
	alertStore     *store.AlertStore
	sessionProvider SessionProvider
	exportDir      string
}

// SessionProvider 会话提供者接口（与handler包中的定义一致）
type SessionProvider interface {
	GetAllSessions() []model.SessionInfo
	GetSession(sessionID string) (*model.SessionInfo, bool)
	DisconnectSession(sessionID string) error
}

// NewExportService 创建导出服务
func NewExportService(
	statsStore *store.StatsStore,
	userStore *store.UserStore,
	auditStore *store.AuditStore,
	alertStore *store.AlertStore,
	sessionProvider SessionProvider,
	exportDir string,
) *ExportService {
	return &ExportService{
		statsStore:     statsStore,
		userStore:      userStore,
		auditStore:     auditStore,
		alertStore:     alertStore,
		sessionProvider: sessionProvider,
		exportDir:      exportDir,
	}
}

// Export 执行导出操作
func (s *ExportService) Export(req *model.ExportRequest) (*model.ExportResponse, error) {
	// 确保导出目录存在
	if err := os.MkdirAll(s.exportDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create export directory: %w", err)
	}

	// 生成文件名
	timestamp := time.Now().Format("20060102_150405")
	filename := fmt.Sprintf("%s_%s.%s", string(req.Type), timestamp, string(req.Format))
	filepath := filepath.Join(s.exportDir, filename)

	// 生成导出数据
	var data []byte
	var err error

	switch req.Type {
	case model.ExportTypeStats:
		data, err = s.exportStats(req)
	case model.ExportTypeSessions:
		data, err = s.exportSessions(req)
	case model.ExportTypeAudit:
		data, err = s.exportAudit(req)
	case model.ExportTypeUsers:
		data, err = s.exportUsers(req)
	case model.ExportTypeAlerts:
		data, err = s.exportAlerts(req)
	default:
		return nil, fmt.Errorf("unsupported export type: %s", req.Type)
	}

	if err != nil {
		return nil, fmt.Errorf("failed to generate export data: %w", err)
	}

	// 写入文件
	if err := os.WriteFile(filepath, data, 0644); err != nil {
		return nil, fmt.Errorf("failed to write export file: %w", err)
	}

	// 计算文件大小
	fileInfo, err := os.Stat(filepath)
	if err != nil {
		return nil, fmt.Errorf("failed to get file info: %w", err)
	}

	// 计算过期时间（24小时后）
	expiresAt := time.Now().Add(24 * time.Hour).Format(time.RFC3339)

	return &model.ExportResponse{
		DownloadURL: fmt.Sprintf("/admin/export/download/%s", filename),
		Filename:    filename,
		FileSize:    fileInfo.Size(),
		ExpiresAt:   expiresAt,
		Message:     "Export completed successfully",
	}, nil
}

// exportStats 导出统计数据
func (s *ExportService) exportStats(req *model.ExportRequest) ([]byte, error) {
	var data interface{}

	switch req.Format {
	case model.ExportFormatJSON:
		// 获取所有统计数据
		hourlyStats, err := s.statsStore.GetHourlyStats(24*30) // 最近30天的小时数据
		if err != nil {
			return nil, err
		}
		dailyStats, err := s.statsStore.GetDailyStats(365) // 最近一年的天数据
		if err != nil {
			return nil, err
		}

		data = map[string]interface{}{
			"hourly": hourlyStats,
			"daily":  dailyStats,
		}

		return json.Marshal(data)

	case model.ExportFormatCSV:
		// 获取日级统计数据用于CSV导出
		dailyStats, err := s.statsStore.GetDailyStats(365)
		if err != nil {
			return nil, err
		}

		var buf bytes.Buffer
		writer := csv.NewWriter(&buf)

		// 写入CSV头部
		header := []string{"Date", "Connections", "Disconnections", "Chats", "UniqueDevices", "PeakConcurrent", "CreatedAt"}
		if err := writer.Write(header); err != nil {
			return nil, err
		}

		// 写入数据行
		for _, stat := range dailyStats {
			row := []string{
				stat.Date.Format("2006-01-02"),
				strconv.FormatInt(stat.Connections, 10),
				strconv.FormatInt(stat.Disconnections, 10),
				strconv.FormatInt(stat.Chats, 10),
				strconv.FormatInt(stat.UniqueDevices, 10),
				strconv.FormatInt(stat.PeakConcurrent, 10),
				stat.CreatedAt.Format(time.RFC3339),
			}
			if err := writer.Write(row); err != nil {
				return nil, err
			}
		}

		writer.Flush()
		return buf.Bytes(), nil

	default:
		return nil, fmt.Errorf("unsupported format for stats export: %s", req.Format)
	}
}

// exportSessions 导出会话数据
func (s *ExportService) exportSessions(req *model.ExportRequest) ([]byte, error) {
	var data interface{}

	switch req.Format {
	case model.ExportFormatJSON:
		// 获取所有活跃会话
		sessions := s.sessionProvider.GetAllSessions()
		data = sessions

		return json.Marshal(data)

	case model.ExportFormatCSV:
		// 获取所有活跃会话
		sessions := s.sessionProvider.GetAllSessions()

		var buf bytes.Buffer
		writer := csv.NewWriter(&buf)

		// 写入CSV头部
		header := []string{"ID", "DeviceID", "ClientID", "ClientIP", "State", "CreatedAt", "LastActiveAt"}
		if err := writer.Write(header); err != nil {
			return nil, err
		}

		// 写入数据行
		for _, session := range sessions {
			row := []string{
				session.ID,
				session.DeviceID,
				session.ClientID,
				session.ClientIP,
				session.State,
				session.CreatedAt.Format(time.RFC3339),
				session.LastActiveAt.Format(time.RFC3339),
			}
			if err := writer.Write(row); err != nil {
				return nil, err
			}
		}

		writer.Flush()
		return buf.Bytes(), nil

	default:
		return nil, fmt.Errorf("unsupported format for sessions export: %s", req.Format)
	}
}

// exportAudit 导出审计日志
func (s *ExportService) exportAudit(req *model.ExportRequest) ([]byte, error) {
	var data interface{}

	switch req.Format {
	case model.ExportFormatJSON:
		// 获取审计日志（最近1000条）
		logs, _, err := s.auditStore.List(1, 1000)
		if err != nil {
			return nil, err
		}

		data = logs
		return json.Marshal(data)

	case model.ExportFormatCSV:
		// 获取审计日志（最近1000条）
		logs, _, err := s.auditStore.List(1, 1000)
		if err != nil {
			return nil, err
		}

		var buf bytes.Buffer
		writer := csv.NewWriter(&buf)

		// 写入CSV头部
		header := []string{"ID", "Username", "Action", "Target", "Details", "ClientIP", "CreatedAt"}
		if err := writer.Write(header); err != nil {
			return nil, err
		}

		// 写入数据行
		for _, log := range logs {
			detailsStr := ""
			if log.Details != "" {
				detailsStr = log.Details
			}

			row := []string{
				strconv.FormatInt(log.ID, 10),
				log.Username,
				log.Action,
				log.Target,
				detailsStr,
				log.ClientIP,
				log.CreatedAt.Format(time.RFC3339),
			}
			if err := writer.Write(row); err != nil {
				return nil, err
			}
		}

		writer.Flush()
		return buf.Bytes(), nil

	default:
		return nil, fmt.Errorf("unsupported format for audit export: %s", req.Format)
	}
}

// exportUsers 导出用户数据
func (s *ExportService) exportUsers(req *model.ExportRequest) ([]byte, error) {
	var data interface{}

	switch req.Format {
	case model.ExportFormatJSON:
		// 获取所有用户（不包含密码）
		users, err := s.userStore.List()
		if err != nil {
			return nil, err
		}

		// 移除密码字段
		for _, user := range users {
			user.PasswordHash = "" // 不导出密码
		}

		data = users
		return json.Marshal(data)

	case model.ExportFormatCSV:
		// 获取所有用户（不包含密码）
		users, err := s.userStore.List()
		if err != nil {
			return nil, err
		}

		var buf bytes.Buffer
		writer := csv.NewWriter(&buf)

		// 写入CSV头部
		header := []string{"ID", "Username", "Role", "IsActive", "CreatedAt", "UpdatedAt", "LastLoginAt"}
		if err := writer.Write(header); err != nil {
			return nil, err
		}

		// 写入数据行
		for _, user := range users {
			lastLoginStr := ""
			if user.LastLoginAt != nil {
				lastLoginStr = user.LastLoginAt.Format(time.RFC3339)
			}

			row := []string{
				strconv.FormatInt(user.ID, 10),
				user.Username,
				string(user.Role),
				strconv.FormatBool(user.IsActive),
				user.CreatedAt.Format(time.RFC3339),
				user.UpdatedAt.Format(time.RFC3339),
				lastLoginStr,
			}
			if err := writer.Write(row); err != nil {
				return nil, err
			}
		}

		writer.Flush()
		return buf.Bytes(), nil

	default:
		return nil, fmt.Errorf("unsupported format for users export: %s", req.Format)
	}
}

// exportAlerts 导出告警数据
func (s *ExportService) exportAlerts(req *model.ExportRequest) ([]byte, error) {
	var data interface{}

	switch req.Format {
	case model.ExportFormatJSON:
		// 获取告警（最近1000条）
		alerts, err := s.alertStore.List(1, 1000, nil, nil, nil, nil)
		if err != nil {
			return nil, err
		}

		data = alerts
		return json.Marshal(data)

	case model.ExportFormatCSV:
		// 获取告警（最近1000条）
		alerts, err := s.alertStore.List(1, 1000, nil, nil, nil, nil)
		if err != nil {
			return nil, err
		}

		var buf bytes.Buffer
		writer := csv.NewWriter(&buf)

		// 写入CSV头部
		header := []string{"ID", "Type", "Title", "Description", "Status", "Severity", "Target", "Data", "CreatedAt", "ResolvedAt"}
		if err := writer.Write(header); err != nil {
			return nil, err
		}

		// 写入数据行
		for _, alert := range alerts {
			dataStr := ""
			if alert.Data != nil {
				if dataJSON, err := json.Marshal(alert.Data); err == nil {
					dataStr = string(dataJSON)
				}
			}

			resolvedAtStr := ""
			if alert.ResolvedAt != nil {
				resolvedAtStr = alert.ResolvedAt.Format(time.RFC3339)
			}

			row := []string{
				strconv.FormatInt(alert.ID, 10),
				string(alert.Type),
				alert.Title,
				alert.Description,
				string(alert.Status),
				alert.Severity,
				alert.Target,
				dataStr,
				alert.CreatedAt.Format(time.RFC3339),
				resolvedAtStr,
			}
			if err := writer.Write(row); err != nil {
				return nil, err
			}
		}

		writer.Flush()
		return buf.Bytes(), nil

	default:
		return nil, fmt.Errorf("unsupported format for alerts export: %s", req.Format)
	}
}

// GetExportFile 获取导出文件
func (s *ExportService) GetExportFile(filename string) (io.ReadCloser, error) {
	filepath := filepath.Join(s.exportDir, filename)
	return os.Open(filepath)
}

// CleanupOldExports 清理旧的导出文件
func (s *ExportService) CleanupOldExports() error {
	files, err := os.ReadDir(s.exportDir)
	if err != nil {
		return err
	}

	now := time.Now()
	for _, file := range files {
		if !file.IsDir() {
			// 检查文件是否超过24小时
			info, err := file.Info()
			if err != nil {
				continue
			}

			if now.Sub(info.ModTime()) > 24*time.Hour {
				// 删除过期文件
				os.Remove(filepath.Join(s.exportDir, file.Name()))
			}
		}
	}

	return nil
}