package core

import (
	"encoding/csv"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestAuditExportAuthorizationAndErrors(t *testing.T) {
	setupConsoleBoundary(t)
	if err := SetUserRole("audit-export-ops", RoleOps); err != nil {
		t.Fatal(err)
	}
	opsCookies := consoleSessionCookies(t, "audit-export-ops")
	masterCookies := consoleSessionCookies(t, consoleAdminID)
	opsToken, _, err := CreateAPIKey("audit-export-ops-key", RoleOps, 0)
	if err != nil {
		t.Fatal(err)
	}
	masterToken, _, err := CreateAPIKey("audit-export-master-key", RoleMaster, 0)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name    string
		token   string
		cookies []*http.Cookie
		want    int
	}{
		{"anonymous", "", nil, http.StatusUnauthorized},
		{"ops-session", "", opsCookies, http.StatusForbidden},
		{"ops-bearer", opsToken, nil, http.StatusForbidden},
		{"master-bearer", masterToken, nil, http.StatusForbidden},
		{"master-session", "", masterCookies, http.StatusOK},
	}
	for _, tc := range cases {
		rec := consoleBoundaryRequest(t, http.MethodGet, "/jiying/api/audit/export", "", tc.token, tc.cookies)
		if rec.Code != tc.want {
			t.Fatalf("%s: want %d, got %d body=%s", tc.name, tc.want, rec.Code, rec.Body.String())
		}
	}

	for _, query := range []string{"/jiying/api/audit/export?format=xlsx", "/jiying/api/audit/export?since=bad", "/jiying/api/audit/export?until=bad", "/jiying/api/audit/export?limit=0", "/jiying/api/audit/export?since=2026-01-02&until=2026-01-01"} {
		rec := consoleBoundaryRequest(t, http.MethodGet, query, "", "", masterCookies)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"code":1`) {
			t.Fatalf("%s: invalid query should return API error: %s", query, rec.Body.String())
		}
	}
}

func TestAuditExportCSVJSONFiltersAndRedaction(t *testing.T) {
	setupAuditBucket(t, "audit-export-csv-json")
	now := time.Now()
	entries := []AuditEntry{
		{Time: now.Add(-4 * time.Hour).Format(time.RFC3339), Actor: "alice", Action: "feature.run", Target: "=formula", Detail: "token=secret-value", Result: "成功"},
		{Time: now.Add(-3 * time.Hour).Format(time.RFC3339), Actor: "bob", Action: "feature.toggle", Target: "plugin", Detail: "safe", Result: "成功"},
		{Time: now.Add(-2 * time.Hour).Format(time.RFC3339), Actor: "alice", Action: "feature.delete", Target: "old", Detail: "safe", Result: "成功"},
	}
	for _, entry := range entries {
		RecordAudit(entry.Actor, entry.Action, entry.Target, entry.Detail, entry.Result)
	}
	list := ListAudit(auditKeep)
	for i := range entries {
		list[i].Time = entries[i].Time
	}
	auditMu.Lock()
	auditCache.list = list
	auditMu.Unlock()

	masterCookies := consoleSessionCookies(t, consoleAdminID)
	rec := consoleBoundaryRequest(t, http.MethodGet, "/jiying/api/audit/export?format=csv&actor=Ali&action=feature&limit=2", "", "", masterCookies)
	if rec.Code != http.StatusOK {
		t.Fatalf("csv export failed: %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(rec.Header().Get("Content-Disposition"), "jiying-audit-") {
		t.Fatalf("missing export headers: %v", rec.Header())
	}
	if strings.HasPrefix(rec.Body.String(), "\ufeff") {
		t.Fatal("CSV must not include BOM")
	}
	rows, err := csv.NewReader(strings.NewReader(rec.Body.String())).ReadAll()
	if err != nil || len(rows) != 3 || strings.Join(rows[0], ",") != "time,actor,app_id,identity,channel,action,target,detail,result" {
		t.Fatalf("unexpected csv: %v rows=%v", err, rows)
	}
	if rows[1][1] != "alice" || rows[2][2] != "" || rows[1][3] != "" || rows[1][4] != "" {
		t.Fatalf("filter/columns mismatch: %v", rows)
	}
	if rows[1][6] != "'=formula" {
		t.Fatalf("formula target should be escaped: %v", rows[1])
	}
	if !strings.HasSuffix(rec.Body.String(), "\r\n") {
		t.Fatal("CSV should use CRLF")
	}

	jsonRec := consoleBoundaryRequest(t, http.MethodGet, "/jiying/api/audit/export?format=json&actor=alice&action=feature&limit=2", "", "", masterCookies)
	if jsonRec.Code != http.StatusOK {
		t.Fatalf("json export failed: %d %s", jsonRec.Code, jsonRec.Body.String())
	}
	var payload auditExportJSON
	if err := json.Unmarshal(jsonRec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("json parse failed: %v body=%s", err, jsonRec.Body.String())
	}
	if payload.Count != 2 || len(payload.Entries) != 2 || payload.Filters.Actor != "alice" || payload.Filters.Limit != 2 {
		t.Fatalf("unexpected json payload: %+v", payload)
	}
	if strings.Contains(jsonRec.Body.String(), "secret-value") {
		t.Fatalf("export leaked secret: %s", jsonRec.Body.String())
	}
	after := ListAudit(auditKeep)
	if len(after) != 5 || after[3].Action != "audit.export" || after[4].Action != "audit.export" {
		t.Fatalf("export should record itself after content generation: %+v", ListAudit(auditKeep))
	}
}
