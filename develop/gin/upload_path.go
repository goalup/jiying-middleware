// upload_path.go: 上传路径规范化、根目录约束与安全文件名。
package gin

import (
	"os"
	"path/filepath"
	"strings"
)

const maxUploadBytes = 4 << 20

// safeUploadRel 规范化用户提交的相对路径，拒绝绝对路径、上跳与 NUL。
func safeUploadRel(raw string) (string, bool) {
	raw = strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	if raw == "" || raw == "." {
		return "", true
	}
	if strings.ContainsRune(raw, 0) || strings.Contains(strings.ToLower(raw), "%2e") {
		return "", false
	}
	if strings.HasPrefix(raw, "/") {
		return "", false
	}
	for _, part := range strings.Split(raw, "/") {
		if part == ".." {
			return "", false
		}
	}
	clean := filepath.Clean(filepath.FromSlash(raw))
	if clean == "." {
		return "", true
	}
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || filepath.IsAbs(clean) {
		return "", false
	}
	return clean, true
}

// safeJoinUnder 把相对路径拼到根目录下，并确认结果仍在根目录内。
func safeJoinUnder(root, rel string) (string, bool) {
	clean, ok := safeUploadRel(rel)
	if !ok {
		return "", false
	}
	full := root
	if clean != "" {
		full = filepath.Join(root, clean)
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", false
	}
	fullAbs, err := filepath.Abs(full)
	if err != nil {
		return "", false
	}
	back, err := filepath.Rel(rootAbs, fullAbs)
	if err != nil || back == ".." || strings.HasPrefix(back, ".."+string(filepath.Separator)) {
		return "", false
	}
	if !pathWithinResolvedRoot(rootAbs, fullAbs) {
		return "", false
	}
	if clean != "" {
		cur := rootAbs
		for _, part := range strings.Split(filepath.FromSlash(clean), string(filepath.Separator)) {
			cur = filepath.Join(cur, part)
			info, err := os.Lstat(cur)
			if err != nil {
				if os.IsNotExist(err) {
					break
				}
				return "", false
			}
			if info.Mode()&os.ModeSymlink != 0 {
				return "", false
			}
		}
	}
	return full, true
}

func pathWithinResolvedRoot(rootAbs, fullAbs string) bool {
	rootReal, err := resolveExistingPath(rootAbs)
	if err != nil {
		return false
	}
	targetReal, err := resolveExistingPath(fullAbs)
	if err != nil {
		return false
	}
	back, err := filepath.Rel(rootReal, targetReal)
	if err != nil || back == ".." || strings.HasPrefix(back, ".."+string(filepath.Separator)) {
		return false
	}
	return true
}

// resolveExistingPath 对当前已存在的最近祖先做符号链接解析；不存在的尾段
// 按字面拼回，便于在目录尚未创建时也校验已有的父目录链。
func resolveExistingPath(path string) (string, error) {
	cur := path
	var suffix []string
	for {
		if _, err := os.Lstat(cur); err == nil {
			resolved, err := filepath.EvalSymlinks(cur)
			if err != nil {
				return "", err
			}
			for i := len(suffix) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, suffix[i])
			}
			return resolved, nil
		} else if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return cur, nil
		}
		suffix = append(suffix, filepath.Base(cur))
		cur = parent
	}
}

// safeUploadName 只接受纯文件名并校验扩展名，避免通过表单文件名写入任意路径。
func safeUploadName(raw string, allowed ...string) (string, bool) {
	name := filepath.Base(strings.TrimSpace(raw))
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\\`) {
		return "", false
	}
	ext := strings.ToLower(filepath.Ext(name))
	for _, want := range allowed {
		if ext == want {
			return name, true
		}
	}
	return "", false
}
