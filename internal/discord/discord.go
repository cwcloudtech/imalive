// Package discord is the Slack-format webhook transport for the Discord
// (https://discord.com/api/webhooks/{token}/slack) and Slack
// (https://hooks.slack.com/services/{token}) alerts, ported from the
// cwclock-api / uprodit notify package. A blank token or one containing the
// "changeit" sentinel disables it (every call is a no-op).
package discord

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"imalive/internal/pyjson"
)

const (
	disableSentinel   = "changeit"
	DiscordWebhookTpl = "https://discord.com/api/webhooks/%s/slack"
	SlackWebhookTpl   = "https://hooks.slack.com/services/%s"
	// limitSize is the Discord message length cap; longer texts are truncated.
	limitSize = 2000
)

// slackEscape keeps the text of a user from being read as a mention or a link:
// "<!channel>" would ping everyone.
var slackEscape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// Webhook posts Slack-format attachments to a Discord or Slack webhook.
type Webhook struct {
	url      string
	disabled bool
	http     *http.Client
	// extra fields added to the payload (Slack channel / icon_emoji).
	extra [][2]string
	// escape is nil for Discord, which shows the text as it is.
	escape *strings.Replacer
}

func newWebhook(tpl, token string, extra ...[2]string) *Webhook {
	return &Webhook{
		url:      fmt.Sprintf(tpl, token),
		disabled: strings.TrimSpace(token) == "" || strings.Contains(token, disableSentinel),
		http:     &http.Client{Timeout: 15 * time.Second},
		extra:    extra,
	}
}

// NewDiscord builds the Discord transport from a webhook token.
func NewDiscord(token string) *Webhook { return newWebhook(DiscordWebhookTpl, token) }

// NewSlack builds the Slack transport from a webhook token, with the
// SLACK_CHANNEL / SLACK_EMOJI settings.
func NewSlack(token string) *Webhook {
	w := newWebhook(SlackWebhookTpl, token,
		[2]string{"channel", os.Getenv("SLACK_CHANNEL")},
		[2]string{"icon_emoji", os.Getenv("SLACK_EMOJI")})
	w.escape = slackEscape
	return w
}

// Enabled reports whether the transport will actually call the webhook.
func (w *Webhook) Enabled() bool { return w != nil && !w.disabled }

// Send posts a coloured attachment {"attachments": [{color, text, title}],
// "username": ...}. The text is truncated to the Discord limit. A no-op when
// disabled, safe on a nil receiver.
func (w *Webhook) Send(ctx context.Context, color, title, text, username string) error {
	if !w.Enabled() {
		return nil
	}
	if len(text) > limitSize {
		text = text[:limitSize]
	}
	if w.escape != nil {
		title, text = w.escape.Replace(title), w.escape.Replace(text)
	}
	payload := pyjson.New().
		Set("attachments", []any{pyjson.New().Set("color", color).Set("text", text).Set("title", title)}).
		Set("username", username)
	for _, kv := range w.extra {
		payload.Set(kv[0], kv[1])
	}
	body, err := pyjson.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.url, bytes.NewReader(body))
	if err != nil {
		return errors.New("invalid webhook token")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := w.http.Do(req)
	if err != nil {
		return withoutURL(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	// The webhook URL carries the secret token, so it is deliberately never
	// part of the returned error.
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webhook responded %d: %s", resp.StatusCode, string(b))
	}
	return nil
}

// withoutURL keeps the cause of an error of net/http: its message quotes the
// URL of the webhook, which carries the secret token.
func withoutURL(err error) error {
	var u *url.Error
	if errors.As(err, &u) {
		return u.Err
	}
	return err
}
