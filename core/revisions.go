// revisions.go: 插件与技能的历史版本快照、查询、回滚与 API。
package core

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"jiying/middleware/utils"
)

const revisionRetention = 20

// revisionIDRe 匹配程序生成的版本快照文件名，防止任意路径读取。
var revisionIDRe = regexp.MustCompile(`^\d{8}-\d{6}-\d{9}\.txt$`)

// RevisionItem 是历史版本列表项。
type RevisionItem struct {
	ID   string `json:"id"`
	Size int64  `json:"size"`
	Time string `json:"time"`
}

func revisionRoot(kind string) string {
	switch kind {
	case "script":
		return filepath.Join(utils.GetDataHome(), "revisions", "scripts")
	case "skill":
		return filepath.Join(utils.GetDataHome(), "revisions", "skills")
	}
	return ""
}

// revisionSafeName 校验历史版本归属的文件名，脚本与技能分别沿用各自的命名约束。
func revisionSafeName(kind, name string) (string, bool) {
	base := filepath.Base(name)
	if base == "" || base != name || base == "." || base == ".." || strings.Contains(name, "..") {
		return "", false
	}
	switch kind {
	case "script":
		if scriptLangOf(base) == "" {
			return "", false
		}
	case "skill":
		if !strings.HasSuffix(base, ".js") && !strings.HasSuffix(base, ".md") {
			return "", false
		}
	default:
		return "", false
	}
	return base, true
}

func revisionDir(kind, name string) (string, string, bool) {
	root := revisionRoot(kind)
	base, ok := revisionSafeName(kind, name)
	if root == "" || !ok {
		return "", "", false
	}
	return filepath.Join(root, base), base, true
}

func listRevisionIDs(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	ids := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() || !revisionIDRe.MatchString(e.Name()) {
			continue
		}
		ids = append(ids, e.Name())
	}
	// 文件名含纳秒时间戳，字典序即时间顺序；最新版本排在前面。
	sort.Sort(sort.Reverse(sort.StringSlice(ids)))
	return ids
}

// SaveRevision 在覆盖或删除前写入当前内容快照，自动去重并只保留最近 20 个版本。
func SaveRevision(kind, name, content string) error {
	dir, base, ok := revisionDir(kind, name)
	if !ok {
		return fmt.Errorf("非法%s名", kind)
	}
	if content == "" {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	ids := listRevisionIDs(dir)
	if len(ids) > 0 {
		if prev, err := os.ReadFile(filepath.Join(dir, ids[0])); err == nil && string(prev) == content {
			return nil
		}
	}
	now := time.Now()
	id := fmt.Sprintf("%s-%09d.txt", now.Format("20060102-150405"), now.Nanosecond())
	tmp := filepath.Join(dir, ".tmp-"+base+"-"+id)
	if err := os.WriteFile(tmp, []byte(content), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(dir, id)); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	ids = listRevisionIDs(dir)
	for i := revisionRetention; i < len(ids); i++ {
		_ = os.Remove(filepath.Join(dir, ids[i]))
	}
	return nil
}

func saveRevisionQuiet(kind, name, content string) {
	if err := SaveRevision(kind, name, content); err != nil {
		GetMyLog().Warn("保存%s历史版本失败 %s: %v", kind, name, err)
	}
}

// ListRevisions 返回指定脚本或技能的历史版本，最新在前；目录不存在时返回空数组。
func ListRevisions(kind, name string) []RevisionItem {
	out := []RevisionItem{}
	dir, _, ok := revisionDir(kind, name)
	if !ok {
		return out
	}
	ids := listRevisionIDs(dir)
	for _, id := range ids {
		fi, err := os.Stat(filepath.Join(dir, id))
		if err != nil || fi.IsDir() {
			continue
		}
		out = append(out, RevisionItem{ID: id, Size: fi.Size(), Time: fi.ModTime().Format("2006-01-02 15:04:05")})
	}
	return out
}

// ReadRevision 读取一份历史版本原文。
func ReadRevision(kind, name, id string) (string, error) {
	dir, _, ok := revisionDir(kind, name)
	if !ok || !revisionIDRe.MatchString(id) || filepath.Base(id) != id {
		return "", fmt.Errorf("非法版本标识")
	}
	data, err := os.ReadFile(filepath.Join(dir, id))
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("历史版本不存在")
		}
		return "", err
	}
	return string(data), nil
}

// RestoreRevision 将历史版本重新安装为当前内容；安装过程会先把当前内容另存为新的历史版本。
func RestoreRevision(kind, name, id string) error {
	content, err := ReadRevision(kind, name, id)
	if err != nil {
		return err
	}
	base, ok := revisionSafeName(kind, name)
	if !ok {
		return fmt.Errorf("非法%s名", kind)
	}
	switch kind {
	case "script":
		if _, err := installScriptAndSyncFeature(base, content); err != nil {
			return fmt.Errorf("恢复失败: %w", err)
		}
	case "skill":
		if err := InstallSkill(base, content); err != nil {
			return fmt.Errorf("恢复失败: %w", err)
		}
	default:
		return fmt.Errorf("不支持的历史版本类型")
	}
	return nil
}

func registerRevisionAPI() {
	g := Server.Group("/jiying/api", requireLogin)
	g.POST("/revision/list", requireRole(RoleOps), func(c *gin.Context) {
		kind := strings.TrimSpace(c.PostForm("kind"))
		name := strings.TrimSpace(c.PostForm("name"))
		if _, _, ok := revisionDir(kind, name); !ok {
			jiyingErr(c, "非法文件类型或名称")
			return
		}
		jiyingJSON(c, ListRevisions(kind, name))
	})
	g.POST("/revision/get", requireRole(RoleOps), func(c *gin.Context) {
		kind := strings.TrimSpace(c.PostForm("kind"))
		name := strings.TrimSpace(c.PostForm("name"))
		id := strings.TrimSpace(c.PostForm("id"))
		content, err := ReadRevision(kind, name, id)
		if err != nil {
			jiyingErr(c, err.Error())
			return
		}
		jiyingJSON(c, gin.H{"id": id, "content": content, "size": len(content)})
	})
	g.POST("/revision/restore", requireRole(RoleMaster), requireConsoleSession, func(c *gin.Context) {
		kind := strings.TrimSpace(c.PostForm("kind"))
		name := strings.TrimSpace(c.PostForm("name"))
		id := strings.TrimSpace(c.PostForm("id"))
		if err := RestoreRevision(kind, name, id); err != nil {
			RecordAudit(consoleUser(c), "revision.restore", name, id, "失败: "+err.Error())
			jiyingErr(c, err.Error())
			return
		}
		RecordAudit(consoleUser(c), "revision.restore", name, id, "成功")
		jiyingJSON(c, "已恢复历史版本 "+id)
	})
}
