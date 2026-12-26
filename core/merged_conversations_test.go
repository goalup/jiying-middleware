package core

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

type stubSocket struct{}

func (stubSocket) WriteJSON(v any) error { return nil }
func (stubSocket) ReadJSON(v any) error  { return errors.New("eof") }
func (stubSocket) Close() error          { return nil }

func onlineClient(appID string) *JiyingClient {
	c := NewJiyingClient(JiyingConfig{AppID: appID}, nil)
	c.mu.Lock()
	c.conn = stubSocket{}
	c.mu.Unlock()
	return c
}

func setupMergedSources(t *testing.T, appIDs ...string) {
	t.Helper()
	setupAppPoolBucket(t, "merged-"+t.Name())
	appConnPool.mu.Lock()
	for _, id := range appIDs {
		appConnPool.items[id] = &appRuntime{cfg: AppConn{AppID: id}, client: onlineClient(id)}
	}
	appConnPool.mu.Unlock()
	t.Cleanup(func() {
		testFetchAccountConversations = nil
		testListAppConversations = nil
	})
}

func accountListJSON(convs []map[string]any) []byte {
	root := map[string]any{"conversations": convs}
	data, _ := json.Marshal(root)
	wrapped, _ := json.Marshal(map[string]any{"data": json.RawMessage(data)})
	return wrapped
}

func parseMerged(t *testing.T, raw json.RawMessage) []map[string]any {
	t.Helper()
	var root struct {
		Conversations []map[string]any `json:"conversations"`
		Total         int              `json:"total"`
	}
	if err := json.Unmarshal(raw, &root); err != nil {
		t.Fatal(err)
	}
	if root.Total != len(root.Conversations) {
		t.Fatalf("total=%d len=%d", root.Total, len(root.Conversations))
	}
	return root.Conversations
}

func TestMergedConversationsOrderDedup(t *testing.T) {
	setupMergedSources(t, "app-z", "app-a")
	SetUserSession("u@example.com", "tok")
	t.Cleanup(func() { SetUserSession("", "") })
	testFetchAccountConversations = func(ctx context.Context) ([]byte, error) {
		return accountListJSON([]map[string]any{
			{"id": "conv-1", "name": "Account", "last_active_at": "2020-01-01T00:00:00Z"},
		}), nil
	}
	testListAppConversations = func(ctx context.Context, appID string) ([]JiyingConversation, error) {
		switch appID {
		case "app-a":
			return []JiyingConversation{
				{ID: "conv-2", Name: "A", LastActiveAt: "2021-01-01T00:00:00Z"},
				{ID: "conv-1", Name: "FromA", LastActiveAt: "2022-01-01T00:00:00Z"},
			}, nil
		case "app-z":
			return []JiyingConversation{
				{ID: "conv-3", Name: "Z", LastActiveAt: "2019-01-01T00:00:00Z"},
			}, nil
		default:
			return nil, nil
		}
	}
	raw, err := mergedConversationList(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	list := parseMerged(t, raw)
	if len(list) != 3 {
		t.Fatalf("want 3 got %d: %+v", len(list), list)
	}
	if list[0]["id"] != "conv-2" || list[1]["id"] != "conv-1" || list[2]["id"] != "conv-3" {
		t.Fatalf("order %+v", list)
	}
	if list[1]["name"] != "Account" {
		t.Fatalf("account row should win dedup, got %+v", list[1])
	}
	if list[1]["relay_app_online"] != true {
		t.Fatalf("deduped account row should mark app online: %+v", list[1])
	}
}

func TestMergedConversationsPartialAppFailure(t *testing.T) {
	setupMergedSources(t, "app-a", "app-b")
	testListAppConversations = func(ctx context.Context, appID string) ([]JiyingConversation, error) {
		if appID == "app-b" {
			return nil, errors.New("boom")
		}
		return []JiyingConversation{{ID: "conv-a", Name: "A", LastActiveAt: "2021-01-01T00:00:00Z"}}, nil
	}
	raw, err := mergedConversationList(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	list := parseMerged(t, raw)
	if len(list) != 1 || list[0]["id"] != "conv-a" {
		t.Fatalf("partial failure should keep successful app: %+v", list)
	}
}

func TestMergedConversationsContextCancel(t *testing.T) {
	setupMergedSources(t, "app-a")
	SetUserSession("u@example.com", "tok")
	t.Cleanup(func() { SetUserSession("", "") })
	var accountStarted, appStarted atomic.Bool
	block := make(chan struct{})
	testFetchAccountConversations = func(ctx context.Context) ([]byte, error) {
		accountStarted.Store(true)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-block:
			return accountListJSON(nil), nil
		}
	}
	testListAppConversations = func(ctx context.Context, appID string) ([]JiyingConversation, error) {
		appStarted.Store(true)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-block:
			return nil, nil
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := mergedConversationList(ctx)
		done <- err
	}()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if accountStarted.Load() && appStarted.Load() {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil && err.Error() == "账号未登录且没有在线应用" {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("mergedConversationList leaked after cancel")
	}
}
