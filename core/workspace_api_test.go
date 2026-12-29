package core

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

func TestWorkspaceMarkdownUpdateYjsMatchesProbe(t *testing.T) {
	got := workspaceMarkdownUpdateYjs("hello **world**\n", 12345)
	want := "0101b960000401086d61726b646f776e1068656c6c6f202a2a776f726c642a2a0a00"
	if hex.EncodeToString(got) != want {
		t.Fatalf("yjs update mismatch:\n got %x\nwant %s", got, want)
	}
}

func TestParseWorkspaceFolderPath(t *testing.T) {
	got, err := parseWorkspaceFolderPath("周报/2026")
	if err != nil || len(got) != 2 || got[0] != "周报" || got[1] != "2026" {
		t.Fatalf("unexpected path: %v err=%v", got, err)
	}
	got, err = parseWorkspaceFolderPath(`["团队周报", "Q4"]`)
	if err != nil || len(got) != 2 || got[0] != "团队周报" || got[1] != "Q4" {
		t.Fatalf("json path mismatch: %v err=%v", got, err)
	}
	got, err = parseWorkspaceFolderPath("周报 > 2026\\第53周")
	if err != nil || len(got) != 3 {
		t.Fatalf("separator path mismatch: %v err=%v", got, err)
	}
	if _, err := parseWorkspaceFolderPath("周报/../秘密"); err == nil {
		t.Fatal("want error for dotdot segment")
	}
	deep := strings.Repeat("a/", 65)
	if _, err := parseWorkspaceFolderPath(deep); err == nil {
		t.Fatal("want error for depth > 64")
	}
}

func TestWorkspaceResolveProject(t *testing.T) {
	personal := &workspaceProject{ID: "p-personal", Name: "个人工作区", IsPersonal: true}
	team := []workspaceProject{{ID: "p-team", Name: "研发团队"}, {ID: "p-dup", Name: "同名"}, {ID: "p-dup2", Name: "同名"}}
	for _, selector := range []string{"", "personal", "me", "个人工作区", "P-PERSONAL"} {
		got, err := workspaceResolveProject(selector, personal, team)
		if err != nil || got.ID != "p-personal" {
			t.Fatalf("selector %q: got %+v err=%v", selector, got, err)
		}
	}
	got, err := workspaceResolveProject("研发团队", personal, team)
	if err != nil || got.ID != "p-team" {
		t.Fatalf("team name: got %+v err=%v", got, err)
	}
	got, err = workspaceResolveProject("p-team", personal, team)
	if err != nil || got.ID != "p-team" {
		t.Fatalf("team id: got %+v err=%v", got, err)
	}
	if _, err := workspaceResolveProject("同名", personal, team); err == nil || !strings.Contains(err.Error(), "多个同名") {
		t.Fatalf("duplicate name error = %v", err)
	}
	if _, err := workspaceResolveProject("不存在", personal, team); err == nil || !strings.Contains(err.Error(), "可用工作区") {
		t.Fatalf("missing error = %v", err)
	}
}

type fakeWorkspaceState struct {
	mu       sync.Mutex
	docs     map[string][]workspaceDocument
	seq      int
	wsWrites []fakeWorkspaceWrite
}

type fakeWorkspaceWrite struct {
	docID   string
	text    string
	cookie  string
	origin  string
	updated bool
}

type fakeWorkspaceServer struct {
	*httptest.Server
	state *fakeWorkspaceState
}

