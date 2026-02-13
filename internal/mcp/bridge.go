package mcp

import (
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"

	"go.uber.org/zap"

	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/coze"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/protocol"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/internal/session"
	"github.com/xiaozhi-esp32/xiaozhi-server-go/pkg/logger"
)

// Bridge MCP协议桥接器
// 负责将Coze的端插件调用(requires_action)转换为小智的MCP协议
type Bridge struct {
	session      *session.Session
	cozeClient   *coze.Client
	pendingCalls sync.Map // map[int]*PendingCall
	callID       int64
}

// PendingCall 等待中的调用
type PendingCall struct {
	CozeCallID   string // Coze的tool_call_id
	MCPRequestID int    // MCP的请求ID
	ToolName     string
	Arguments    string
}

// JSONRPCRequest JSON-RPC 2.0请求
type JSONRPCRequest struct {
	JSONRPC string      `json:"jsonrpc"`
	Method  string      `json:"method"`
	Params  interface{} `json:"params,omitempty"`
	ID      int         `json:"id"`
}

// JSONRPCResponse JSON-RPC 2.0响应
type JSONRPCResponse struct {
	JSONRPC string           `json:"jsonrpc"`
	Result  *json.RawMessage `json:"result,omitempty"`
	Error   *JSONRPCError    `json:"error,omitempty"`
	ID      int              `json:"id"`
}

// JSONRPCError JSON-RPC错误
type JSONRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// MCPToolCallParams MCP工具调用参数
type MCPToolCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// MCPToolResult MCP工具结果
type MCPToolResult struct {
	Content []MCPContent `json:"content"`
	IsError bool         `json:"isError"`
}

// MCPContent MCP内容
type MCPContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// NewBridge 创建MCP桥接器
func NewBridge(sess *session.Session, cozeClient *coze.Client) *Bridge {
	b := &Bridge{
		session:    sess,
		cozeClient: cozeClient,
	}

	// 设置Coze requires_action回调
	cozeClient.SetOnRequiresAction(b.handleCozeRequiresAction)

	return b
}

// handleCozeRequiresAction 处理Coze的requires_action事件
func (b *Bridge) handleCozeRequiresAction(chatID string, toolCalls []coze.ToolCall) {
	logger.Info("received requires_action from Coze",
		zap.String("chat_id", chatID),
		zap.Int("tool_calls_count", len(toolCalls)))

	// 检查设备是否支持MCP
	if b.session.Features == nil || !b.session.Features.MCP {
		// 设备不支持MCP，返回错误
		logger.Warn("device does not support MCP, returning error")
		var outputs []coze.ToolOutput
		for _, tc := range toolCalls {
			outputs = append(outputs, coze.ToolOutput{
				ToolCallID: tc.ID,
				Output:     `{"error": "device does not support MCP"}`,
			})
		}
		b.cozeClient.SubmitToolOutputs(chatID, outputs)
		return
	}

	// 将Coze的tool_call转换为MCP的tools/call请求
	for _, tc := range toolCalls {
		b.forwardToDevice(chatID, tc)
	}
}

// forwardToDevice 将工具调用转发到设备
func (b *Bridge) forwardToDevice(chatID string, tc coze.ToolCall) {
	// 生成MCP请求ID
	mcpID := int(atomic.AddInt64(&b.callID, 1))

	// 保存待处理的调用
	b.pendingCalls.Store(mcpID, &PendingCall{
		CozeCallID:   tc.ID,
		MCPRequestID: mcpID,
		ToolName:     tc.Function.Name,
		Arguments:    tc.Function.Arguments,
	})

	// 构建MCP请求
	var args json.RawMessage
	if tc.Function.Arguments != "" {
		args = json.RawMessage(tc.Function.Arguments)
	} else {
		args = json.RawMessage("{}")
	}

	mcpRequest := JSONRPCRequest{
		JSONRPC: "2.0",
		Method:  "tools/call",
		Params: MCPToolCallParams{
			Name:      tc.Function.Name,
			Arguments: args,
		},
		ID: mcpID,
	}

	// 构建小智MCP消息
	mcpPayload, _ := json.Marshal(mcpRequest)
	mcpMsg := protocol.XiaozhiMCPMessage{
		XiaozhiBaseMessage: protocol.XiaozhiBaseMessage{
			Type:      protocol.XiaozhiMsgMCP,
			SessionID: b.session.ID,
		},
		Payload: mcpPayload,
	}

	// 发送到设备
	if err := b.session.SendTextToDevice(mcpMsg); err != nil {
		logger.Error("failed to send MCP request to device",
			zap.Error(err),
			zap.String("tool_name", tc.Function.Name))

		// 发送失败，返回错误给Coze
		b.pendingCalls.Delete(mcpID)
		b.cozeClient.SubmitToolOutputs(chatID, []coze.ToolOutput{{
			ToolCallID: tc.ID,
			Output:     `{"error": "failed to send request to device"}`,
		}})
	}

	logger.Debug("forwarded tool call to device",
		zap.String("tool_name", tc.Function.Name),
		zap.Int("mcp_id", mcpID))
}

