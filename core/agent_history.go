// agent_history.go: Agent 历史消息、裁剪、上下文与服务端历史加载。
package core

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"
)

type chatMessage struct {
	Role       string         `json:"role"`
	Content    string         `json:"content"`
	ToolCalls  []chatToolCall `json:"tool_calls,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
}

type chatToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type chatResponse struct {
	Choices []struct {
		Message chatMessage `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// agentHistory 保存每个会话的短上下文，按会话落盘并限容，避免无限增长与重启丢失。
const (
	agentHistKeyPrefix = "agent_hist_"
	agentMaxConvs      = 256
	agentMaxMsgLen     = 4000
)

var agentHistory = struct {
	sync.Mutex
	items map[string][]chatMessage
	order []string
}{items: map[string][]chatMessage{}}

func agentHistKey(convID string) string { return agentHistKeyPrefix + convID }

func trimAgentMessage(m chatMessage) chatMessage {
	if len(m.Content) > agentMaxMsgLen {
		m.Content = m.Content[:agentMaxMsgLen]
	}
	for i := range m.ToolCalls {
		if len(m.ToolCalls[i].Function.Arguments) > agentMaxMsgLen {
			m.ToolCalls[i].Function.Arguments = m.ToolCalls[i].Function.Arguments[:agentMaxMsgLen]
		}
	}
	return m
}

func loadAgentHistory(convID string) []chatMessage {
	if BucketApp == nil {
		return nil
	}
	raw := BucketApp.GetString(agentHistKey(convID))
	if raw == "" {
		return nil
	}
	var list []chatMessage
	if json.Unmarshal([]byte(raw), &list) != nil {
		return nil
	}
	return list
}

func getAgentHistory(convID string) []chatMessage {
	if convID == "" {
		return nil
	}
	agentHistory.Lock()
	list, ok := agentHistory.items[convID]
	if !ok {
		list = loadAgentHistory(convID)
		if list != nil {
			agentHistory.items[convID] = list
			agentHistory.order = append(agentHistory.order, convID)
		}
	} else {
		touchAgentConvLocked(convID)
	}
	cp := append([]chatMessage(nil), list...)
	agentHistory.Unlock()
	return cp
}

// touchAgentConvLocked 把会话移到 LRU 队尾，保证淘汰的是最久未用而非最早创建。
func touchAgentConvLocked(convID string) {
	for i, id := range agentHistory.order {
		if id != convID {
			continue
		}
		if i == len(agentHistory.order)-1 {
			return
		}
		agentHistory.order = append(agentHistory.order[:i], agentHistory.order[i+1:]...)
		agentHistory.order = append(agentHistory.order, convID)
		return
	}
}

func appendAgentHistory(convID string, msgs ...chatMessage) {
	if convID == "" {
		return
	}
	agentHistory.Lock()
	list, ok := agentHistory.items[convID]
	if !ok {
		list = loadAgentHistory(convID)
		if list == nil {
			list = []chatMessage{}
		}
		agentHistory.items[convID] = list
		agentHistory.order = append(agentHistory.order, convID)
	} else {
		touchAgentConvLocked(convID)
	}
	limit := LoadAgentConfig().MaxHistory
	if limit <= 0 {
		limit = 12
	}
	for _, m := range msgs {
		list = append(list, trimAgentMessage(m))
	}
	if len(list) > limit {
		list = append([]chatMessage(nil), list[len(list)-limit:]...)
	}
	agentHistory.items[convID] = list
	evictAgentConvsLocked()
	saveAgentHistoryLocked(convID, list)
	agentHistory.Unlock()
}

func saveAgentHistoryLocked(convID string, list []chatMessage) {
	if BucketApp == nil {
		return
	}
	raw, err := json.Marshal(list)
	if err != nil {
		return
	}
	BucketApp.Set(agentHistKey(convID), string(raw))
}

// evictAgentConvsLocked 在内存会话数超限时淘汰最久未用的会话，并清理对应持久层。
func evictAgentConvsLocked() {
	for len(agentHistory.order) > agentMaxConvs {
		oldest := agentHistory.order[0]
		agentHistory.order = agentHistory.order[1:]
		delete(agentHistory.items, oldest)
		if BucketApp != nil {
			BucketApp.Delete(agentHistKey(oldest))
		}
	}
}

// deleteAgentHistory 清除指定会话的内存与落盘历史，供应用删除级联清理。
func deleteAgentHistory(convID string) { resetAgentHistory(convID) }

func resetAgentHistory(convID string) {
	if convID == "" {
		return
	}
	agentHistory.Lock()
	delete(agentHistory.items, convID)
	out := agentHistory.order[:0]
	for _, c := range agentHistory.order {
		if c != convID {
			out = append(out, c)
		}
	}
	agentHistory.order = out
	if BucketApp != nil {
		BucketApp.Delete(agentHistKey(convID))
	}
	agentHistory.Unlock()
}

// loadServerHistory 读取服务端会话历史作为 Agent 上下文；seq 缺失或读取失败时返回 nil，
// 由本地历史回退。当前消息（seq）作为 prompt 单独传入，故从历史中剔除以免重复。
func loadServerHistory(ctx context.Context, convID string, seq int64, appID string) []chatMessage {
	if convID == "" || seq <= 0 {
		return nil
	}
	client := clientForConv(convID)
	if client == nil {
		return nil
	}
	limit := LoadAgentConfig().MaxHistory
	if limit <= 0 {
		limit = 30
	}
	if limit > 100 {
		limit = 100
	}
	msgs, err := client.ListMessages(ctx, convID, seq, limit)
	if err != nil {
		GetMyLog().Debug("读取服务端历史失败 conv=%s seq=%d: %v", convID, seq, err)
		return nil
	}
	return messagesToChatHistory(msgs, strings.TrimSpace(appID), seq)
}

// agentContext 组装 Agent 的既有上下文：优先服务端可见历史，不可用时回退本地短历史。
func agentContext(ctx context.Context, convID string, seq int64, appID string) []chatMessage {
	if h := loadServerHistory(ctx, convID, seq, appID); len(h) > 0 {
		return h
	}
	return getAgentHistory(convID)
}

// agentGroundRule 是每次对话都追加的可信度约束：实时数据先调工具，失败就如实说明。
const agentGroundRule = "回答实时数据前必须先调用工具；工具失败或没有结果时，如实说明无法获取，不要编造数据或图片链接。"

// agentSystemPrompt 把当前用户身份与可信度约束注入系统提示。
// 用户可在控制台自定义 system，身份与约束始终追加在末尾，避免被覆盖。
func agentSystemPrompt(base, userID string) string {
	parts := make([]string, 0, 3)
	if base = strings.TrimSpace(base); base != "" {
		parts = append(parts, base)
	}
	if userID != "" {
		role := "普通用户"
		if privilegedUser(userID) {
			role = "主控权限"
		}
		parts = append(parts, "当前用户ID："+userID+"（"+role+"）")
	}
	parts = append(parts, agentGroundRule)
	return strings.Join(parts, "\n\n")
}

// agentRealtimeKeywords 是实时数据类意图的关键词；命中且存在同名/同描述工具时，
// 首轮强制模型选择工具，减少「不调用工具直接编造数据」的概率。
var agentRealtimeKeywords = []string{
	"天气", "气温", "降雨", "空气质量", "新闻", "热搜", "股价", "股票", "基金",
	"汇率", "油价", "金价", "比分", "赛程", "航班", "快递", "物流", "彩票",
	"限行", "实时", "现在几点", "当前时间",
}

// agentToolChoice 决定本轮 tool_choice：命中实时意图且有对应工具时返回 required。
func agentToolChoice(prompt string, defs []map[string]any) string {
	p := strings.ToLower(prompt)
	hit := ""
	for _, k := range agentRealtimeKeywords {
		if strings.Contains(p, k) {
			hit = k
			break
		}
	}
	if hit == "" {
		return ""
	}
	for _, d := range defs {
		fn, ok := d["function"].(map[string]any)
		if !ok {
			continue
		}
		name := fmt.Sprint(fn["name"])
		desc := fmt.Sprint(fn["description"])
		if strings.Contains(name, hit) || strings.Contains(desc, hit) {
			return "required"
		}
	}
	return ""
}

// agentMarkdownImageRE 匹配 Markdown 图片语法；Agent 未真正发送图片时降级为普通链接。
var agentMarkdownImageRE = regexp.MustCompile(`!\[([^\]]*)\]\(([^)\s]+)\)`)

// sanitizeAgentReply 阻止模型用 Markdown 图片语法伪造「已发送图片」。
// Agent 需要发图时必须调用对应工具，最终文本里的图片语法统一降级为链接。
func sanitizeAgentReply(out string) string {
	if strings.TrimSpace(out) == "" {
		return out
	}
	return agentMarkdownImageRE.ReplaceAllString(out, "[图片：$1]($2)")
}

// agentMessagesBytes 估算一组消息占用的上下文字节数，用于全局预算控制。
func agentMessagesBytes(msgs []chatMessage) int {
	total := 0
	for _, m := range msgs {
		total += len(m.Content) + len(m.ToolCallID)
		for _, tc := range m.ToolCalls {
			total += len(tc.Function.Name) + len(tc.Function.Arguments)
		}
	}
	return total
}

// trimAgentHistory 从最旧的消息开始丢弃，直到历史总量不超过预算。
// 历史只含普通 user/assistant 消息，不会破坏工具调用配对。
func trimAgentHistory(msgs []chatMessage, budget int) []chatMessage {
	if budget < 0 {
		budget = 0
	}
	start := 0
	total := agentMessagesBytes(msgs)
	for start < len(msgs) && total > budget {
		total -= agentMessagesBytes(msgs[start : start+1])
		start++
	}
	return msgs[start:]
}

// capAgentToolOutput 在单次运行的总结果预算内截断工具输出。
func capAgentToolOutput(s string, remaining int) (string, int) {
	if remaining <= 0 {
		return "工具结果预算已用尽，请直接回答用户。", 0
	}
	if len(s) <= remaining {
		return s, len(s)
	}
	cut := remaining
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	if cut == 0 {
		return "工具结果预算已用尽，请直接回答用户。", 0
	}
	return s[:cut] + "\n...[结果已按预算截断]", cut
}
