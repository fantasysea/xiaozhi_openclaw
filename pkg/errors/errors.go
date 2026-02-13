package errors

import (
	"errors"
	"fmt"
)

// 错误类型
var (
	ErrConnectionFailed   = errors.New("connection failed")
	ErrAuthFailed         = errors.New("authentication failed")
	ErrSessionNotFound    = errors.New("session not found")
	ErrSessionClosed      = errors.New("session closed")
	ErrDeviceNotConnected = errors.New("device not connected")
	ErrCozeNotConnected   = errors.New("coze not connected")
	ErrMessageParseFailed = errors.New("message parse failed")
	ErrAudioParseFailed   = errors.New("audio parse failed")
	ErrSendFailed         = errors.New("send failed")
	ErrTimeout            = errors.New("timeout")
	ErrMaxConnections     = errors.New("max connections reached")
)

// AppError 应用错误
type AppError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Err     error  `json:"-"`
}

// Error 实现error接口
func (e *AppError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("[%d] %s: %v", e.Code, e.Message, e.Err)
	}
	return fmt.Sprintf("[%d] %s", e.Code, e.Message)
}

// Unwrap 返回内部错误
func (e *AppError) Unwrap() error {
	return e.Err
}

// 错误码
const (
	CodeUnknown            = 10000
	CodeConnectionFailed   = 10001
	CodeAuthFailed         = 10002
	CodeSessionNotFound    = 10003
	CodeSessionClosed      = 10004
	CodeDeviceNotConnected = 10005
	CodeCozeNotConnected   = 10006
	CodeMessageParseFailed = 10007
	CodeAudioParseFailed   = 10008
	CodeSendFailed         = 10009
	CodeTimeout            = 10010
	CodeMaxConnections     = 10011
)

// New 创建新错误
func New(code int, message string, err error) *AppError {
	return &AppError{
		Code:    code,
		Message: message,
		Err:     err,
	}
}

// Wrap 包装错误
func Wrap(err error, message string) *AppError {
	return &AppError{
		Code:    CodeUnknown,
		Message: message,
		Err:     err,
	}
}

// IsConnectionError 检查是否是连接错误
func IsConnectionError(err error) bool {
	var appErr *AppError
	if errors.As(err, &appErr) {
		return appErr.Code == CodeConnectionFailed ||
			appErr.Code == CodeDeviceNotConnected ||
			appErr.Code == CodeCozeNotConnected
	}
	return errors.Is(err, ErrConnectionFailed) ||
		errors.Is(err, ErrDeviceNotConnected) ||
		errors.Is(err, ErrCozeNotConnected)
}

// IsRetryable 检查错误是否可重试
func IsRetryable(err error) bool {
	var appErr *AppError
	if errors.As(err, &appErr) {
		switch appErr.Code {
		case CodeConnectionFailed, CodeTimeout, CodeSendFailed:
			return true
		}
	}
	return errors.Is(err, ErrConnectionFailed) ||
		errors.Is(err, ErrTimeout) ||
		errors.Is(err, ErrSendFailed)
}
