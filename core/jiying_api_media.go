// jiying_api_media.go: 媒体上传、base64 解码与图片/文件/卡片等发送 API。
package core

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

func jiyingAPISendMedia(c *gin.Context, action string, message map[string]any) {
	convID := strings.TrimSpace(c.PostForm("conversation_id"))
	if convID == "" {
		jiyingErr(c, "缺少会话")
		return
	}
	if !requireConversationRole(c, convID, RoleOps) {
		return
	}
	if !conversationSendable(convID) {
		jiyingErr(c, "即应未连接")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	if _, err := SendMediaToConv(ctx, convID, strings.TrimSpace(c.PostForm("reply_to")), message); err != nil {
		RouteAudit(c, action, convID, "", "失败: "+err.Error())
		jiyingErr(c, err.Error())
		return
	}
	RouteAudit(c, action, convID, "", "成功")
	jiyingJSON(c, "ok")
}

// jiyingAPISendResolvedMedia 用于 media 消息体需先解析可拉取 URL 的场景。
func jiyingAPISendResolvedMedia(c *gin.Context, action string, build func(ctx context.Context) (map[string]any, error)) {
	convID := strings.TrimSpace(c.PostForm("conversation_id"))
	if convID == "" {
		jiyingErr(c, "缺少会话")
		return
	}
	if !requireConversationRole(c, convID, RoleOps) {
		return
	}
	if !conversationSendable(convID) {
		jiyingErr(c, "即应未连接")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 20*time.Second)
	defer cancel()
	message, err := build(ctx)
	if err != nil {
		RouteAudit(c, action, convID, "", "失败: "+err.Error())
		jiyingErr(c, err.Error())
		return
	}
	if _, err := SendMediaToConv(ctx, convID, strings.TrimSpace(c.PostForm("reply_to")), message); err != nil {
		RouteAudit(c, action, convID, "", "失败: "+err.Error())
		jiyingErr(c, err.Error())
		return
	}
	RouteAudit(c, action, convID, "", "成功")
	jiyingJSON(c, "ok")
}

func jiyingAPISendImage(c *gin.Context) {
	src := strings.TrimSpace(c.PostForm("url"))
	if src == "" {
		src = strings.TrimSpace(c.PostForm("file_id"))
	}
	if src == "" {
		jiyingErr(c, "缺少 url 或 file_id")
		return
	}
	jiyingAPISendResolvedMedia(c, "media.image", func(ctx context.Context) (map[string]any, error) {
		return buildImageMessage(ctx, strings.TrimSpace(c.PostForm("conversation_id")), src, c.PostForm("caption"), c.PostForm("caption_type"))
	})
}

const (
	maxUploadBytes        = 20 << 20
	maxUploadRequestBytes = 30 << 20
)

// uploadSlots 限制并发上传数，避免多个大文件同时解码与缓冲放大内存峰值。
var uploadSlots = make(chan struct{}, 2)

// cleanUploadContentType 限制类型长度并校验语法，非法值回退为二进制流。
func cleanUploadContentType(v string) string {
	v = strings.TrimSpace(v)
	if v == "" || len(v) > 100 || strings.ContainsAny(v, "\r\n") {
		return "application/octet-stream"
	}
	if _, _, err := mime.ParseMediaType(v); err != nil {
		return "application/octet-stream"
	}
	return v
}

func decodeUploadBase64(v string) ([]byte, error) {
	v = strings.TrimSpace(v)
	v = strings.NewReplacer("\r", "", "\n", "").Replace(v)
	if v == "" {
		return nil, fmt.Errorf("缺少文件内容")
	}
	if data, err := base64.StdEncoding.DecodeString(v); err == nil {
		return data, nil
	}
	if data, err := base64.RawStdEncoding.DecodeString(v); err == nil {
		return data, nil
	}
	return nil, fmt.Errorf("文件内容不是合法的 base64")
}

// jiyingAPIUpload 上传临时文件并返回 file_id，供 send/file 等接口引用。
// 支持 multipart 的 file 字段，或表单字段 name/content_type/data_base64。
func jiyingAPIUpload(c *gin.Context) {
	select {
	case uploadSlots <- struct{}{}:
		defer func() { <-uploadSlots }()
	default:
		jiyingErr(c, "上传任务繁忙，请稍后重试")
		return
	}
	if c.Request.ContentLength > maxUploadRequestBytes {
		jiyingErr(c, fmt.Sprintf("上传内容过大，最大 %d MB", maxUploadBytes>>20))
		return
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxUploadRequestBytes)
	name := strings.TrimSpace(c.PostForm("name"))
	contentType := strings.TrimSpace(c.PostForm("content_type"))
	var (
		data []byte
		err  error
	)
	if strings.HasPrefix(c.ContentType(), "multipart/form-data") {
		fh, ferr := c.FormFile("file")
		if ferr != nil {
			jiyingErr(c, "读取上传文件失败: "+ferr.Error())
			return
		}
		if fh.Size > maxUploadBytes {
			jiyingErr(c, fmt.Sprintf("上传内容过大，最大 %d MB", maxUploadBytes>>20))
			return
		}
		f, oerr := fh.Open()
		if oerr != nil {
			jiyingErr(c, "读取上传文件失败: "+oerr.Error())
			return
		}
		data, err = io.ReadAll(io.LimitReader(f, maxUploadBytes+1))
		f.Close()
		if err != nil {
			jiyingErr(c, "读取上传文件失败: "+err.Error())
			return
		}
		if len(data) > maxUploadBytes {
			jiyingErr(c, fmt.Sprintf("上传内容过大，最大 %d MB", maxUploadBytes>>20))
			return
		}
		if name == "" {
			name = fh.Filename
		}
		if contentType == "" {
			contentType = fh.Header.Get("Content-Type")
		}
	} else {
		raw := c.PostForm("data_base64")
		if raw == "" {
			raw = c.PostForm("content_base64")
		}
		data, err = decodeUploadBase64(raw)
		if err != nil {
			jiyingErr(c, err.Error())
			return
		}
		if len(data) > maxUploadBytes {
			jiyingErr(c, fmt.Sprintf("上传内容过大，最大 %d MB", maxUploadBytes>>20))
			return
		}
	}
	if len(data) == 0 {
		jiyingErr(c, "上传内容为空")
		return
	}
	if strings.TrimSpace(name) == "" {
		jiyingErr(c, "请填写文件名")
		return
	}
	name = sanitizeFilename(name)
	contentType = cleanUploadContentType(contentType)
	ctx, cancel := context.WithTimeout(c.Request.Context(), 30*time.Second)
	defer cancel()
	fileID, err := UserUploadFile(ctx, name, data, contentType)
	if err != nil {
		RecordAudit(consoleUser(c), "file.upload", name, fmt.Sprintf("%d bytes", len(data)), "失败: "+err.Error())
		jiyingErr(c, err.Error())
		return
	}
	RecordAudit(consoleUser(c), "file.upload", name, fmt.Sprintf("%d bytes · %s", len(data), contentType), "成功")
	jiyingJSON(c, gin.H{"file_id": fileID, "name": name, "size": len(data), "content_type": contentType})
}

func jiyingAPISendFile(c *gin.Context) {
	src := strings.TrimSpace(c.PostForm("url"))
	if src == "" {
		src = strings.TrimSpace(c.PostForm("file_id"))
	}
	if src == "" {
		jiyingErr(c, "缺少 url 或 file_id")
		return
	}
	var size int64
	fmt.Sscan(c.PostForm("size"), &size)
	jiyingAPISendResolvedMedia(c, "media.file", func(ctx context.Context) (map[string]any, error) {
		return buildFileMessage(ctx, strings.TrimSpace(c.PostForm("conversation_id")), src, c.PostForm("name"), size)
	})
}

func jiyingAPISendCard(c *gin.Context) {
	title := strings.TrimSpace(c.PostForm("title"))
	if title == "" {
		jiyingErr(c, "缺少标题")
		return
	}
	jiyingAPISendMedia(c, "media.card", CardMessage(title, c.PostForm("description"), c.PostForm("url")))
}

func jiyingAPISendMarkdown(c *gin.Context) {
	content := strings.TrimSpace(c.PostForm("content"))
	if content == "" {
		content = strings.TrimSpace(c.PostForm("text"))
	}
	if content == "" {
		jiyingErr(c, "缺少内容")
		return
	}
	jiyingAPISendMedia(c, "media.markdown", MarkdownMessage(content))
}

func jiyingAPISendLink(c *gin.Context) {
	url := strings.TrimSpace(c.PostForm("url"))
	if url == "" {
		jiyingErr(c, "缺少链接")
		return
	}
	jiyingAPISendMedia(c, "media.link", LinkMessage(url, c.PostForm("title")))
}

func jiyingAPISendChart(c *gin.Context) {
	title := strings.TrimSpace(c.PostForm("title"))
	if title == "" {
		jiyingErr(c, "缺少标题")
		return
	}
	data := map[string]any{}
	if raw := strings.TrimSpace(c.PostForm("data")); raw != "" {
		if err := json.Unmarshal([]byte(raw), &data); err != nil {
			jiyingErr(c, "图表数据不是合法 JSON")
			return
		}
	}
	jiyingAPISendMedia(c, "media.chart", ChartMessage(c.PostForm("chart_type"), title, c.PostForm("description"), data))
}
