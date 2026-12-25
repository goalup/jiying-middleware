package core

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dop251/goja"
)

func setupMediaBucket(t *testing.T, name string) {
	t.Helper()
	setupAgentBucket(t, name)
}

func TestUserUploadFile(t *testing.T) {
	setupMediaBucket(t, "media-upload")
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	var gotName, gotBody, gotCT, gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/client/temporary-files" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		gotAuth = r.Header.Get("Authorization")
		gotCT = r.Header.Get("Content-Type")
		if !strings.HasPrefix(gotCT, "multipart/form-data") {
			t.Errorf("want multipart content type, got %q", gotCT)
		}
		mr, err := r.MultipartReader()
		if err != nil {
			t.Fatalf("multipart reader: %v", err)
		}
		for {
			p, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatalf("next part: %v", err)
			}
			if p.FormName() == "file" {
				gotName = p.FileName()
				b, _ := io.ReadAll(p)
				gotBody = string(b)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"data":{"file":{"id":"fid-123","size_bytes":5}}}`))
	}))
	defer srv.Close()
	saveRelayConn(RelayConn{Account: AccountConn{BaseURL: srv.URL, Email: "e", Secret: "pw"}})
	SetUserSession("e", "tok-1")
	id, err := UserUploadFile(context.Background(), "a.txt", []byte("hello"), "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	if id != "fid-123" {
		t.Fatalf("want fid-123, got %q", id)
	}
	if gotName != "a.txt" || gotBody != "hello" || gotCT == "" || gotAuth != "Bearer tok-1" {
		t.Fatalf("upload fields mismatch: name=%q body=%q ct=%q auth=%q", gotName, gotBody, gotCT, gotAuth)
	}
}

func TestUserUploadFileRejectsEmpty(t *testing.T) {
	setupMediaBucket(t, "media-upload-empty")
	if _, err := UserUploadFile(context.Background(), "a.txt", nil, ""); err == nil {
		t.Fatal("empty content should be rejected")
	}
}

func TestAccountMediaCodeLoginRequiresCode(t *testing.T) {
	setupMediaBucket(t, "media-code-login")
	if err := saveAccountConns([]AccountConn{{
		BaseURL: "https://account.example.com", Email: "account@example.com", CodeLogin: true,
	}}); err != nil {
		t.Fatal(err)
	}
	setActiveAccountEmail("account@example.com")
	SetUserSession("", "")
	if _, err := UserUploadFile(context.Background(), "a.txt", []byte("hello"), "text/plain"); err == nil || !strings.Contains(err.Error(), "重新获取验证码") {
		t.Fatalf("验证码账号未登录时上传应要求验证码, got %v", err)
	}
	if _, err := accountReadTemporaryURL(context.Background(), "f1"); err == nil || !strings.Contains(err.Error(), "重新获取验证码") {
		t.Fatalf("验证码账号未登录时读取应要求验证码, got %v", err)
	}
}

func TestAppReadTemporaryURLAccountSessionAutoLogsIn(t *testing.T) {
	setupMediaBucket(t, "media-app-account-autologin")
	setupAccountPoolBucket(t, "media-app-account-autologin-account")
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	var loginHits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/client/auth/login":
			loginHits++
			_, _ = w.Write([]byte(`{"data":{"mobile_session":"tok-auto"}}`))
		case "/api/client/temporary-files/read-urls":
			if r.Header.Get("Authorization") != "Bearer tok-auto" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"data":{"urls":[{"file_id":"f1","url":"https://cdn.example.com/f1"}]}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	if err := saveAccountConns([]AccountConn{{
		BaseURL: srv.URL, Email: "account@example.com", Secret: "pw",
	}}); err != nil {
		t.Fatal(err)
	}
	setActiveAccountEmail("account@example.com")
	SetUserSession("", "")
	const conv = "account-auto-login-conv"
	SetUserSession("account@example.com", "tok-bootstrap")
	rememberAccountConv(conv)
	SetUserSession("", "")

	got, err := appReadTemporaryURL(context.Background(), conv, "", "f1")
	if err != nil || got != "https://cdn.example.com/f1" {
		t.Fatalf("密码账号会话应自动登录并读取: url=%q err=%v", got, err)
	}
	if loginHits != 1 {
		t.Fatalf("应自动登录一次，got %d", loginHits)
	}
}

func TestAppReadTemporaryURLAccountSessionCodeLoginRequiresCode(t *testing.T) {
	setupMediaBucket(t, "media-app-account-code")
	setupAccountPoolBucket(t, "media-app-account-code-account")
	if err := saveAccountConns([]AccountConn{{
		BaseURL: "https://account.example.com", Email: "code@example.com", CodeLogin: true,
	}}); err != nil {
		t.Fatal(err)
	}
	setActiveAccountEmail("code@example.com")
	SetUserSession("", "")
	const conv = "account-code-conv"
	SetUserSession("code@example.com", "tok-bootstrap")
	rememberAccountConv(conv)
	SetUserSession("", "")

	if _, err := appReadTemporaryURL(context.Background(), conv, "", "f1"); err == nil || !strings.Contains(err.Error(), "重新获取验证码") {
		t.Fatalf("验证码账号应提示重新获取验证码，got %v", err)
	}
}

func TestAccountReadTemporaryURL(t *testing.T) {
	setupMediaBucket(t, "media-read")
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/client/temporary-files/read-urls" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Authorization") != "Bearer tok-2" {
			t.Errorf("want bearer tok-2, got %q", r.Header.Get("Authorization"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"urls":[{"file_id":"f1","url":"https://cdn.example/x/f1","expires_at":"2026-09-25T00:00:00Z"}]}}`))
	}))
	defer srv.Close()
	saveRelayConn(RelayConn{Account: AccountConn{BaseURL: srv.URL, Email: "e", Secret: "pw"}})
	SetUserSession("e", "tok-2")
	url, err := accountReadTemporaryURL(context.Background(), "f1")
	if err != nil {
		t.Fatal(err)
	}
	if url != "https://cdn.example/x/f1" {
		t.Fatalf("unexpected url %q", url)
	}
}

