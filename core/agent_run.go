// agent_run.go: Agent 运行循环、工具调用、选择等待与模型调用。
package core

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// RunAgent 执行一轮薄 Agent：模型决策、调用功能、回灌结果，直到出最终答复。
// seq 为触发消息的会话序号，用于读取服务端历史；无序号时回退本地历史。
func RunAgent(ctx context.Context, convID, userID, prompt string, seq int64) (string, error) {
	return runAgent(ctx, convID, userID, prompt, seq)
}

// runAgent 执行应用 Agent 的通用模型工具循环。
func runAgent(ctx context.Context, convID, userID, prompt string, seq int64) (string, error) {
	cfg := LoadAgentConfig()
	if !cfg.ready() {
		return "", fmt.Errorf("Agent 未配置：请设置 USER_LLM_BASE_URL / USER_LLM_API_KEY / USER_LLM_MODEL")
	}
	if utf8.RuneCountInString(prompt) > agentMaxPromptRunes {
		return "", fmt.Errorf("输入过长，最多 %d 字符", agentMaxPromptRunes)
	}
	appID := appIDForConversation(convID)
	cfg = cfg.ForApp(appID)
	defs, index, _ := buildAgentToolsForApp(userID, appID)
	runtime := newAgentRuntime(cfg)
	msgs := []chatMessage{}
	system := agentSystemPrompt(cfg.SystemForApp(appID), userID)
	if system != "" {
		msgs = append(msgs, chatMessage{Role: "system", Content: system})
	}
	remaining := cfg.MaxContextBytes - agentMessagesBytes(msgs) - len(prompt)
	if remaining < 0 {
		return "", fmt.Errorf("上下文预算不足，请缩短系统提示或输入")
	}
	history := agentContext(ctx, convID, seq, appID)
	msgs = append(msgs, trimAgentHistory(history, remaining)...)
	msgs = append(msgs, chatMessage{Role: "user", Content: prompt})

	turns := cfg.MaxTurns
	if turns <= 0 {
		turns = 6
	}
	maxTools := cfg.MaxTools
	if maxTools <= 0 {
		maxTools = agentDefaultTools
	}
	usedTools := 0
	toolResultBytes := 0
	for i := 0; i < turns; i++ {
		if agentMessagesBytes(msgs) > cfg.MaxContextBytes {
			return "", fmt.Errorf("上下文超过预算，请缩短输入或减少工具输出")
		}
		// 首轮命中实时类意图时强制选择工具，避免模型直接编造实时数据。
		// 工具预算用尽后不再下发工具定义，让模型基于已有结果直接作答。
		callDefs := defs
		choice := ""
		if usedTools >= maxTools {
			callDefs = nil
		} else if i == 0 {
			choice = agentToolChoice(prompt, defs)
		}
		resp, err := runtime.Complete(ctx, msgs, callDefs, choice)
		if err != nil {
			return "", err
		}
		if len(resp.Choices) == 0 {
			return "", fmt.Errorf("模型无响应")
		}
		msg := resp.Choices[0].Message
		if len(msg.ToolCalls) == 0 {
			out := sanitizeAgentReply(msg.Content)
			appendAgentHistory(convID, chatMessage{Role: "user", Content: prompt}, chatMessage{Role: "assistant", Content: out})
			return out, nil
		}
		msgs = append(msgs, msg)
		for _, tc := range msg.ToolCalls {
			if usedTools >= maxTools {
				msgs = append(msgs, chatMessage{Role: "tool", ToolCallID: tc.ID, Content: "工具调用预算已用尽，请直接回答用户。"})
				continue
			}
			usedTools++
			if tc.Function.Name == askChoiceTool {
				out := runAgentAskChoice(ctx, convID, userID, tc.Function.Arguments)
				msgs = append(msgs, chatMessage{Role: "tool", ToolCallID: tc.ID, Content: out})
				continue
			}
			feature := index[tc.Function.Name]
			out := runAgentTool(ctx, feature, tc.Function.Arguments, userID, convID)
			out = truncateAgentToolResult(out)
			out, used := capAgentToolOutput(out, agentToolResultTotalCap-toolResultBytes)
			toolResultBytes += used
			msgs = append(msgs, chatMessage{Role: "tool", ToolCallID: tc.ID, Content: out})
		}
	}
	return "", fmt.Errorf("Agent 超过最大轮次")
}

