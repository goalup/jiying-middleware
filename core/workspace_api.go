// workspace_api.go: 工作区项目/文档树 API、新建目录/文档与周报 Markdown 归档接口。
package core

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

type workspaceDocumentsResult struct {
	Project    workspaceProject    `json:"project"`
	ProjectURL string              `json:"project_url"`
	Documents  []workspaceDocument `json:"documents"`
}

type workspaceCreateDocumentResult struct {
	DryRun         bool                `json:"dry_run"`
	Project        workspaceProject    `json:"project"`
	FolderPath     []string            `json:"folder_path"`
	FolderID       string              `json:"folder_id,omitempty"`
	CreatedFolders []workspaceDocument `json:"created_folders"`
	MissingFolders []string            `json:"missing_folders,omitempty"`
	Document       *workspaceDocument  `json:"document,omitempty"`
	Existing       bool                `json:"existing,omitempty"`
	ContentWritten bool                `json:"content_written,omitempty"`
	ContentBytes   int                 `json:"content_bytes,omitempty"`
	WebURL         string              `json:"web_url,omitempty"`
	ProjectURL     string              `json:"project_url"`
}

type workspaceCreateFolderResult struct {
	Project        workspaceProject    `json:"project"`
	FolderPath     []string            `json:"folder_path"`
	ParentID       string              `json:"parent_id,omitempty"`
	CreatedFolders []workspaceDocument `json:"created_folders"`
	Folder         workspaceDocument   `json:"folder"`
	ProjectURL     string              `json:"project_url"`
}

func registerJiyingWorkspaceAPI(g *gin.RouterGroup) {
	g.GET("/workspace/projects", jiyingAPIWorkspaceProjects)
	g.GET("/workspace/documents", jiyingAPIWorkspaceDocuments)
	g.POST("/workspace/documents/create", requireRole(RoleOps), jiyingAPIWorkspaceCreateDocument)
	g.POST("/workspace/folders/create", requireRole(RoleOps), jiyingAPIWorkspaceCreateFolder)
}

func jiyingAPIWorkspaceProjects(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	personal, projects, err := workspaceListProjects(ctx)
	if err != nil {
		jiyingErr(c, err.Error())
		return
	}
	jiyingJSON(c, gin.H{"personal_project": personal, "projects": projects})
}

func jiyingAPIWorkspaceDocuments(c *gin.Context) {
	selector := strings.TrimSpace(c.Query("workspace"))
	if selector == "" {
		selector = strings.TrimSpace(c.Query("project_id"))
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	personal, projects, err := workspaceListProjects(ctx)
	if err != nil {
		jiyingErr(c, err.Error())
		return
	}
	project, err := workspaceResolveProject(selector, personal, projects)
	if err != nil {
		jiyingErr(c, err.Error())
		return
	}
	docs, err := workspaceListDocuments(ctx, project.ID)
	if err != nil {
		jiyingErr(c, err.Error())
		return
	}
	jiyingJSON(c, workspaceDocumentsResult{
		Project:    project,
		ProjectURL: workspaceProjectWebURL(currentAccountBaseURL(), project.ID),
		Documents:  docs,
	})
}

func parseWorkspaceFolderPath(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return []string{}, nil
	}
	var parts []string
	if strings.HasPrefix(raw, "[") {
		if err := json.Unmarshal([]byte(raw), &parts); err != nil {
			return nil, fmt.Errorf("folder_path 不是合法的 JSON 字符串数组")
		}
	} else {
		normalized := strings.NewReplacer("\\", "/", ">", "/", "／", "/").Replace(raw)
		parts = strings.Split(normalized, "/")
	}
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if part == "." || part == ".." {
			return nil, fmt.Errorf("folder_path 不能包含 . 或 ..")
		}
		title, err := normalizeWorkspaceTitle(part, "folder")
		if err != nil {
			return nil, err
		}
		out = append(out, title)
	}
	if len(out) > 64 {
		return nil, fmt.Errorf("目录层级不能超过 64 层")
	}
	return out, nil
}

