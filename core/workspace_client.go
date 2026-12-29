// workspace_client.go: 即应账号工作区（个人工作区/团队项目）与文档树 REST 客户端。
package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"
)

// workspaceProject 对应即应项目列表摘要；个人工作区与团队项目使用同一结构。
type workspaceProject struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Avatar      string `json:"avatar"`
	IsPersonal  bool   `json:"is_personal"`
	UpdatedAt   string `json:"updated_at"`
}

// workspaceUser 是文档创建人/更新人/贡献者的安全子集。
type workspaceUser struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Nickname string `json:"nickname"`
	Avatar   string `json:"avatar"`
}

// workspaceDocument 对应即应项目文档树节点（目录或文档）。
type workspaceDocument struct {
	ID               string          `json:"id"`
	ProjectID        string          `json:"project_id"`
	ParentID         string          `json:"parent_id"`
	Kind             string          `json:"kind"`
	DocumentType     string          `json:"document_type"`
	Title            string          `json:"title"`
	SortOrder        int             `json:"sort_order"`
	SchemaVersion    int             `json:"schema_version"`
	Creator          workspaceUser   `json:"creator"`
	UpdatedBy        workspaceUser   `json:"updated_by"`
	Contributors     []workspaceUser `json:"contributors"`
	ContributorCount int             `json:"contributor_count"`
	CreatedAt        string          `json:"created_at"`
	UpdatedAt        string          `json:"updated_at"`
	WebURL           string          `json:"web_url,omitempty"`
}

// workspaceEnsureSession 返回可用的账号会话快照；未登录时先按现有账号配置登录。
func workspaceEnsureSession(ctx context.Context) (userSessionSnapshot, error) {
	if !accountChannelEnabled() {
		return userSessionSnapshot{}, fmt.Errorf("账号通道已停用，请先在控制台启用并登录即应账号")
	}
	if !userLoggedIn() {
		account := CurrentAccountConfig()
		if account.CodeLogin {
			return userSessionSnapshot{}, fmt.Errorf("账号需要重新获取验证码登录，请先在控制台「接入系统」完成登录")
		}
		if err := loginUser(ctx, account); err != nil {
			return userSessionSnapshot{}, fmt.Errorf("即应账号登录失败：%w", err)
		}
	}
	snapshot := sessionSnapshot()
	if snapshot.Token == "" {
		return userSessionSnapshot{}, fmt.Errorf("即应账号未登录")
	}
	if snapshot.BaseURL == "" || snapshot.Client == nil {
		return userSessionSnapshot{}, fmt.Errorf("账号会话不完整，请重新登录即应账号")
	}
	return snapshot, nil
}

// workspaceUpstreamError 从即应错误信封中提取可读原因，避免只返回 HTTP 状态码。
func workspaceUpstreamError(raw []byte) string {
	var env struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &env) == nil {
		if strings.TrimSpace(env.Error.Message) != "" {
			return strings.TrimSpace(env.Error.Message)
		}
		if strings.TrimSpace(env.Message) != "" {
			return strings.TrimSpace(env.Message)
		}
	}
	return ""
}

// workspaceAPICall 使用当前账号会话调用即应客户端 REST，并解包 {success,data,error} 信封。
func workspaceAPICall(ctx context.Context, method, path string, body any) (json.RawMessage, error) {
	raw, err := UserCall(ctx, method, path, body)
	if err != nil {
		if msg := workspaceUpstreamError(raw); msg != "" {
			return nil, fmt.Errorf("%s", msg)
		}
		return nil, err
	}
	var env struct {
		Success *bool           `json:"success"`
		Data    json.RawMessage `json:"data"`
		Error   *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("即应工作区接口响应解析失败")
	}
	if env.Error != nil && env.Error.Message != "" && (env.Success == nil || !*env.Success) {
		return nil, fmt.Errorf("%s", env.Error.Message)
	}
	if env.Success != nil && !*env.Success {
		return nil, fmt.Errorf("即应工作区接口返回失败")
	}
	if len(env.Data) == 0 {
		return json.RawMessage(`{}`), nil
	}
	return env.Data, nil
}