// HandleDeviceMCPResponse 处理设备的MCP响应
func (b *Bridge) HandleDeviceMCPResponse(payload json.RawMessage) {
	var response JSONRPCResponse
	if err := json.Unmarshal(payload, &response); err != nil {
		logger.Error("failed to parse MCP response", zap.Error(err))
		return
	}

	// 查找对应的待处理调用
	pendingRaw, ok := b.pendingCalls.LoadAndDelete(response.ID)
	if !ok {
		logger.Warn("received MCP response for unknown request",
			zap.Int("id", response.ID))
		return
	}

	pending := pendingRaw.(*PendingCall)
	logger.Debug("received MCP response from device",
		zap.String("tool_name", pending.ToolName),
		zap.Int("mcp_id", pending.MCPRequestID))

	// 构建Coze工具输出
	var output string
	if response.Error != nil {
		output = fmt.Sprintf(`{"error": "%s"}`, response.Error.Message)
	} else if response.Result != nil {
		// 解析MCP结果
		var result MCPToolResult
		if err := json.Unmarshal(*response.Result, &result); err == nil {
			// 提取文本内容
			if len(result.Content) > 0 {
				output = result.Content[0].Text
			} else {
				output = string(*response.Result)
			}
		} else {
			output = string(*response.Result)
		}
	} else {
		output = `{"result": "success"}`
	}

	// 提交工具输出到Coze
	chatID := b.cozeClient.GetChatID()
	if err := b.cozeClient.SubmitToolOutputs(chatID, []coze.ToolOutput{{
		ToolCallID: pending.CozeCallID,
		Output:     output,
	}}); err != nil {
		logger.Error("failed to submit tool output to Coze",
			zap.Error(err),
			zap.String("tool_name", pending.ToolName))
	}
}

// SendMCPInitialize 发送MCP初始化请求到设备
func (b *Bridge) SendMCPInitialize() error {
	mcpID := int(atomic.AddInt64(&b.callID, 1))

	mcpRequest := JSONRPCRequest{
		JSONRPC: "2.0",
		Method:  "initialize",
		Params: map[string]interface{}{
			"capabilities": map[string]interface{}{},
		},
		ID: mcpID,
	}

	mcpPayload, _ := json.Marshal(mcpRequest)
	mcpMsg := protocol.XiaozhiMCPMessage{
		XiaozhiBaseMessage: protocol.XiaozhiBaseMessage{
			Type:      protocol.XiaozhiMsgMCP,
			SessionID: b.session.ID,
		},
		Payload: mcpPayload,
	}

	return b.session.SendTextToDevice(mcpMsg)
}

// SendMCPToolsList 请求设备工具列表
func (b *Bridge) SendMCPToolsList() error {
	mcpID := int(atomic.AddInt64(&b.callID, 1))

	mcpRequest := JSONRPCRequest{
		JSONRPC: "2.0",
		Method:  "tools/list",
		Params: map[string]interface{}{
			"cursor": "",
		},
		ID: mcpID,
	}

	mcpPayload, _ := json.Marshal(mcpRequest)
	mcpMsg := protocol.XiaozhiMCPMessage{
		XiaozhiBaseMessage: protocol.XiaozhiBaseMessage{
			Type:      protocol.XiaozhiMsgMCP,
			SessionID: b.session.ID,
		},
		Payload: mcpPayload,
	}

	return b.session.SendTextToDevice(mcpMsg)
}
