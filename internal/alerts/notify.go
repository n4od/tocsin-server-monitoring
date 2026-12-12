package alerts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"text/template"
	"time"

	"github.com/n4od/tocsin-server-monitoring/internal/store"
)

const defaultTemplate = `{{.Emoji}} [{{.Severity}}] {{.Title}}
{{.Summary}}`

// messageData is the template context for notification messages.
type messageData struct {
	Event     string
	Severity  string
	Title     string
	Summary   string
	Node      string
	Rule      string
	Metric    string
	Value     float64
	StartedAt time.Time
	Emoji     string
}

// Dispatch delivers due notifications. Failed deliveries are retried with
// exponential backoff; quiet hours and maintenance windows record a skip so an
// incident stays visible in the UI without waking anyone up.
func (e *Engine) Dispatch(ctx context.Context) error {
	now := e.now()
	due, err := e.store.DueNotifications(ctx, now.Unix(), 50)
	if err != nil {
		return err
	}
	for i := range due {
		p := &due[i]
		if !p.Channel.Enabled {
			if err := e.store.SkipNotification(ctx, p.ID, "channel disabled", now.Unix()); err != nil {
				return err
			}
			continue
		}
		if e.inQuietHours(now) {
			if err := e.store.SkipNotification(ctx, p.ID, "quiet hours", now.Unix()); err != nil {
				return err
			}
			continue
		}
		if p.Incident.NodeID != "" {
			node, err := e.store.NodeByID(ctx, p.Incident.NodeID)
			if err == nil {
				inWindow, name, err := e.store.InMaintenance(ctx, node, now.Unix())
				if err != nil {
					return err
				}
				if inWindow {
					if err := e.store.SkipNotification(ctx, p.ID, "maintenance window: "+name, now.Unix()); err != nil {
						return err
					}
					continue
				}
			}
		}

		if err := e.send(ctx, &p.Channel, p.Event, &p.Incident); err != nil {
			attempts := p.Attempts + 1
			next := now.Add(backoff(attempts)).Unix()
			e.log.Warn("notification failed",
				"channel", p.Channel.Name, "incident", p.IncidentID,
				"attempt", attempts, "error", err)
			if err := e.store.RetryNotification(ctx, p.ID, attempts, next, err.Error(), now.Unix()); err != nil {
				return err
			}
			continue
		}
		e.log.Debug("notification sent", "channel", p.Channel.Name,
			"incident", p.IncidentID, "event", p.Event)
		if err := e.store.CompleteNotification(ctx, p.ID, now.Unix()); err != nil {
			return err
		}
	}
	return nil
}

// backoff returns 30s, 1m, 2m, 4m, ... capped at one hour.
func backoff(attempts int) time.Duration {
	if attempts < 1 {
		attempts = 1
	}
	d := 30 * time.Second * time.Duration(1<<uint(min(attempts-1, 7)))
	if d > time.Hour {
		return time.Hour
	}
	return d
}

// SendTest delivers a synthetic incident to one channel. It is used by the
// dashboard's "send test" button and reports the remote error to the caller.
func (e *Engine) SendTest(ctx context.Context, channelID string) error {
	ch, err := e.store.ChannelByID(ctx, channelID)
	if err != nil {
		return err
	}
	inc := &store.Incident{
		ID:        "inc_test",
		RuleName:  "Test rule",
		NodeName:  "test-node",
		Severity:  store.SeverityInfo,
		Status:    store.IncidentOpen,
		Title:     "Test notification from Tocsin",
		Summary:   "If you can read this, the channel works.",
		StartedAt: e.now().Unix(),
	}
	return e.send(ctx, ch, "test", inc)
}

func (e *Engine) send(ctx context.Context, ch *store.NotificationChannel, event string, inc *store.Incident) error {
	text, err := renderMessage(ch.Config["template"], event, inc)
	if err != nil {
		return fmt.Errorf("render template: %w", err)
	}

	switch ch.Kind {
	case "telegram":
		return e.sendTelegram(ctx, ch, text)
	case "discord":
		return e.sendDiscord(ctx, ch, text)
	case "webhook":
		return e.sendWebhook(ctx, ch, event, text, inc)
	default:
		return fmt.Errorf("unsupported channel kind %q", ch.Kind)
	}
}

