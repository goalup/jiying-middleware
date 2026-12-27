// feature_masters.go: 主控用户列表、增删与 Agent 命令解析。
package core

import (
	"fmt"
	"sort"
	"strings"
)

func IsMaster(userID string) bool {
	if userID == "" || userID == "system" {
		return userID == "system"
	}
	if BucketApp == nil {
		return false
	}
	raw := BucketApp.GetString("masters")
	bucket := bucketName()
	ids, ok := mastersCache.lookup(bucket, raw)
	if !ok {
		ids = nil
		if raw != "" {
			for _, id := range strings.Split(raw, ",") {
				id = strings.TrimSpace(id)
				if id != "" {
					ids = append(ids, id)
				}
			}
		}
		mastersCache.store(bucket, raw, ids)
	}
	for _, id := range ids {
		if id == userID {
			return true
		}
	}
	return false
}

func ListMasters() []string {
	if BucketApp == nil {
		return []string{}
	}
	seen := map[string]bool{}
	masters := make([]string, 0)
	for _, id := range strings.Split(BucketApp.GetString("masters"), ",") {
		id = strings.TrimSpace(id)
		if id != "" && !seen[id] {
			seen[id] = true
			masters = append(masters, id)
		}
	}
	sort.Strings(masters)
	return masters
}

func AddMaster(userID string) error {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return fmt.Errorf("缺少用户 ID")
	}
	masters := ListMasters()
	for _, id := range masters {
		if id == userID {
			return nil
		}
	}
	masters = append(masters, userID)
	sort.Strings(masters)
	BucketApp.Set("masters", strings.Join(masters, ","))
	return nil
}

func RemoveMaster(userID string) error {
	userID = strings.TrimSpace(userID)
	masters := ListMasters()
	kept := make([]string, 0, len(masters))
	found := false
	for _, id := range masters {
		if id == userID {
			found = true
			continue
		}
		kept = append(kept, id)
	}
	if !found {
		return fmt.Errorf("主人不存在")
	}
	BucketApp.Set("masters", strings.Join(kept, ","))
	return nil
}

func ParseAgent(msg string) (feature, args string, ok bool) {
	msg = strings.TrimSpace(msg)
	if strings.HasPrefix(msg, "跑 ") || strings.HasPrefix(msg, "跑\t") {
		rest := strings.TrimSpace(msg[len("跑"):])
		parts := strings.SplitN(rest, " ", 2)
		if parts[0] == "" {
			return "", "", false
		}
		if len(parts) == 2 {
			return parts[0], parts[1], true
		}
		return parts[0], "", true
	}
	if f, exists := GetFeature(msg); exists {
		return f.Name, "", true
	}
	return "", "", false
}
