package push

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
	"github.com/kevindiu/agy-remote/internal/store"
)

const (
	kvVAPIDPublic  = "vapid_public_key"
	kvVAPIDPrivate = "vapid_private_key"
)

// Notification describes a push alert sent to subscribed mobile devices.
type Notification struct {
	Title     string `json:"title"`
	Body      string `json:"body"`
	Tag       string `json:"tag,omitempty"`
	SessionID string `json:"sessionId,omitempty"`
	Urgent    bool   `json:"urgent,omitempty"`
}

// Notifier dispatches Web Push (VAPID) notifications and optional webhook alerts.
type Notifier struct {
	store      *store.Store
	subject    string
	webhookURL string
	logger     *slog.Logger
	httpClient *http.Client

	mu       sync.RWMutex
	pubKey   string
	privKey  string
	ready    bool
}

func NewNotifier(st *store.Store, subject, webhookURL string, logger *slog.Logger) *Notifier {
	if logger == nil {
		logger = slog.Default()
	}
	return &Notifier{
		store:      st,
		subject:    strings.TrimSpace(subject),
		webhookURL: strings.TrimSpace(webhookURL),
		logger:     logger,
		httpClient: &http.Client{Timeout: 10 * time.Second},
	}
}

// SubjectConfigured reports whether a real VAPID_SUBJECT (mailto: or https://) is configured.
func (n *Notifier) SubjectConfigured() bool {
	return n.subject != ""
}

// EnsureKeys loads existing VAPID keys from Postgres or generates and persists a new keypair.
func (n *Notifier) EnsureKeys(ctx context.Context) error {
	pub, errPub := n.store.GetKV(ctx, kvVAPIDPublic)
	priv, errPriv := n.store.GetKV(ctx, kvVAPIDPrivate)
	if errPub == nil && errPriv == nil && pub != "" && priv != "" {
		n.mu.Lock()
		n.pubKey = pub
		n.privKey = priv
		n.ready = true
		n.mu.Unlock()
		if n.subject == "" {
			n.logger.Warn("VAPID_SUBJECT is not set; Web Push (especially iOS APNs) requires a valid mailto: or https:// URI")
		}
		return nil
	}
	if errPub != nil && !errors.Is(errPub, store.ErrNotFound) {
		return fmt.Errorf("load vapid public key: %w", errPub)
	}
	if errPriv != nil && !errors.Is(errPriv, store.ErrNotFound) {
		return fmt.Errorf("load vapid private key: %w", errPriv)
	}

	priv, pub, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		return fmt.Errorf("generate vapid keys: %w", err)
	}
	if err := n.store.SetKV(ctx, kvVAPIDPublic, pub); err != nil {
		return fmt.Errorf("save vapid public key: %w", err)
	}
	if err := n.store.SetKV(ctx, kvVAPIDPrivate, priv); err != nil {
		return fmt.Errorf("save vapid private key: %w", err)
	}
	n.mu.Lock()
	n.pubKey = pub
	n.privKey = priv
	n.ready = true
	n.mu.Unlock()
	if n.subject == "" {
		n.logger.Warn("VAPID_SUBJECT is not set; Web Push (especially iOS APNs) requires a valid mailto: or https:// URI")
	}
	return nil
}

func (n *Notifier) PublicKey() string {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return n.pubKey
}

// Send broadcasts notif to all registered Web Push subscriptions and the optional webhook URL.
func (n *Notifier) Send(ctx context.Context, notif Notification) {
	go n.sendAsync(context.WithoutCancel(ctx), notif)
}

func (n *Notifier) sendAsync(ctx context.Context, notif Notification) {
	sendCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	n.mu.RLock()
	ready, pub, priv := n.ready, n.pubKey, n.privKey
	n.mu.RUnlock()

	if ready && !n.SubjectConfigured() {
		n.logger.Debug("skipping web push: VAPID_SUBJECT not configured")
	} else if ready {
		subs, err := n.store.ListPushSubs(sendCtx)
		if err != nil {
			n.logger.Warn("list push subscriptions failed", "err", err)
		} else if len(subs) > 0 {
			payload, _ := json.Marshal(notif)
			urgency := webpush.UrgencyNormal
			if notif.Urgent {
				urgency = webpush.UrgencyHigh
			}
			for _, sub := range subs {
				s := &webpush.Subscription{
					Endpoint: sub.Endpoint,
					Keys: webpush.Keys{
						P256dh: sub.P256DH,
						Auth:   sub.Auth,
					},
				}
				resp, err := webpush.SendNotificationWithContext(sendCtx, payload, s, &webpush.Options{
					Subscriber:      n.subject,
					VAPIDPublicKey:  pub,
					VAPIDPrivateKey: priv,
					TTL:             300,
					Urgency:         urgency,
					HTTPClient:      n.httpClient,
				})
				if err != nil {
					n.logger.Warn("web push send failed", "err", err)
					continue
				}
				_ = resp.Body.Close()
				if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
					_ = n.store.DeletePushSub(sendCtx, sub.Endpoint)
				} else if resp.StatusCode >= 400 {
					n.logger.Warn("web push rejected", "status", resp.StatusCode)
				}
			}
		}
	}

	if n.webhookURL != "" {
		n.sendWebhook(sendCtx, notif)
	}
}

func (n *Notifier) sendWebhook(ctx context.Context, notif Notification) {
	body, _ := json.Marshal(map[string]any{
		"title":     notif.Title,
		"body":      notif.Body,
		"message":   notif.Body,
		"tag":       notif.Tag,
		"sessionId": notif.SessionID,
		"urgent":    notif.Urgent,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, n.webhookURL, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if notif.Title != "" {
		req.Header.Set("Title", notif.Title)
	}
	if notif.Urgent {
		req.Header.Set("Priority", "high")
	}
	resp, err := n.httpClient.Do(req)
	if err != nil {
		n.logger.Warn("push webhook failed", "err", err)
		return
	}
	_ = resp.Body.Close()
}
