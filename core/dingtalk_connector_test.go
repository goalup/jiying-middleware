package core

import (
	"testing"
	"time"
)

func stubDingTalkSelfIdentity(t *testing.T, name, openID string) {
	t.Helper()
	old := dingTalkSelfIdentityLoader
	dingTalkSelfIdentityLoader = func() (string, string) { return name, openID }
	t.Cleanup(func() { dingTalkSelfIdentityLoader = old })
}

func TestIngestEventDeduplicatesWithoutServerID(t *testing.T) {
	stubDingTalkSelfIdentity(t, "胡翔", "")
	d := &dingTalkConnector{seen: map[string]time.Time{}}
	base := DingTalkEvent{Type: "message", ConversationID: "c1", Sender: "张三", Content: "第一条", ReceivedAt: "2026-10-23T10:00:00Z"}
	d.ingestEvent(base)
	d.ingestEvent(base)
	if len(d.events) != 1 {
		t.Fatalf("same event should be deduplicated, got %d", len(d.events))
	}
	other := base
	other.Content = "同一秒的第二条"
	d.ingestEvent(other)
	if len(d.events) != 2 {
		t.Fatalf("different content in the same second must not be dropped, got %d", len(d.events))
	}
	withID := base
	withID.ID = "ev-1"
	d.ingestEvent(withID)
	d.ingestEvent(withID)
	if len(d.events) != 3 {
		t.Fatalf("event with server id should also deduplicate, got %d", len(d.events))
	}
}

func TestIngestEventDropsSelfMessages(t *testing.T) {
	stubDingTalkSelfIdentity(t, "胡翔", "")
	d := &dingTalkConnector{seen: map[string]time.Time{}}
	selfEvent := DingTalkEvent{
		Type: "user_im_message_receive_o2o_all", Reason: "dm", ID: "self-msg-1",
		ConversationID: "dm-1", Sender: "胡翔", SenderOpenID: "self-open-id",
		Content: "hi", ReceivedAt: "2026-12-31T15:00:00+08:00",
	}
	d.ingestEvent(selfEvent)
	if len(d.events) != 0 {
		t.Fatalf("自己发出的消息不应入库: %+v", d.events)
	}
	peerEvent := selfEvent
	peerEvent.ID = "peer-msg-1"
	peerEvent.Sender = "邬子悦"
	peerEvent.SenderOpenID = "peer-open-id"
	peerEvent.Content = "你好"
	d.ingestEvent(peerEvent)
	if len(d.events) != 1 || d.events[0].ID != "peer-msg-1" {
		t.Fatalf("对方消息应正常入库: %+v", d.events)
	}
	// 自己的 open ID 已从首条自身消息学习到；即使显示名变化也不能回显。
	renamedSelf := selfEvent
	renamedSelf.ID = "self-msg-2"
	renamedSelf.Sender = "胡翔（改）"
	d.ingestEvent(renamedSelf)
	if len(d.events) != 1 {
		t.Fatalf("同一自身 open ID 的消息应继续过滤: %+v", d.events)
	}
}

func TestParseDingTalkSelfIdentity(t *testing.T) {
	raw := `{"success":true,"currentProfile":"corp:u1","profiles":[
		{"profile":"corp:u0","userName":"旧账号","isCurrent":false},
		{"profile":"corp:u1","userName":"胡翔","openDingTalkId":"self-id","isCurrent":true}]}`
	if name, openID := parseDingTalkSelfProfile(raw); name != "胡翔" || openID != "self-id" {
		t.Fatalf("当前账号解析错误: name=%q openID=%q", name, openID)
	}
	if name := parseDingTalkSelfName(`{"ok":true,"data":{"name":"胡翔"}}`); name != "胡翔" {
		t.Fatalf("contact +me 名称解析错误: %q", name)
	}
}
