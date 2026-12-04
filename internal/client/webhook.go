package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	waLog "go.mau.fi/whatsmeow/util/log"

	"github.com/sealjay/mcp-whatsapp/internal/store"
)

// Webhook posts each live message of chosen chats to a URL, as JSON, so
// something outside can act on new messages without polling list_messages.
// It is off unless a URL and at least one chat are configured: it never sends
// every chat's messages out.
//
// Posts go from one goroutine in arrival order and never block the event
// handler: when the queue is full, a message is dropped (and logged). A post
// that fails is tried again a few times with backoff, so a receiver must
// tolerate the same message twice (the ID identifies it).
type Webhook struct {
	url    string
	token  string
	chats  map[string]bool
	client *http.Client
	queue  chan WebhookMessage
	log    waLog.Logger
	// retryDelays is how long to wait before each retry; tests shorten it.
	retryDelays []time.Duration
}

// WebhookMessage is the JSON body of a webhook post.
type WebhookMessage struct {
	ID        string    `json:"id"`
	ChatJID   string    `json:"chat_jid"`
	ChatName  string    `json:"chat_name,omitempty"`
	Sender    string    `json:"sender"`
	IsFromMe  bool      `json:"is_from_me"`
	IsGroup   bool      `json:"is_group"`
	Timestamp time.Time `json:"timestamp"`
	Content   string    `json:"content,omitempty"`
	MediaType string    `json:"media_type,omitempty"`
	Filename  string    `json:"filename,omitempty"`
}

// WebhookConfig configures NewWebhook.
type WebhookConfig struct {
	URL   string   // where to POST; empty turns the webhook off
	Token string   // sent as "Authorization: Bearer <token>" when set
	Chats []string // chat JIDs whose messages are posted; none turns it off
}

// WebhookConfigFromEnv reads WHATSAPP_MCP_WEBHOOK_URL,
// WHATSAPP_MCP_WEBHOOK_TOKEN and WHATSAPP_MCP_WEBHOOK_CHATS (comma-separated
// chat JIDs).
func WebhookConfigFromEnv() WebhookConfig {
	var chats []string
	for _, chat := range strings.Split(os.Getenv("WHATSAPP_MCP_WEBHOOK_CHATS"), ",") {
		if chat = strings.TrimSpace(chat); chat != "" {
			chats = append(chats, chat)
		}
	}
	return WebhookConfig{
		URL:   strings.TrimSpace(os.Getenv("WHATSAPP_MCP_WEBHOOK_URL")),
		Token: os.Getenv("WHATSAPP_MCP_WEBHOOK_TOKEN"),
		Chats: chats,
	}
}

// NewWebhook returns nil (no webhook) when cfg has no URL or no chats, and
// an error when the URL isn't http(s). Start must be called for it to send.
func NewWebhook(cfg WebhookConfig, log waLog.Logger) (*Webhook, error) {
	if cfg.URL == "" || len(cfg.Chats) == 0 {
		return nil, nil
	}
	if !strings.HasPrefix(cfg.URL, "http://") && !strings.HasPrefix(cfg.URL, "https://") {
		return nil, fmt.Errorf("webhook URL must start with http:// or https://")
	}
	if log == nil {
		log = waLog.Noop
	}
	chats := make(map[string]bool, len(cfg.Chats))
	for _, chat := range cfg.Chats {
		chats[chat] = true
	}
	return &Webhook{
		url:         cfg.URL,
		token:       cfg.Token,
		chats:       chats,
		client:      &http.Client{Timeout: 10 * time.Second},
		queue:       make(chan WebhookMessage, 100),
		log:         log,
		retryDelays: []time.Duration{2 * time.Second, 10 * time.Second, 30 * time.Second},
	}, nil
}

// Chats returns how many chats are posted, for the startup log.
func (w *Webhook) Chats() int { return len(w.chats) }

// Start sends queued messages until ctx ends.
func (w *Webhook) Start(ctx context.Context) {
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case msg := <-w.queue:
				w.deliver(ctx, msg)
			}
		}
	}()
}

// Notify queues msg if its chat is one of the webhook's. Safe on a nil
// Webhook.
func (w *Webhook) Notify(msg store.Message) {
	if w == nil || !w.chats[msg.ChatJID] {
		return
	}
	body := WebhookMessage{
		ID:        msg.ID,
		ChatJID:   msg.ChatJID,
		ChatName:  msg.ChatName,
		Sender:    msg.Sender,
		IsFromMe:  msg.IsFromMe,
		IsGroup:   msg.IsGroup || strings.HasSuffix(msg.ChatJID, "@g.us"),
		Timestamp: msg.Timestamp.UTC(),
		Content:   msg.Content,
		MediaType: msg.MediaType,
		Filename:  msg.Filename,
	}
	select {
	case w.queue <- body:
	default:
		w.log.Warnf("Webhook queue full; dropped message %s", msg.ID)
	}
}

func (w *Webhook) deliver(ctx context.Context, msg WebhookMessage) {
	payload, err := json.Marshal(msg)
	if err != nil {
		w.log.Warnf("Webhook: encode message %s: %v", msg.ID, err)
		return
	}
	for attempt := 0; ; attempt++ {
		err = w.post(ctx, payload)
		if err == nil {
			return
		}
		if attempt >= len(w.retryDelays) {
			w.log.Warnf("Webhook: gave up on message %s: %v", msg.ID, err)
			return
		}
		w.log.Warnf("Webhook: post of message %s failed, retrying: %v", msg.ID, err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(w.retryDelays[attempt]):
		}
	}
}

func (w *Webhook) post(ctx context.Context, payload []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.url, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if w.token != "" {
		req.Header.Set("Authorization", "Bearer "+w.token)
	}
	resp, err := w.client.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("status %d", resp.StatusCode)
	}
	return nil
}
