package service

import (
	"time"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/model"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/admin/store"
)

// AlertService 告警服务
type AlertService struct {
	alertStore *store.AlertStore
}

// NewAlertService 创建告警服务
func NewAlertService(alertStore *store.AlertStore) *AlertService {
	return &AlertService{
		alertStore: alertStore,
	}
}

// Create 创建告警
func (s *AlertService) Create(req *model.CreateAlertRequest) (*model.Alert, error) {
	alert := &model.Alert{
		Type:        req.Type,
		Title:       req.Title,
		Description: req.Description,
		Status:      model.AlertStatusNew,
		Severity:    req.Severity,
		Target:      req.Target,
		Data:        req.Data,
		CreatedAt:   time.Now(),
	}

	err := s.alertStore.Create(alert)
	if err != nil {
		return nil, err
	}

	return alert, nil
}

// GetByID 根据ID获取告警
func (s *AlertService) GetByID(id int64) (*model.Alert, error) {
	return s.alertStore.GetByID(id)
}

// List 查询告警列表
func (s *AlertService) List(page, limit int, status, alertType, severity, target *string) ([]*model.Alert, error) {
	return s.alertStore.List(page, limit, status, alertType, severity, target)
}

// UpdateStatus 更新告警状态
func (s *AlertService) UpdateStatus(id int64, status model.AlertStatus) error {
	return s.alertStore.UpdateStatus(id, status)
}

// CountByStatus 按状态统计告警数量
func (s *AlertService) CountByStatus() (map[string]int64, error) {
	return s.alertStore.CountByStatus()
}

// TriggerHighConnectionAlert 触发高连接数告警
func (s *AlertService) TriggerHighConnectionAlert(currentCount, threshold int64, maxConnections int64) error {
	alert := &model.CreateAlertRequest{
		Type:        model.AlertTypeHighConnection,
		Title:       "高连接数告警",
		Description: "当前连接数已超过阈值",
		Severity:    "high",
		Target:      "connections",
		Data: map[string]interface{}{
			"current_count":  currentCount,
			"threshold":      threshold,
			"max_connections": maxConnections,
		},
	}

	_, err := s.Create(alert)
	return err
}

// TriggerAbnormalIPAlert 触发异常IP行为告警
func (s *AlertService) TriggerAbnormalIPAlert(ip, reason string, connectionCount int) error {
	alert := &model.CreateAlertRequest{
		Type:        model.AlertTypeAbnormalIP,
		Title:       "异常IP行为告警",
		Description: "检测到异常IP行为",
		Severity:    "medium",
		Target:      ip,
		Data: map[string]interface{}{
			"reason":           reason,
			"connection_count": connectionCount,
		},
	}

	_, err := s.Create(alert)
	return err
}

// TriggerSystemErrorAlert 触发系统错误告警
func (s *AlertService) TriggerSystemErrorAlert(errorType, errorMessage string) error {
	alert := &model.CreateAlertRequest{
		Type:        model.AlertTypeSystemError,
		Title:       "系统错误告警",
		Description: "检测到系统错误",
		Severity:    "critical",
		Target:      errorType,
		Data: map[string]interface{}{
			"error_message": errorMessage,
		},
	}

	_, err := s.Create(alert)
	return err
}