func renderMessage(tmpl, event string, inc *store.Incident) (string, error) {
	if strings.TrimSpace(tmpl) == "" {
		tmpl = defaultTemplate
	}
	t, err := template.New("message").Option("missingkey=zero").Parse(tmpl)
	if err != nil {
		return "", err
	}
	data := messageData{
		Event:     event,
		Severity:  inc.Severity,
		Title:     inc.Title,
		Summary:   inc.Summary,
		Node:      inc.NodeName,
		Rule:      inc.RuleName,
		Metric:    inc.Metric,
		Value:     inc.Value,
		StartedAt: time.Unix(inc.StartedAt, 0),
		Emoji:     severityEmoji(inc.Severity),
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return "", err
	}
	return strings.TrimSpace(buf.String()), nil
}

func severityEmoji(severity string) string {
	switch severity {
	case store.SeverityCritical:
		return "\U0001F534" // red circle
	case store.SeverityWarning:
		return "\U0001F7E0" // orange circle
	default:
		return "\U0001F535" // blue circle
	}
}

func (e *Engine) sendTelegram(ctx context.Context, ch *store.NotificationChannel, text string) error {
	token := strings.TrimSpace(ch.Config["token"])
	chatID := strings.TrimSpace(ch.Config["chat_id"])
	if token == "" || chatID == "" {
		return errors.New("telegram channel requires token and chat_id")
	}
	payload := map[string]any{
		"chat_id":                  chatID,
		"text":                     truncate(text, 4000),
		"disable_web_page_preview": true,
	}
	return e.postJSON(ctx, "https://api.telegram.org/bot"+token+"/sendMessage", "", payload)
}

func (e *Engine) sendDiscord(ctx context.Context, ch *store.NotificationChannel, text string) error {
	endpoint := strings.TrimSpace(ch.Config["url"])
	if endpoint == "" {
		return errors.New("discord channel requires a webhook url")
	}
	return e.postJSON(ctx, endpoint, "", map[string]any{"content": truncate(text, 1900)})
}

func (e *Engine) sendWebhook(ctx context.Context, ch *store.NotificationChannel, event, text string, inc *store.Incident) error {
	endpoint := strings.TrimSpace(ch.Config["url"])
	if endpoint == "" {
		return errors.New("webhook channel requires a url")
	}
	payload := map[string]any{
		"event":   event,
		"message": text,
		"incident": map[string]any{
			"id":          inc.ID,
			"rule":        inc.RuleName,
			"metric":      inc.Metric,
			"node":        inc.NodeName,
			"severity":    inc.Severity,
			"status":      inc.Status,
			"title":       inc.Title,
			"summary":     inc.Summary,
			"value":       inc.Value,
			"started_at":  inc.StartedAt,
			"resolved_at": inc.ResolvedAt,
		},
	}
	return e.postJSON(ctx, endpoint, ch.Config["secret"], payload)
}

func (e *Engine) postJSON(ctx context.Context, endpoint, secret string, payload any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "tocsin")
	if secret != "" {
		req.Header.Set("X-Tocsin-Secret", secret)
	}
	return e.do(req)
}

func (e *Engine) do(req *http.Request) error {
	resp, err := e.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil
	}
	snippet, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	return fmt.Errorf("remote returned %s: %s", resp.Status, strings.TrimSpace(string(snippet)))
}

// sendHeartbeat pings the external dead-man's switch. Any 2xx is success.
func (e *Engine) sendHeartbeat(ctx context.Context) error {
	endpoint := strings.TrimSpace(e.opts.DeadmanURL)
	if endpoint == "" {
		return nil
	}
	if _, err := url.ParseRequestURI(endpoint); err != nil {
		return fmt.Errorf("deadman url: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "tocsin")
	if e.opts.HubURL != "" {
		req.Header.Set("X-Tocsin-Hub", e.opts.HubURL)
	}
	return e.do(req)
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max])
}