func TestReadFileContent(t *testing.T) {
	setupMediaBucket(t, "media-content")
	// httptest 使用回环地址；显式打开内网例外，验证下载主流程。
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	var contentSrv *httptest.Server
	readSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/client/temporary-files/read-urls" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"urls":[{"file_id":"f1","url":"` + contentSrv.URL + `/dl","expires_at":"2026-09-25T00:00:00Z"}]}}`))
	}))
	defer readSrv.Close()
	contentSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/dl" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte("file-body"))
	}))
	defer contentSrv.Close()
	saveRelayConn(RelayConn{Account: AccountConn{BaseURL: readSrv.URL, Email: "e", Secret: "pw"}})
	SetUserSession("e", "tok-3")
	const conv = "account-media-content"
	rememberAccountConv(conv)
	data, err := ReadFileContent(context.Background(), conv, "", "f1")
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "file-body" {
		t.Fatalf("unexpected content %q", string(data))
	}
}

func TestSanitizeFilename(t *testing.T) {
	cases := map[string]string{
		"a.txt":         "a.txt",
		"../etc/passwd": "_etc_passwd",
		`win\evil`:      "win_evil",
		"":              "file",
	}
	for in, want := range cases {
		if got := sanitizeFilename(in); got != want {
			t.Errorf("sanitizeFilename(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMediaCtxRecordAndEvict(t *testing.T) {
	setupMediaBucket(t, "media-ctx")
	recordMediaCtx("c1", "m1", []string{"f1"})
	if ref, ok := mediaRefFor("c1"); !ok || ref.MessageID != "m1" || len(ref.FileIDs) != 1 || ref.FileIDs[0] != "f1" {
		t.Fatalf("media ctx not recorded: %+v", ref)
	}
	recordMediaCtx("c1", "m2", []string{"f2"})
	if ref, _ := mediaRefFor("c1"); ref.MessageID != "m2" {
		t.Fatalf("media ctx should be replaced by latest message")
	}
	mediaCtx.Lock()
	mediaCtx.items = map[string]mediaRef{}
	mediaCtx.order = nil
	mediaCtx.Unlock()
	for i := 0; i < mediaCtxCap+4; i++ {
		recordMediaCtx("mc-"+string(rune('a'+i%26)), "m", []string{"f"})
	}
	mediaCtx.Lock()
	order := len(mediaCtx.order)
	mediaCtx.Unlock()
	if order > mediaCtxCap {
		t.Fatalf("media ctx should cap at %d, got %d", mediaCtxCap, order)
	}
}

func TestGojaArgString(t *testing.T) {
	rt := goja.New()
	_ = rt.Set("x", 1)
	call := goja.FunctionCall{
		Arguments: []goja.Value{
			rt.ToValue("hello"),
			goja.Undefined(),
			goja.Null(),
		},
	}
	if got := gojaArgString(call, 0); got != "hello" {
		t.Fatalf("arg 0 = %q", got)
	}
	if got := gojaArgString(call, 1); got != "" {
		t.Fatalf("undefined arg should be empty, got %q", got)
	}
	if got := gojaArgString(call, 2); got != "" {
		t.Fatalf("null arg should be empty, got %q", got)
	}
	if got := gojaArgString(call, 9); got != "" {
		t.Fatalf("missing arg should be empty, got %q", got)
	}
}

func TestRegisterSendApisUploadBinds(t *testing.T) {
	setupMediaBucket(t, "media-js-upload")
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/client/temporary-files" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"data":{"file":{"id":"fid-js","size_bytes":3}}}`))
	}))
	defer srv.Close()
	saveRelayConn(RelayConn{Account: AccountConn{BaseURL: srv.URL, Email: "e", Secret: "pw"}})
	SetUserSession("e", "tok-js")
	out, err := evalScriptCtx(`
		result = uploadFile("n.txt", "abc", "text/plain");
	`, "", "conv-js", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if out != "fid-js" {
		t.Fatalf("uploadFile should return file id, got %q", out)
	}
	out, err = evalScriptCtx(`
		result = uploadFileBase64("n.txt", "`+base64.StdEncoding.EncodeToString([]byte("abc"))+`", "text/plain");
	`, "", "", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if out != "fid-js" {
		t.Fatalf("uploadFileBase64 should return file id, got %q", out)
	}
}

func TestReadFileContentRejectsPrivateTarget(t *testing.T) {
	setupMediaBucket(t, "media-content-ssrf")
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	readSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"urls":[{"file_id":"f1","url":"http://169.254.169.254/latest/meta-data/","expires_at":"2026-09-25T00:00:00Z"}]}}`))
	}))
	defer readSrv.Close()
	saveRelayConn(RelayConn{Account: AccountConn{BaseURL: readSrv.URL, Email: "e", Secret: "pw"}})
	SetUserSession("e", "tok-ssrf")
	const conv = "account-media-ssrf"
	rememberAccountConv(conv)
	if _, err := ReadFileContent(context.Background(), conv, "", "f1"); err == nil || !strings.Contains(err.Error(), "读取地址不可用") {
		t.Fatalf("private target must be rejected, got %v", err)
	}
}

func TestAppReadTemporaryURLDoesNotFallbackAcrossIdentity(t *testing.T) {
	setupAppPoolBucket(t, "media-read-isolation")
	t.Setenv("JIYING_ALLOW_PRIVATE_HOSTS", "1")
	const conv = "47f5c179-5d06-42fd-8a06-736866d190e0"

	// 应用归属会话缺少消息上下文时，必须失败，不能转用账号通道。
	rememberConvApp(conv, "app-a")
	SetUserSession("account@example.com", "tok")
	defer SetUserSession("", "")
	accountServerHit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		accountServerHit = true
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	if err := saveAccountConns([]AccountConn{{BaseURL: srv.URL, Email: "account@example.com", Secret: "pw"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := appReadTemporaryURL(context.Background(), conv, "", "f1"); err == nil || !strings.Contains(err.Error(), "缺少消息上下文") {
		t.Fatalf("应用会话不得回退账号通道, got %v", err)
	}
	if accountServerHit {
		t.Fatal("应用会话失败时不应请求账号通道")
	}

	// 账号会话失败时也不得回退应用通道。
	rememberAccountConv(conv)
	setActiveAccountEmail("account@example.com")
	SetUserSession("account@example.com", "tok")
	if _, err := appReadTemporaryURL(context.Background(), conv, "", "f1"); err == nil || !accountServerHit || !strings.Contains(err.Error(), "HTTP 500") {
		t.Fatalf("账号会话应只走账号通道, got %v hit=%v", err, accountServerHit)
	}
}

func TestAppReadTemporaryURLUnknownMultiAppFailsClosed(t *testing.T) {
	setupAppPoolBucket(t, "media-read-unknown")
	const conv = "47f5c179-5d06-42fd-8a06-736866d190e0"
	appConnPool.mu.Lock()
	appConnPool.items["app-a"] = &appRuntime{cfg: AppConn{AppID: "app-a"}, client: NewJiyingClient(JiyingConfig{AppID: "app-a"}, nil)}
	appConnPool.items["app-b"] = &appRuntime{cfg: AppConn{AppID: "app-b"}, client: NewJiyingClient(JiyingConfig{AppID: "app-b"}, nil)}
	appConnPool.defaultID = "app-a"
	appConnPool.syncDefaultLocked()
	appConnPool.mu.Unlock()
	if _, err := appReadTemporaryURL(context.Background(), conv, "m1", "f1"); err == nil || !strings.Contains(err.Error(), "无法确定临时文件会话归属") {
		t.Fatalf("多应用未知会话应失败关闭, got %v", err)
	}
}

func TestAppMediaBuilderUsesKnownConversationMessageContext(t *testing.T) {
	setupAppPoolBucket(t, "media-app-context")
	const conv = "47f5c179-5d06-42fd-8a06-736866d190e0"
	client, rec := rpcTestClient(t, func(method string, _ json.RawMessage) (bool, string, json.RawMessage) {
		if method != "temporary_files.read_urls" {
			return false, "unexpected", nil
		}
		return true, "", json.RawMessage(`{"urls":[{"file_id":"f1","url":"https://cdn.example/f1"}]}`)
	})
	appConnPool.mu.Lock()
	appConnPool.items["app-a"] = &appRuntime{cfg: AppConn{AppID: "app-a"}, client: client}
	appConnPool.defaultID = "app-a"
	appConnPool.syncDefaultLocked()
	appConnPool.mu.Unlock()
	rememberConvApp(conv, "app-a")
	recordMediaCtx(conv, "m-known", []string{"f1"})

	message, err := buildImageMessage(context.Background(), conv, "f1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := message["content"]; got != "https://cdn.example/f1" {
		t.Fatalf("图片地址错误: %v", got)
	}
	var payload struct {
		ConversationID string   `json:"conversation_id"`
		MessageID      string   `json:"message_id"`
		FileIDs        []string `json:"file_ids"`
	}
	if err := json.Unmarshal(rec.payload("temporary_files.read_urls"), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.ConversationID != conv || payload.MessageID != "m-known" || len(payload.FileIDs) != 1 || payload.FileIDs[0] != "f1" {
		t.Fatalf("应用媒体读取缺少会话上下文: %+v", payload)
	}
}
