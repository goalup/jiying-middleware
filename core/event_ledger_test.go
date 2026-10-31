package core

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"
)

func TestEventLedgerSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("JIYING_DATA", dir)
	BucketApp, _ = MakeBucket("jiying-ledger-restart", 6)

	c1 := NewJiyingClient(JiyingConfig{AppID: "app1"}, nil)
	c1.markProcessed(7)

	// 模拟进程重启：同一份本地存储，新的客户端实例。
	c2 := NewJiyingClient(JiyingConfig{AppID: "app1"}, nil)
	c2.loadAcks()
	if !c2.seenCursor(7) {
		t.Fatal("重启后应识别已处理事件")
	}
	if c2.seenCursor(6) {
		t.Fatal("未处理的 cursor 不应被误判为已处理")
	}
}

func TestAckSkipsAtOrBelowWatermark(t *testing.T) {
	c := NewJiyingClient(JiyingConfig{AppID: "app"}, nil)
	c.ackWatermark = 10
	if err := c.Ack(context.Background(), 5); err != nil {
		t.Fatal(err)
	}
}

func TestEventLedgerPrunesToBound(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("JIYING_DATA", dir)
	BucketApp, _ = MakeBucket("jiying-ledger-prune", 6)

	c := NewJiyingClient(JiyingConfig{AppID: "app"}, nil)
	for i := int64(1); i <= eventLedgerMax+10; i++ {
		c.markProcessed(i)
	}
	list := parseCursors(BucketApp.GetString("jiying_evt_app"))
	if len(list) != eventLedgerMax {
		t.Fatalf("台账长度=%d 期望 %d", len(list), eventLedgerMax)
	}
	if list[0] != 11 {
		t.Fatalf("最旧 cursor=%d 期望 11", list[0])
	}
}

// TestAckWaitsForContiguousCursors 覆盖并发完成乱序的场景：
// cursor 2 先完成时不能把水位推进到 2，否则 cursor 1 会被服务端视为已确认。
func TestAckWaitsForContiguousCursors(t *testing.T) {
	sock := &fakeSock{in: make(chan jiyingEnvelope, 8), out: make(chan jiyingEnvelope, 8)}
	client := NewJiyingClient(JiyingConfig{AppID: "app-ack-order"}, nil)
	client.conn = sock

	var mu sync.Mutex
	var acks []int64
	go func() {
		for req := range sock.out {
			if req.Method == "events.ack" {
				var p struct {
					Cursor int64 `json:"cursor"`
				}
				_ = json.Unmarshal(req.Payload, &p)
				mu.Lock()
				acks = append(acks, p.Cursor)
				mu.Unlock()
			}
			_ = client.HandleInbound(context.Background(), jiyingEnvelope{
				Kind: "response", ReplyTo: req.ID, OK: true, Payload: json.RawMessage(`{}`),
			})
		}
	}()

	client.noteAckBase(1)
	client.noteAckBase(2)
	if err := client.Ack(context.Background(), 2); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if len(acks) != 0 {
		mu.Unlock()
		t.Fatalf("缺口未补齐时不应确认，实际=%v", acks)
	}
	mu.Unlock()

	if err := client.Ack(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		got := append([]int64(nil), acks...)
		mu.Unlock()
		if len(got) > 0 {
			if len(got) != 1 || got[0] != 2 {
				t.Fatalf("水位应一次推进到 2，实际=%v", got)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("等待 events.ack 超时")
		}
		time.Sleep(5 * time.Millisecond)
	}

	client.mu.Lock()
	watermark := client.ackWatermark
	client.mu.Unlock()
	if watermark != 2 {
		t.Fatalf("水位=%d 期望 2", watermark)
	}
}

// TestStatusEventStillAcksCursor 覆盖瞬态事件：不做业务处理，但必须确认，
// 否则连续水位会永久停在它之前，后续事件永远无法推进。
func TestStatusEventStillAcksCursor(t *testing.T) {
	sock := &fakeSock{in: make(chan jiyingEnvelope, 8), out: make(chan jiyingEnvelope, 8)}
	client := NewJiyingClient(JiyingConfig{AppID: "app-status-ack"}, nil)
	client.conn = sock

	acks := make(chan int64, 4)
	go func() {
		for req := range sock.out {
			var p struct {
				Cursor int64 `json:"cursor"`
			}
			_ = json.Unmarshal(req.Payload, &p)
			if req.Method == "events.ack" {
				acks <- p.Cursor
			}
			_ = client.HandleInbound(context.Background(), jiyingEnvelope{
				Kind: "response", ReplyTo: req.ID, OK: true, Payload: json.RawMessage(`{}`),
			})
		}
	}()

	err := client.HandleInbound(context.Background(), jiyingEnvelope{
		Kind: "event", Event: "conversation.status", Cursor: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-acks:
		if got != 3 {
			t.Fatalf("确认 cursor=%d 期望 3", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("瞬态事件未确认，会阻塞后续水位")
	}
}
