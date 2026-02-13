package logger

import (
	"regexp"
	"strings"

	"go.uber.org/zap"
)

// 敏感信息正则匹配
var (
	// API Token 模式: pat_xxx, sk-xxx 等
	tokenPattern = regexp.MustCompile(`(pat_|sk-|Bearer\s+)[a-zA-Z0-9_-]+`)
	// 手机号模式
	phonePattern = regexp.MustCompile(`1[3-9]\d{9}`)
	// 邮箱模式
	emailPattern = regexp.MustCompile(`[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}`)
)

// MaskToken 对 token 进行脱敏处理
// 保留前4位和后4位，中间用 *** 替代
func MaskToken(token string) string {
	if len(token) <= 8 {
		return "***"
	}
	return token[:4] + "***" + token[len(token)-4:]
}

// MaskPhone 对手机号进行脱敏处理
// 保留前3位和后4位
func MaskPhone(phone string) string {
	if len(phone) != 11 {
		return phone
	}
	return phone[:3] + "****" + phone[7:]
}

// MaskEmail 对邮箱进行脱敏处理
func MaskEmail(email string) string {
	parts := strings.Split(email, "@")
	if len(parts) != 2 {
		return email
	}
	name := parts[0]
	if len(name) <= 2 {
		return "**@" + parts[1]
	}
	return name[:2] + "***@" + parts[1]
}

// MaskSensitive 自动检测并脱敏敏感信息
func MaskSensitive(s string) string {
	// 脱敏 token
	s = tokenPattern.ReplaceAllStringFunc(s, func(match string) string {
		return MaskToken(match)
	})
	// 脱敏手机号
	s = phonePattern.ReplaceAllStringFunc(s, MaskPhone)
	// 脱敏邮箱
	s = emailPattern.ReplaceAllStringFunc(s, MaskEmail)
	return s
}

// SensitiveString 创建脱敏的字符串字段
func SensitiveString(key, value string) zap.Field {
	return zap.String(key, MaskSensitive(value))
}

// TokenField 创建脱敏的 token 字段
func TokenField(key, token string) zap.Field {
	return zap.String(key, MaskToken(token))
}