// agentChoiceWait 记录一次 ask_choice 挂起，用户选择后据此恢复 Agent 对话。
type agentChoiceWait struct {
	ConversationID string
	UserID         string
	Labels         map[string]string
}

var agentChoiceWaits sync.Map

// runAgentAskChoice 发送单选集卡片并挂起，用户选择后由 resumeAgentChoice 恢复。
func runAgentAskChoice(ctx context.Context, convID, userID, rawArgs string) string {
	var req struct {
		Question string `json:"question"`
		Options  []struct {
			ID    string `json:"id"`
			Label string `json:"label"`
		} `json:"options"`
	}
	if err := json.Unmarshal([]byte(rawArgs), &req); err != nil {
		return "参数解析失败：" + err.Error()
	}
	options := make([]map[string]string, 0, len(req.Options))
	labels := make(map[string]string, len(req.Options))
	for _, opt := range req.Options {
		options = append(options, map[string]string{"id": opt.ID, "label": opt.Label})
		labels[opt.ID] = opt.Label
	}
	if err := validateChoice(req.Question, options); err != nil {
		return "选择卡片参数不合法：" + err.Error()
	}
	client, err := appClientForConversation("", convID)
	if err != nil {
		return "即应未连接，无法发送选择卡片: " + err.Error()
	}
	id, err := client.SendChoice(ctx, convID, req.Question, options)
	if err != nil {
		return "发送选择卡片失败：" + err.Error()
	}
	agentChoiceWaits.Store(id, agentChoiceWait{ConversationID: convID, UserID: userID, Labels: labels})
	return "已发送选择卡片 message_id=" + id + "，请等待用户选择，本轮不要再重复提问。"
}

// resumeAgentChoice 在用户选择后异步恢复 Agent，并把最终答复发回会话。
func resumeAgentChoice(choiceMessageID, conversationID, userID string, optionIDs []string) bool {
	v, ok := agentChoiceWaits.Load(choiceMessageID)
	if !ok {
		return false
	}
	w := v.(agentChoiceWait)
	if w.ConversationID != "" && conversationID != "" && w.ConversationID != conversationID {
		return false
	}
	if w.UserID != "" && userID != "" && w.UserID != userID {
		return false
	}
	agentChoiceWaits.Delete(choiceMessageID)
	if w.ConversationID != "" {
		conversationID = w.ConversationID
	}
	if w.UserID != "" {
		userID = w.UserID
	}
	chosen := make([]string, 0, len(optionIDs))
	for _, id := range optionIDs {
		if label, ok := w.Labels[id]; ok && label != "" {
			chosen = append(chosen, label)
		} else {
			chosen = append(chosen, id)
		}
	}
	prompt := "用户已完成选择"
	if len(chosen) > 0 {
		prompt = "用户选择了：" + strings.Join(chosen, "、")
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		out, err := RunAgent(ctx, conversationID, w.UserID, prompt, 0)
		if err != nil {
			GetMyLog().Warn("Agent 处理选择结果失败 conv=%s: %v", conversationID, err)
			return
		}
		client, err := appClientForConversation("", conversationID)
		if err != nil {
			GetMyLog().Warn("Agent 回复选择结果失败 conv=%s: %v", conversationID, err)
			return
		}
		if err := client.SendText(ctx, conversationID, "", out); err != nil {
			GetMyLog().Warn("Agent 回复选择结果失败 conv=%s: %v", conversationID, err)
		}
	}()
	return true
}

// buildArgsForTool 把模型的工具调用参数转换成功能输入字符串。
// 兼容两种形态：`{"args":"..."}` 直传，或按清单声明的命名参数依次取值拼接。
func buildArgsForTool(rawArgs string, params []string) string {
	var envelope struct {
		Args string `json:"args"`
	}
	if json.Unmarshal([]byte(rawArgs), &envelope) == nil && envelope.Args != "" {
		return envelope.Args
	}
	var obj map[string]any
	if json.Unmarshal([]byte(rawArgs), &obj) != nil {
		return rawArgs
	}
	parts := make([]string, 0, len(params))
	for _, p := range params {
		name, _ := splitParam(p)
		if name == "" {
			continue
		}
		if v, ok := obj[name]; ok && v != nil {
			switch val := v.(type) {
			case string:
				if val != "" {
					parts = append(parts, val)
				}
			case float64:
				parts = append(parts, strconv.FormatFloat(val, 'f', -1, 64))
			default:
				parts = append(parts, fmt.Sprintf("%v", val))
			}
		}
	}
	return strings.Join(parts, " ")
}