// validWorkspaceToken 限制项目/文档 ID 为安全字符，避免拼进上游路径时注入。
func validWorkspaceToken(id string) bool {
	if id == "" || len(id) > 64 || id == "." || id == ".." {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

// normalizeWorkspaceTitle 复用即应文档命名规则：去首尾空白、禁止空字符、1~500 字符。
func normalizeWorkspaceTitle(raw, kind string) (string, error) {
	title := strings.TrimSpace(raw)
	name := "文档标题"
	if kind == "folder" {
		name = "目录名称"
	}
	if strings.ContainsRune(title, 0) {
		return "", fmt.Errorf("%s不能包含空字符", name)
	}
	if n := utf8.RuneCountInString(title); n < 1 || n > 500 {
		return "", fmt.Errorf("%s长度必须为 1 到 500 个字符", name)
	}
	return title, nil
}

func workspaceNormalizeProject(p *workspaceProject, base string) {
	if p == nil {
		return
	}
	p.Avatar = resolveUpstreamAssetURL(base, p.Avatar)
}

func workspaceNormalizeUser(u *workspaceUser, base string) {
	if u == nil {
		return
	}
	u.Avatar = resolveUpstreamAssetURL(base, u.Avatar)
}

func workspaceNormalizeDocuments(docs []workspaceDocument, base string) {
	for i := range docs {
		workspaceNormalizeUser(&docs[i].Creator, base)
		workspaceNormalizeUser(&docs[i].UpdatedBy, base)
		for j := range docs[i].Contributors {
			workspaceNormalizeUser(&docs[i].Contributors[j], base)
		}
	}
}

// workspaceListProjects 拉取当前账号的个人工作区与全部有权限的团队项目（自动翻页）。
func workspaceListProjects(ctx context.Context) (*workspaceProject, []workspaceProject, error) {
	base := currentAccountBaseURL()
	var personal *workspaceProject
	projects := make([]workspaceProject, 0)
	cursor := ""
	seenCursor := map[string]bool{}
	for page := 0; page < 10; page++ {
		path := "/api/client/projects?limit=100"
		if cursor != "" {
			path += "&cursor=" + url.QueryEscape(cursor)
		}
		data, err := workspaceAPICall(ctx, http.MethodGet, path, nil)
		if err != nil {
			return nil, nil, err
		}
		var parsed struct {
			PersonalProject *workspaceProject  `json:"personal_project"`
			Projects        []workspaceProject `json:"projects"`
			NextCursor      string             `json:"next_cursor"`
		}
		if err := json.Unmarshal(data, &parsed); err != nil {
			return nil, nil, fmt.Errorf("项目列表解析失败")
		}
		if page == 0 {
			personal = parsed.PersonalProject
		}
		projects = append(projects, parsed.Projects...)
		if strings.TrimSpace(parsed.NextCursor) == "" || seenCursor[parsed.NextCursor] {
			break
		}
		seenCursor[parsed.NextCursor] = true
		cursor = parsed.NextCursor
	}
	if personal == nil || strings.TrimSpace(personal.ID) == "" {
		return nil, nil, fmt.Errorf("即应账号缺少个人工作区")
	}
	workspaceNormalizeProject(personal, base)
	for i := range projects {
		workspaceNormalizeProject(&projects[i], base)
	}
	return personal, projects, nil
}

// workspaceResolveProject 按 personal/个人工作区、项目 ID 或项目名称解析目标工作区。
func workspaceResolveProject(selector string, personal *workspaceProject, projects []workspaceProject) (workspaceProject, error) {
	selector = strings.TrimSpace(selector)
	lower := strings.ToLower(selector)
	if selector == "" || lower == "personal" || lower == "me" || selector == "个人工作区" {
		if personal == nil {
			return workspaceProject{}, fmt.Errorf("个人工作区不存在")
		}
		return *personal, nil
	}
	if personal != nil && strings.EqualFold(selector, personal.ID) {
		return *personal, nil
	}
	for _, p := range projects {
		if strings.EqualFold(selector, p.ID) {
			return p, nil
		}
	}
	var matches []workspaceProject
	if personal != nil && strings.EqualFold(selector, personal.Name) {
		matches = append(matches, *personal)
	}
	for _, p := range projects {
		if strings.EqualFold(selector, p.Name) {
			matches = append(matches, p)
		}
	}
	if len(matches) == 1 {
		return matches[0], nil
	}
	if len(matches) > 1 {
		return workspaceProject{}, fmt.Errorf("存在多个同名项目「%s」，请改用项目 ID", selector)
	}
	names := make([]string, 0, len(projects)+1)
	if personal != nil {
		names = append(names, "personal（"+personal.Name+"）")
	}
	for _, p := range projects {
		names = append(names, p.Name)
	}
	if len(names) > 12 {
		names = append(names[:12], "…")
	}
	return workspaceProject{}, fmt.Errorf("未找到工作区「%s」，可用工作区：%s", selector, strings.Join(names, "、"))
}

// workspaceListDocuments 读取项目文档树（目录与文档的扁平列表）。
func workspaceListDocuments(ctx context.Context, projectID string) ([]workspaceDocument, error) {
	if !validWorkspaceToken(projectID) {
		return nil, fmt.Errorf("项目 ID 不合法")
	}
	data, err := workspaceAPICall(ctx, http.MethodGet, "/api/client/projects/"+url.PathEscape(projectID)+"/documents", nil)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Documents []workspaceDocument `json:"documents"`
	}
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, fmt.Errorf("文档列表解析失败")
	}
	if parsed.Documents == nil {
		parsed.Documents = []workspaceDocument{}
	}
	base := currentAccountBaseURL()
	workspaceNormalizeDocuments(parsed.Documents, base)
	for i := range parsed.Documents {
		if parsed.Documents[i].Kind == "document" {
			parsed.Documents[i].WebURL = workspaceDocumentWebURL(base, workspaceDocumentType(parsed.Documents[i], "markdown"), parsed.Documents[i].ID)
		}
	}
	return parsed.Documents, nil
}

