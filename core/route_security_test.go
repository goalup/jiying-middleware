package core

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestWriteRoutesRequireAuthentication(t *testing.T) {
	paths := []string{
		"/jiying/api/send",
		"/jiying/api/send/unified",
		"/jiying/api/send/image",
		"/jiying/api/send/file",
		"/jiying/api/send/card",
		"/jiying/api/send/markdown",
		"/jiying/api/send/link",
		"/jiying/api/send/chart",
		"/jiying/api/upload",
		"/jiying/api/script/install",
		"/jiying/api/cron/add",
		"/jiying/api/task/delete",
		"/jiying/api/market/install",
		"/jiying/api/skill/install",
		"/jiying/api/agent/run",
		"/jiying/api/keys",
	}
	for _, path := range paths {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader("name=demo"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		Server.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s: 未登录访问应返回 401, got %d body=%s", path, rec.Code, rec.Body.String())
		}
	}
}

func TestReadonlyAPIKeyCannotCallOpsWriteRoute(t *testing.T) {
	setupAPIKeysBucket(t, "route-readonly")
	token, _, err := CreateAPIKey("readonly-test", RoleReadonly, 0)
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{
		"/jiying/api/send",
		"/jiying/api/send/unified",
		"/jiying/api/send/image",
		"/jiying/api/send/file",
		"/jiying/api/send/card",
		"/jiying/api/send/markdown",
		"/jiying/api/send/link",
		"/jiying/api/send/chart",
		"/jiying/api/upload",
	}
	for _, path := range paths {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader("name=demo"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Authorization", "Bearer "+token)
		Server.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("%s: readonly 调 ops 写接口应返回 403, got %d body=%s", path, rec.Code, rec.Body.String())
		}
	}
}

func TestRequireRoleEnforcesAPIKeyScope(t *testing.T) {
	cases := []struct {
		scope string
		min   string
		want  int
	}{
		{RoleReadonly, RoleOps, http.StatusForbidden},
		{RoleOps, RoleOps, http.StatusOK},
		{RoleOps, RoleMaster, http.StatusForbidden},
		{RoleMaster, RoleMaster, http.StatusOK},
	}
	for _, tc := range cases {
		gin.SetMode(gin.TestMode)
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Set(ctxAPIKeyScope, tc.scope)
		if tc.want == http.StatusForbidden {
			requireRole(tc.min)(c)
			if !c.IsAborted() || rec.Code != tc.want {
				t.Fatalf("scope=%s min=%s: want aborted 403, got aborted=%v code=%d", tc.scope, tc.min, c.IsAborted(), rec.Code)
			}
			continue
		}
		requireRole(tc.min)(c)
		if c.IsAborted() {
			t.Fatalf("scope=%s min=%s 不应被拒绝", tc.scope, tc.min)
		}
	}
}