// runAgentTool 执行一次 Agent 工具调用：先按功能推导参数，再走任务队列（含限流配额），同步等待结果。
func runAgentTool(ctx context.Context, feature, rawArgs, userID, convID string) string {
	if feature == "" {
		return "FAILED: 未知工具"
	}
	appID := appIDForConversation(convID)
	if strings.HasPrefix(feature, mcpRemoteToolPrefix) {
		return runMCPRemoteAgentTool(ctx, feature, rawArgs, userID, convID)
	}
	if strings.HasPrefix(feature, "dingtalk:") {
		if !dingTalkToolAllowed(userID, appID) {
			RecordAuditApp(appID, userID, "dingtalk.tool", strings.TrimPrefix(feature, "dingtalk:"), auditArgsSummary(rawArgs), "拒绝: 无权限或应用未绑定")
			return "FAILED: 无权限使用钉钉工具"
		}
		out := runDingTalkTool(strings.TrimPrefix(feature, "dingtalk:"), rawArgs)
		result := "成功"
		if strings.HasPrefix(out, "FAILED:") {
			result = "失败: " + strings.TrimPrefix(out, "FAILED: ")
		}
		RecordAuditApp(appID, userID, "dingtalk.tool", strings.TrimPrefix(feature, "dingtalk:"), auditArgsSummary(rawArgs), result)
		return out
	}
	params := []string{}
	if fn := functionByTitle(feature); fn != nil {
		params = fn.Params
	}
	args := buildArgsForTool(rawArgs, params)
	t, err := EnqueueTask(Task{
		Feature:        feature,
		Args:           args,
		UserID:         userID,
		ConversationID: convID,
		AppID:          appID,
		Silent:         true,
	})
	if err != nil {
		RecordAuditApp(appID, userID, "agent.tool", feature, args, "拒绝: "+err.Error())
		return "FAILED: 执行被拒绝: " + err.Error()
	}
	// 等待窗口覆盖任务执行上限，并随 Agent 上下文取消，避免任务超时后
	// 把仍在 running 的快照误判为成功结果。
	done := WaitForTaskDoneContext(ctx, t.ID, taskRunTimeout+10*time.Second)
	if done == nil {
		RecordAuditApp(appID, userID, "agent.tool", feature, args, "执行超时")
		return "FAILED: 执行超时\n工具执行超时，请如实告知用户，不要编造结果。"
	}
	if done.Status != taskDone {
		reason := done.Result
		if reason == "" {
			reason = done.Status
		}
		RecordAuditApp(appID, userID, "agent.tool", feature, args, "失败: "+redactSecretText(reason))
		return "FAILED: " + redactSecretText(reason) + "\n工具执行失败，请如实告知用户，不要编造结果。"
	}
	RecordAuditApp(appID, userID, "agent.tool", feature, args, "成功")
	return redactSecretText(done.Result)
}

func callChat(ctx context.Context, cfg AgentConfig, model string, msgs []chatMessage, tools []map[string]any, toolChoice string) (*chatResponse, error) {
	body := map[string]any{"model": model, "messages": msgs}
	if cfg.Temperature > 0 {
		body["temperature"] = cfg.Temperature
	}
	if len(tools) > 0 {
		body["tools"] = tools
		if toolChoice == "" {
			toolChoice = "auto"
		}
		body["tool_choice"] = toolChoice
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if err := validateOutboundURL(base, false); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	timeout := time.Duration(clampInt(cfg.TimeoutSeconds, agentMinTimeout, agentMaxTimeout)) * time.Second
	client := safeOutboundHTTPClient(timeout)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var parsed chatResponse
	if json.Unmarshal(out, &parsed) != nil {
		return nil, fmt.Errorf("模型响应解析失败")
	}
	if parsed.Error != nil && parsed.Error.Message != "" {
		return nil, fmt.Errorf("模型错误: %s", parsed.Error.Message)
	}
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("模型 HTTP %d", resp.StatusCode)
	}
	return &parsed, nil
}