// workspaceCreateNode 在项目下创建目录或文档节点；正文需另行通过协作文档服务写入。
func workspaceCreateNode(ctx context.Context, projectID, kind, title, parentID, documentType string) (workspaceDocument, error) {
	if !validWorkspaceToken(projectID) {
		return workspaceDocument{}, fmt.Errorf("项目 ID 不合法")
	}
	body := map[string]any{"kind": kind, "title": title}
	if parentID != "" {
		if !validWorkspaceToken(parentID) {
			return workspaceDocument{}, fmt.Errorf("父目录 ID 不合法")
		}
		body["parent_id"] = parentID
	}
	if kind == "document" {
		if documentType == "" {
			documentType = "markdown"
		}
		body["document_type"] = documentType
	}
	data, err := workspaceAPICall(ctx, http.MethodPost, "/api/client/projects/"+url.PathEscape(projectID)+"/documents", body)
	if err != nil {
		return workspaceDocument{}, err
	}
	var doc workspaceDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return workspaceDocument{}, fmt.Errorf("创建结果解析失败")
	}
	base := currentAccountBaseURL()
	workspaceNormalizeUser(&doc.Creator, base)
	workspaceNormalizeUser(&doc.UpdatedBy, base)
	for i := range doc.Contributors {
		workspaceNormalizeUser(&doc.Contributors[i], base)
	}
	if doc.ID == "" {
		return workspaceDocument{}, fmt.Errorf("即应未返回新文档 ID")
	}
	if doc.Kind == "document" {
		doc.WebURL = workspaceDocumentWebURL(base, workspaceDocumentType(doc, documentType), doc.ID)
	}
	return doc, nil
}

// workspaceDocumentWebURL 返回即应前端 Markdown/富文本文档深链接。
func workspaceDocumentWebURL(base, documentType, documentID string) string {
	if base == "" || documentID == "" {
		return ""
	}
	if documentType != "document" {
		documentType = "markdown"
	}
	return strings.TrimRight(base, "/") + "/documents/" + url.PathEscape(documentType) + "/" + url.PathEscape(documentID)
}

// workspaceProjectWebURL 返回即应前端项目文档页地址。
func workspaceProjectWebURL(base, projectID string) string {
	if base == "" || projectID == "" {
		return ""
	}
	return strings.TrimRight(base, "/") + "/projects/" + url.PathEscape(projectID) + "/documents"
}
