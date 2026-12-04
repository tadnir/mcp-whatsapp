package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	waProto "go.mau.fi/whatsmeow/binary/proto"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"

	"github.com/sealjay/mcp-whatsapp/internal/store"
)

// receiver is a test webhook endpoint that records what it is sent and
// fails the first failFirst posts.
type receiver struct {
	mu        sync.Mutex
	failFirst int
	calls     int
	auth      []string
	got       []WebhookMessage
	ch        chan struct{}
}

func newReceiver(failFirst int) (*receiver, *httptest.Server) {
	r := &receiver{failFirst: failFirst, ch: make(chan struct{}, 10)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.calls++
		r.auth = append(r.auth, req.Header.Get("Authorization"))
		if r.calls <= r.failFirst {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		body, _ := io.ReadAll(req.Body)
		var msg WebhookMessage
		if err := json.Unmarshal(body, &msg); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		r.got = append(r.got, msg)
		r.ch <- struct{}{}
	}))
	return r, srv
}

func (r *receiver) wait(t *testing.T) {
	t.Helper()
	select {
	case <-r.ch:
	case <-time.After(5 * time.Second):
		t.Fatal("webhook was not called")
	}
}

func startWebhook(t *testing.T, cfg WebhookConfig) *Webhook {
	t.Helper()
	w, err := NewWebhook(cfg, nil)
	if err != nil {
		t.Fatalf("NewWebhook: %v", err)
	}
	if w == nil {
		t.Fatal("NewWebhook returned nil")
	}
	w.retryDelays = []time.Duration{time.Millisecond, time.Millisecond}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	w.Start(ctx)
	return w
}

func TestNewWebhook_OffWithoutURLOrChats(t *testing.T) {
	for _, cfg := range []WebhookConfig{
		{},
		{URL: "http://example.test/hook"},
		{Chats: []string{"1@g.us"}},
	} {
		w, err := NewWebhook(cfg, nil)
		if err != nil || w != nil {
			t.Errorf("NewWebhook(%+v) = %v, %v; want nil, nil", cfg, w, err)
		}
	}
	// A nil webhook ignores messages.
	var w *Webhook
	w.Notify(store.Message{ChatJID: "1@g.us"})
}

func TestNewWebhook_RejectsNonHTTPURL(t *testing.T) {
	if _, err := NewWebhook(WebhookConfig{URL: "file:///etc/passwd", Chats: []string{"1@g.us"}}, nil); err == nil {
		t.Fatal("want an error for a non-http URL")
	}
}

func TestWebhookConfigFromEnv(t *testing.T) {
	t.Setenv("WHATSAPP_MCP_WEBHOOK_URL", " http://n8n:5678/webhook/x ")
	t.Setenv("WHATSAPP_MCP_WEBHOOK_TOKEN", "secret")
	t.Setenv("WHATSAPP_MCP_WEBHOOK_CHATS", "1@g.us, 2@g.us,,")
	cfg := WebhookConfigFromEnv()
	if cfg.URL != "http://n8n:5678/webhook/x" || cfg.Token != "secret" {
		t.Errorf("cfg = %+v", cfg)
	}
	if len(cfg.Chats) != 2 || cfg.Chats[0] != "1@g.us" || cfg.Chats[1] != "2@g.us" {
		t.Errorf("chats = %q", cfg.Chats)
	}
}

func TestWebhook_PostsOnlyChosenChatsWithToken(t *testing.T) {
	r, srv := newReceiver(0)
	defer srv.Close()
	w := startWebhook(t, WebhookConfig{URL: srv.URL, Token: "tok", Chats: []string{"1@g.us"}})

	w.Notify(store.Message{ID: "other", ChatJID: "2@g.us", Content: "not this"})
	ts := time.Date(2026, 12, 4, 13, 5, 0, 0, time.FixedZone("IST", 2*3600))
	w.Notify(store.Message{ID: "m1", ChatJID: "1@g.us", ChatName: "Recipes", Sender: "972500000000", IsFromMe: true, IsGroup: true, Timestamp: ts, Content: "https://youtu.be/x"})
	r.wait(t)

	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.got) != 1 {
		t.Fatalf("got %d posts, want 1", len(r.got))
	}
	got := r.got[0]
	if got.ID != "m1" || got.ChatJID != "1@g.us" || got.ChatName != "Recipes" || !got.IsFromMe || !got.IsGroup || got.Content != "https://youtu.be/x" {
		t.Errorf("post = %+v", got)
	}
	if !got.Timestamp.Equal(ts) || got.Timestamp.Location() != time.UTC {
		t.Errorf("timestamp = %v, want %v in UTC", got.Timestamp, ts)
	}
	if r.auth[0] != "Bearer tok" {
		t.Errorf("Authorization = %q", r.auth[0])
	}
}

func TestWebhook_RetriesFailedPosts(t *testing.T) {
	r, srv := newReceiver(2)
	defer srv.Close()
	w := startWebhook(t, WebhookConfig{URL: srv.URL, Chats: []string{"1@g.us"}})

	w.Notify(store.Message{ID: "m1", ChatJID: "1@g.us", Content: "hi"})
	r.wait(t)

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.calls != 3 || len(r.got) != 1 {
		t.Errorf("calls = %d, posts = %d; want 3 calls, 1 post", r.calls, len(r.got))
	}
	if r.auth[0] != "" {
		t.Errorf("Authorization = %q, want none without a token", r.auth[0])
	}
}

// TestHandleMessage_NotifiesWebhook checks that a stored live message
// reaches the webhook with its chat's name.
func TestHandleMessage_NotifiesWebhook(t *testing.T) {
	r, srv := newReceiver(0)
	defer srv.Close()
	s := newTestStoreWithLIDMap(t, nil)
	c := newClientWithStore(t, s)
	c.webhook = startWebhook(t, WebhookConfig{URL: srv.URL, Chats: []string{"120363000000000001@g.us"}})

	const group = "120363000000000001@g.us"
	if err := s.StoreChat(group, "Recipes", time.Now()); err != nil {
		t.Fatalf("seed chat: %v", err)
	}
	chat, _ := types.ParseJID(group)
	sender, _ := types.ParseJID("972500000000@s.whatsapp.net")
	c.handleMessage(&events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: chat, Sender: sender, IsGroup: true},
			ID:            "g-msg-1",
			Timestamp:     time.Date(2026, 12, 4, 11, 0, 0, 0, time.UTC),
		},
		Message: &waProto.Message{Conversation: proto.String("https://youtu.be/x")},
	})
	r.wait(t)

	r.mu.Lock()
	defer r.mu.Unlock()
	if got := r.got[0]; got.ID != "g-msg-1" || got.ChatName != "Recipes" || got.Content != "https://youtu.be/x" || !got.IsGroup {
		t.Errorf("post = %+v", got)
	}
}