func newFakeWorkspaceServer(t *testing.T) *fakeWorkspaceServer {
	t.Helper()
	st := &fakeWorkspaceState{docs: map[string][]workspaceDocument{
		"11111111-1111-1111-1111-111111111111": {{ID: "f-root-existing", ProjectID: "11111111-1111-1111-1111-111111111111", Kind: "folder", Title: "已有目录", CreatedAt: "2026-12-20T10:00:00+08:00", UpdatedAt: "2026-12-20T10:00:00+08:00"}},
		"22222222-2222-2222-2222-222222222222": {},
	}}
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/client/projects", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-1" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"success":false,"error":{"code":"UNAUTHORIZED","message":"未登录"}}`))
			return
		}
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		writeJSON(w, map[string]any{"success": true, "data": map[string]any{
			"personal_project": map[string]any{"id": "11111111-1111-1111-1111-111111111111", "name": "个人工作区", "description": "", "avatar": "/avatars/me.png", "is_personal": true, "updated_at": "2026-12-28T10:00:00+08:00"},
			"projects": []map[string]any{
				{"id": "22222222-2222-2222-2222-222222222222", "name": "研发团队", "description": "团队空间", "avatar": "/avatars/team.png", "is_personal": false, "updated_at": "2026-12-27T10:00:00+08:00"},
			},
			"next_cursor": "",
		}})
	})
	docPathPrefix := "/api/client/projects/"
	docPathSuffix := "/documents"
	mux.HandleFunc(docPathPrefix, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-1" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"success":false,"error":{"code":"UNAUTHORIZED","message":"未登录"}}`))
			return
		}
		if !strings.HasPrefix(r.URL.Path, docPathPrefix) || !strings.HasSuffix(r.URL.Path, docPathSuffix) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		pid := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, docPathPrefix), docPathSuffix)
		switch r.Method {
		case http.MethodGet:
			st.mu.Lock()
			list := append([]workspaceDocument{}, st.docs[pid]...)
			st.mu.Unlock()
			writeJSON(w, map[string]any{"success": true, "data": map[string]any{"documents": list}})
		case http.MethodPost:
			var body struct {
				Kind         string `json:"kind"`
				Title        string `json:"title"`
				ParentID     string `json:"parent_id"`
				DocumentType string `json:"document_type"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			st.mu.Lock()
			st.seq++
			id := fmt.Sprintf("00000000-0000-0000-0000-%012d", st.seq)
			node := workspaceDocument{ID: id, ProjectID: pid, ParentID: body.ParentID, Kind: body.Kind, DocumentType: body.DocumentType, Title: body.Title, CreatedAt: "2026-12-29T10:00:00+08:00", UpdatedAt: "2026-12-29T10:00:00+08:00", Creator: workspaceUser{ID: "u1", Name: "我", Nickname: "我", Avatar: "/avatars/me.png"}, UpdatedBy: workspaceUser{ID: "u1", Name: "我", Nickname: "我", Avatar: "/avatars/me.png"}}
			st.docs[pid] = append(st.docs[pid], node)
			st.mu.Unlock()
			writeJSON(w, map[string]any{"success": true, "data": node})
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
	mux.HandleFunc("/api/client/document/collaboration", func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		var write fakeWorkspaceWrite
		write.cookie = r.Header.Get("Cookie")
		write.origin = r.Header.Get("Origin")
		_, authData, err := conn.ReadMessage()
		if err != nil {
			return
		}
		docID, ok := fakeFrameString(authData, 0)
		if !ok {
			return
		}
		if err := conn.WriteMessage(websocket.BinaryMessage, fakeAuthAck(docID)); err != nil {
			return
		}
		if _, _, err := conn.ReadMessage(); err != nil { // sync step 1
			return
		}
		if err := conn.WriteMessage(websocket.BinaryMessage, fakeSyncStep2(docID)); err != nil {
			return
		}
		_, updateData, err := conn.ReadMessage()
		if err != nil {
			return
		}
		text, ok := fakeDecodeUpdateText(updateData, docID)
		if !ok {
			return
		}
		write.docID = docID
		write.text = text
		write.updated = true
		st.mu.Lock()
		st.wsWrites = append(st.wsWrites, write)
		st.mu.Unlock()
		if err := conn.WriteMessage(websocket.BinaryMessage, fakeSyncStatus(docID, 1)); err != nil {
			return
		}
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	})
	srv := httptest.NewServer(mux)
	return &fakeWorkspaceServer{Server: srv, state: st}
}

func writeJSON(w http.ResponseWriter, payload any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(payload)
}

func fakeFrame(docID string, msgType, subType uint64, payload ...[]byte) []byte {
	out := appendWorkspaceVarString(nil, docID)
	out = appendWorkspaceVarUint(out, msgType)
	out = appendWorkspaceVarUint(out, subType)
	for _, p := range payload {
		out = append(out, p...)
	}
	return out
}

func fakeAuthAck(docID string) []byte {
	return fakeFrame(docID, 2, 2, appendWorkspaceVarString(nil, "read-write"))
}

func fakeSyncStep2(docID string) []byte {
	return fakeFrame(docID, 0, 1, appendWorkspaceVarBytes(nil, []byte{0, 0}))
}

func fakeSyncStatus(docID string, applied uint64) []byte {
	return fakeFrame(docID, 8, applied)
}

func fakeFrameString(data []byte, index int) (string, bool) {
	r := workspaceYReader{data: data}
	for i := 0; i <= index; i++ {
		s, ok := r.varString()
		if !ok {
			return "", false
		}
		if i == index {
			return s, true
		}
	}
	return "", false
}

func fakeDecodeUpdateText(frame []byte, wantDocID string) (string, bool) {
	r := workspaceYReader{data: frame}
	docID, ok := r.varString()
	if !ok || docID != wantDocID {
		return "", false
	}
	msgType, _ := r.varUint()
	subType, _ := r.varUint()
	if msgType != 0 || subType != 1 {
		return "", false
	}
	length, ok := r.varUint()
	if !ok || length > uint64(len(r.data)-r.pos) {
		return "", false
	}
	update := r.data[r.pos : r.pos+int(length)]
	if len(r.data) != r.pos+int(length) {
		return "", false
	}
	ur := workspaceYReader{data: update}
	if _, ok := ur.varUint(); !ok { // client count
		return "", false
	}
	if _, ok := ur.varUint(); !ok { // struct count
		return "", false
	}
	if _, ok := ur.varUint(); !ok { // client id
		return "", false
	}
	if _, ok := ur.varUint(); !ok { // clock
		return "", false
	}
	info, _ := ur.varUint()
	if info != 4 {
		return "", false
	}
	if _, ok := ur.varUint(); !ok { // parentInfo
		return "", false
	}
	root, ok := ur.varString()
	if !ok || root != "markdown" {
		return "", false
	}
	text, ok := ur.varString()
	return text, ok
}

func setupWorkspaceTest(t *testing.T, name string) *fakeWorkspaceServer {
	t.Helper()
	setupAppPoolBucket(t, name)
	t.Setenv("JIYING_ACCOUNT_ENABLED", "true")
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	t.Setenv("JIYING_WORKSPACE_STORE_WAIT_MS", "2")
	clearSessionSnapshot("")
	fake := newFakeWorkspaceServer(t)
	saveRelayConn(RelayConn{Account: AccountConn{BaseURL: fake.URL, Email: "e", Secret: "pw"}})
	SetUserSession("e", "tok-1")
	t.Cleanup(func() {
		clearSessionSnapshot("")
		fake.Close()
	})
	return fake
}

type workspaceCreateResp struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
	Data struct {
		DryRun         bool                `json:"dry_run"`
		Project        workspaceProject    `json:"project"`
		FolderPath     []string            `json:"folder_path"`
		FolderID       string              `json:"folder_id"`
		CreatedFolders []workspaceDocument `json:"created_folders"`
		MissingFolders []string            `json:"missing_folders"`
		Document       *workspaceDocument  `json:"document"`
		Existing       bool                `json:"existing"`
		ContentWritten bool                `json:"content_written"`
		ContentBytes   int                 `json:"content_bytes"`
		WebURL         string              `json:"web_url"`
		ProjectURL     string              `json:"project_url"`
	} `json:"data"`
}

func callWorkspaceCreateDoc(t *testing.T, form url.Values) workspaceCreateResp {
	t.Helper()
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	req := httptest.NewRequest(http.MethodPost, "/jiying/api/workspace/documents/create", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	c.Request = req
	c.Set(ctxAPIKeyScope, RoleOps)
	jiyingAPIWorkspaceCreateDocument(c)
	var resp workspaceCreateResp
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v body=%s", err, rec.Body.String())
	}
	return resp
}

func callWorkspaceCreateFolder(t *testing.T, form url.Values) (int, string, map[string]any) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	req := httptest.NewRequest(http.MethodPost, "/jiying/api/workspace/folders/create", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	c.Request = req
	c.Set(ctxAPIKeyScope, RoleOps)
	jiyingAPIWorkspaceCreateFolder(c)
	var resp map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	code := 0
	if v, ok := resp["code"].(float64); ok {
		code = int(v)
	}
	msg, _ := resp["msg"].(string)
	data, _ := resp["data"].(map[string]any)
	return code, msg, data
}

func TestWorkspaceCreateDocumentEndToEnd(t *testing.T) {
	fake := setupWorkspaceTest(t, "workspace-create-e2e")
	content := "# 2026-W53 周报\n\n- 完成工作区文档接口\n- 支持 Markdown 正文写入\n"

	// dry-run 不创建任何目录或文档。
	resp := callWorkspaceCreateDoc(t, url.Values{
		"workspace": {"personal"}, "folder_path": {"周报/2026"}, "title": {"2026-W53 周报"}, "content": {content}, "dry_run": {"true"},
	})
	if resp.Code != 200 || !resp.Data.DryRun {
		t.Fatalf("dry-run response: %+v", resp)
	}
	if len(resp.Data.CreatedFolders) != 0 || len(resp.Data.MissingFolders) != 2 || resp.Data.MissingFolders[0] != "周报" || resp.Data.MissingFolders[1] != "2026" {
		t.Fatalf("dry-run folders mismatch: %+v", resp.Data)
	}
	if resp.Data.Document != nil || resp.Data.ContentWritten {
		t.Fatalf("dry-run should not create document: %+v", resp.Data)
	}
	fake.state.mu.Lock()
	beforeDocs := len(fake.state.docs["11111111-1111-1111-1111-111111111111"])
	fake.state.mu.Unlock()
	if beforeDocs != 1 {
		t.Fatalf("dry-run modified upstream docs: %d", beforeDocs)
	}

	// 正式创建：自动建两级目录并写入正文。
	resp = callWorkspaceCreateDoc(t, url.Values{
		"workspace": {"personal"}, "folder_path": {"周报/2026"}, "title": {"2026-W53 周报"}, "content": {content},
	})
	if resp.Code != 200 || resp.Data.Document == nil || !resp.Data.ContentWritten || resp.Data.ContentBytes != len(content) {
		t.Fatalf("create response: %+v msg=%s", resp, resp.Msg)
	}
	if resp.Data.Project.ID != "11111111-1111-1111-1111-111111111111" || len(resp.Data.CreatedFolders) != 2 {
		t.Fatalf("project/created folders mismatch: %+v", resp.Data)
	}
	if resp.Data.Project.Avatar != fake.URL+"/avatars/me.png" {
		t.Fatalf("avatar not normalized: %q", resp.Data.Project.Avatar)
	}
	if !strings.HasSuffix(resp.Data.WebURL, "/documents/markdown/"+resp.Data.Document.ID) {
		t.Fatalf("web url mismatch: %q", resp.Data.WebURL)
	}
	if resp.Data.Document.DocumentType != "markdown" || resp.Data.Document.Creator.Avatar != fake.URL+"/avatars/me.png" {
		t.Fatalf("document fields mismatch: %+v", resp.Data.Document)
	}
	fake.state.mu.Lock()
	writes := append([]fakeWorkspaceWrite{}, fake.state.wsWrites...)
	fake.state.mu.Unlock()
	if len(writes) != 1 || writes[0].docID != resp.Data.Document.ID || writes[0].text != content {
		t.Fatalf("ws writes mismatch: %+v", writes)
	}
	if !strings.Contains(writes[0].cookie, "user_session=tok-1") {
		t.Fatalf("ws cookie missing session: %q", writes[0].cookie)
	}
	if writes[0].origin != fake.URL {
		t.Fatalf("ws origin mismatch: %q want %q", writes[0].origin, fake.URL)
	}

	// 同名冲突默认报错，不覆盖已有文档。
	conflict := callWorkspaceCreateDoc(t, url.Values{
		"workspace": {"personal"}, "folder_path": {"周报/2026"}, "title": {"2026-W53 周报"}, "content": {"新内容"},
	})
	if conflict.Code == 200 || !strings.Contains(conflict.Msg, "同名文档") || !strings.Contains(conflict.Msg, resp.Data.Document.ID) {
		t.Fatalf("conflict response: %+v", conflict)
	}
	// on_conflict=return 直接返回已有文档，不产生第二次正文写入。
	same := callWorkspaceCreateDoc(t, url.Values{
		"workspace": {"personal"}, "folder_path": {"周报/2026"}, "title": {"2026-W53 周报"}, "on_conflict": {"return"},
	})
	if same.Code != 200 || !same.Data.Existing || same.Data.Document == nil || same.Data.Document.ID != resp.Data.Document.ID || same.Data.ContentWritten {
		t.Fatalf("return existing response: %+v", same)
	}
	fake.state.mu.Lock()
	writeCount := len(fake.state.wsWrites)
	fake.state.mu.Unlock()
	if writeCount != 1 {
		t.Fatalf("on_conflict=return wrote content again: %d", writeCount)
	}

	// 团队项目同名选择、无正文创建富文本文档也走同一接口。
	team := callWorkspaceCreateDoc(t, url.Values{
		"workspace": {"研发团队"}, "folder_path": {"周报"}, "title": {"团队周报"}, "document_type": {"markdown"}, "content": {"# 团队周报\n"},
	})
	if team.Code != 200 || team.Data.Project.ID != "22222222-2222-2222-2222-222222222222" || !team.Data.ContentWritten {
		t.Fatalf("team create response: %+v msg=%s", team, team.Msg)
	}
	rich := callWorkspaceCreateDoc(t, url.Values{
		"workspace": {"22222222-2222-2222-2222-222222222222"}, "title": {"空富文本"}, "document_type": {"document"},
	})
	if rich.Code != 200 || rich.Data.Document == nil || rich.Data.ContentWritten || !strings.HasSuffix(rich.Data.WebURL, "/documents/document/"+rich.Data.Document.ID) {
		t.Fatalf("rich document create response: %+v msg=%s", rich, rich.Msg)
	}
	badRich := callWorkspaceCreateDoc(t, url.Values{
		"workspace": {"personal"}, "title": {"富文本带正文"}, "document_type": {"document"}, "content": {"no"},
	})
	if badRich.Code == 200 || !strings.Contains(badRich.Msg, "富文本文档暂不支持") {
		t.Fatalf("rich content validation response: %+v", badRich)
	}
	if resp := callWorkspaceCreateDoc(t, url.Values{"personal": {"x"}}); resp.Code == 200 {
		t.Fatalf("missing title should fail: %+v", resp)
	}
}

func TestWorkspaceFolderCreateAndRootConflict(t *testing.T) {
	_ = setupWorkspaceTest(t, "workspace-folder-e2e")
	code, msg, data := callWorkspaceCreateFolder(t, url.Values{"workspace": {"personal"}, "folder_path": {"周报"}, "title": {"2026"}})
	if code != 200 || data["folder"] == nil {
		t.Fatalf("create folder failed: code=%d msg=%s data=%v", code, msg, data)
	}
	code, msg, _ = callWorkspaceCreateFolder(t, url.Values{"workspace": {"personal"}, "folder_path": {"周报"}, "title": {"2026"}})
	if code == 200 || !strings.Contains(msg, "同名目录") {
		t.Fatalf("duplicate folder should fail: code=%d msg=%s", code, msg)
	}
	code, msg, data = callWorkspaceCreateFolder(t, url.Values{"workspace": {"personal"}, "title": {"已有目录"}})
	if code == 200 || !strings.Contains(msg, "同名目录") {
		t.Fatalf("existing root folder should conflict: code=%d msg=%s data=%v", code, msg, data)
	}
}