func workspaceFormBool(c *gin.Context, name string) bool {
	switch strings.ToLower(strings.TrimSpace(c.PostForm(name))) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func workspaceParentMatches(docParent, parentID string) bool {
	if parentID == "" {
		return docParent == ""
	}
	return docParent == parentID
}

func workspaceFindChild(docs []workspaceDocument, parentID, title, kind string) (workspaceDocument, bool) {
	for _, doc := range docs {
		if workspaceParentMatches(doc.ParentID, parentID) && doc.Title == title && doc.Kind == kind {
			return doc, true
		}
	}
	return workspaceDocument{}, false
}

func workspaceChildTitleExists(docs []workspaceDocument, parentID, title string) bool {
	for _, doc := range docs {
		if workspaceParentMatches(doc.ParentID, parentID) && doc.Title == title {
			return true
		}
	}
	return false
}

func workspaceFolderPathTitles(docs []workspaceDocument, folderID string) []string {
	if folderID == "" {
		return []string{}
	}
	byID := make(map[string]workspaceDocument, len(docs))
	for _, doc := range docs {
		byID[doc.ID] = doc
	}
	titles := []string{}
	cur := folderID
	for depth := 0; depth < 64 && cur != ""; depth++ {
		doc, ok := byID[cur]
		if !ok {
			break
		}
		titles = append([]string{doc.Title}, titles...)
		cur = doc.ParentID
	}
	return titles
}

type workspaceFolderTarget struct {
	FolderID string
	Path     []string
	Missing  []string
	Created  []workspaceDocument
}

// resolveWorkspaceFolder 定位父目录；folder_path 逐级匹配，create=true 时自动创建缺失目录。
func resolveWorkspaceFolder(ctx context.Context, projectID string, docs *[]workspaceDocument, parentID string, segments []string, create bool) (workspaceFolderTarget, error) {
	target := workspaceFolderTarget{Path: []string{}, Missing: []string{}, Created: []workspaceDocument{}}
	if parentID != "" {
		if !validWorkspaceToken(parentID) {
			return target, fmt.Errorf("父目录 ID 不合法")
		}
		found := false
		for _, doc := range *docs {
			if doc.ID == parentID && doc.Kind == "folder" {
				found = true
				break
			}
		}
		if !found {
			return target, fmt.Errorf("父目录不存在或不是目录")
		}
		target.FolderID = parentID
		target.Path = workspaceFolderPathTitles(*docs, parentID)
		return target, nil
	}
	parent := ""
	for idx, segment := range segments {
		title, err := normalizeWorkspaceTitle(segment, "folder")
		if err != nil {
			return target, err
		}
		target.Path = append(target.Path, title)
		if existing, ok := workspaceFindChild(*docs, parent, title, "folder"); ok {
			parent = existing.ID
			continue
		}
		if !create {
			if workspaceChildTitleExists(*docs, parent, title) {
				return target, fmt.Errorf("同级已存在同名文档「%s」，无法作为目录使用", title)
			}
			remaining := []string{title}
			for restIdx := idx + 1; restIdx < len(segments); restIdx++ {
				restTitle, err := normalizeWorkspaceTitle(segments[restIdx], "folder")
				if err != nil {
					return target, err
				}
				target.Path = append(target.Path, restTitle)
				remaining = append(remaining, restTitle)
			}
			target.FolderID = parent
			target.Missing = remaining
			return target, nil
		}
		created, err := workspaceCreateNode(ctx, projectID, "folder", title, parent, "")
		if err != nil {
			return target, fmt.Errorf("创建目录「%s」失败：%w", title, err)
		}
		*docs = append(*docs, created)
		target.Created = append(target.Created, created)
		parent = created.ID
	}
	target.FolderID = parent
	return target, nil
}

func workspaceDocumentType(doc workspaceDocument, fallback string) string {
	if doc.DocumentType != "" {
		return doc.DocumentType
	}
	return fallback
}

func jiyingAPIWorkspaceCreateDocument(c *gin.Context) {
	title, err := normalizeWorkspaceTitle(c.PostForm("title"), "document")
	if err != nil {
		jiyingErr(c, err.Error())
		return
	}
	documentType := strings.ToLower(strings.TrimSpace(c.PostForm("document_type")))
	if documentType == "" {
		documentType = "markdown"
	}
	if documentType != "markdown" && documentType != "document" {
		jiyingErr(c, "document_type 仅支持 markdown 或 document")
		return
	}
	content := c.PostForm("content")
	if strings.ContainsRune(content, 0) {
		jiyingErr(c, "正文不能包含空字符")
		return
	}
	if content != "" {
		if documentType != "markdown" {
			jiyingErr(c, "富文本文档暂不支持直接写入正文，请使用 document_type=markdown")
			return
		}
		if len(content) > 2*1024*1024 {
			jiyingErr(c, "正文过大（最多 2 MB）")
			return
		}
	}
	parentID := strings.TrimSpace(c.PostForm("parent_id"))
	if parentID != "" && !validWorkspaceToken(parentID) {
		jiyingErr(c, "父目录 ID 不合法")
		return
	}
	segments, err := parseWorkspaceFolderPath(c.PostForm("folder_path"))
	if err != nil {
		jiyingErr(c, err.Error())
		return
	}
	if parentID != "" && len(segments) > 0 {
		jiyingErr(c, "parent_id 与 folder_path 只能二选一")
		return
	}
	onConflict := strings.ToLower(strings.TrimSpace(c.PostForm("on_conflict")))
	if onConflict == "" {
		onConflict = "error"
	}
	if onConflict != "error" && onConflict != "return" {
		jiyingErr(c, "on_conflict 仅支持 error 或 return")
		return
	}
	dryRun := workspaceFormBool(c, "dry_run")

	ctx, cancel := context.WithTimeout(c.Request.Context(), 35*time.Second)
	defer cancel()
	personal, projects, err := workspaceListProjects(ctx)
	if err != nil {
		jiyingErr(c, err.Error())
		return
	}
	project, err := workspaceResolveProject(c.PostForm("workspace"), personal, projects)
	if err != nil {
		jiyingErr(c, err.Error())
		return
	}
	docs, err := workspaceListDocuments(ctx, project.ID)
	if err != nil {
		jiyingErr(c, err.Error())
		return
	}
	target, err := resolveWorkspaceFolder(ctx, project.ID, &docs, parentID, segments, !dryRun)
	if err != nil {
		jiyingErr(c, err.Error())
		return
	}
	base := currentAccountBaseURL()
	result := workspaceCreateDocumentResult{
		DryRun:         dryRun,
		Project:        project,
		FolderPath:     target.Path,
		FolderID:       target.FolderID,
		CreatedFolders: target.Created,
		MissingFolders: target.Missing,
		ProjectURL:     workspaceProjectWebURL(base, project.ID),
	}
	if len(target.Missing) == 0 {
		if existing, ok := workspaceFindChild(docs, target.FolderID, title, "document"); ok {
			if onConflict == "return" || dryRun {
				result.Existing = true
				result.Document = &existing
				result.WebURL = workspaceDocumentWebURL(base, workspaceDocumentType(existing, documentType), existing.ID)
				jiyingJSON(c, result)
				return
			}
			jiyingErr(c, fmt.Sprintf("同名文档「%s」已存在（id=%s）；如需直接返回已有文档请传 on_conflict=return", title, existing.ID))
			return
		}
	}
	if dryRun {
		jiyingJSON(c, result)
		return
	}
	created, err := workspaceCreateNode(ctx, project.ID, "document", title, target.FolderID, documentType)
	if err != nil {
		jiyingErr(c, err.Error())
		return
	}
	result.Document = &created
	if content != "" {
		if err := writeWorkspaceMarkdown(ctx, created.ID, content); err != nil {
			RecordAudit(consoleUser(c), "workspace.document.create", title, fmt.Sprintf("project=%s folder=%s content_bytes=%d", project.Name, strings.Join(target.Path, "/"), len(content)), "失败: 文档已创建但正文写入失败")
			jiyingErr(c, fmt.Sprintf("文档已创建（id=%s，标题=%s），但正文写入失败：%v", created.ID, created.Title, err))
			return
		}
		result.ContentWritten = true
		result.ContentBytes = len(content)
	}
	result.WebURL = workspaceDocumentWebURL(base, workspaceDocumentType(created, documentType), created.ID)
	RecordAudit(consoleUser(c), "workspace.document.create", title, fmt.Sprintf("project=%s folder=%s content_bytes=%d", project.Name, strings.Join(target.Path, "/"), len(content)), "成功")
	jiyingJSON(c, result)
}

func jiyingAPIWorkspaceCreateFolder(c *gin.Context) {
	title, err := normalizeWorkspaceTitle(c.PostForm("title"), "folder")
	if err != nil {
		jiyingErr(c, err.Error())
		return
	}
	parentID := strings.TrimSpace(c.PostForm("parent_id"))
	if parentID != "" && !validWorkspaceToken(parentID) {
		jiyingErr(c, "父目录 ID 不合法")
		return
	}
	segments, err := parseWorkspaceFolderPath(c.PostForm("folder_path"))
	if err != nil {
		jiyingErr(c, err.Error())
		return
	}
	if parentID != "" && len(segments) > 0 {
		jiyingErr(c, "parent_id 与 folder_path 只能二选一")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 25*time.Second)
	defer cancel()
	personal, projects, err := workspaceListProjects(ctx)
	if err != nil {
		jiyingErr(c, err.Error())
		return
	}
	project, err := workspaceResolveProject(c.PostForm("workspace"), personal, projects)
	if err != nil {
		jiyingErr(c, err.Error())
		return
	}
	docs, err := workspaceListDocuments(ctx, project.ID)
	if err != nil {
		jiyingErr(c, err.Error())
		return
	}
	target, err := resolveWorkspaceFolder(ctx, project.ID, &docs, parentID, segments, true)
	if err != nil {
		jiyingErr(c, err.Error())
		return
	}
	if existing, ok := workspaceFindChild(docs, target.FolderID, title, "folder"); ok {
		jiyingErr(c, fmt.Sprintf("同名目录「%s」已存在（id=%s）", title, existing.ID))
		return
	}
	if workspaceChildTitleExists(docs, target.FolderID, title) {
		jiyingErr(c, fmt.Sprintf("同级已存在同名文档「%s」，请换一个目录名称", title))
		return
	}
	created, err := workspaceCreateNode(ctx, project.ID, "folder", title, target.FolderID, "")
	if err != nil {
		jiyingErr(c, err.Error())
		return
	}
	base := currentAccountBaseURL()
	RecordAudit(consoleUser(c), "workspace.folder.create", title, fmt.Sprintf("project=%s folder=%s", project.Name, strings.Join(target.Path, "/")), "成功")
	jiyingJSON(c, workspaceCreateFolderResult{
		Project:        project,
		FolderPath:     target.Path,
		ParentID:       target.FolderID,
		CreatedFolders: target.Created,
		Folder:         created,
		ProjectURL:     workspaceProjectWebURL(base, project.ID),
	})
}
