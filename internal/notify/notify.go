// Package notify logs a heartbit / monitor payload and pushes it to the
// optional custom webhook (WEBHOOK_URL).
package notify

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"imalive/internal/logger"
	"imalive/internal/pyjson"
	"imalive/internal/utils"
)

var client = &http.Client{Timeout: 30 * time.Second}

// Notify adds the node "name" when missing, logs the payload (which adds
// level / time / node / cid) and POSTs the enriched payload to WEBHOOK_URL.
func Notify(ctx context.Context, level string, payload any) {
	m := pyjson.New()
	if utils.IsNotEmpty(payload) {
		if v, err := pyjson.ToOrdered(payload); err == nil {
			if om, ok := v.(*pyjson.OrderedMap); ok {
				m = om
			}
		}
	}
	if v, ok := m.Get("name"); !ok || utils.IsEmpty(v) {
		m.Set("name", utils.GetEnv("IMALIVE_NODE_NAME", "anode"))
	}

	m = logger.Msg(ctx, level, m)

	url := os.Getenv("WEBHOOK_URL")
	if utils.IsEmpty(url) {
		return
	}

	body, err := pyjson.Dumps(m)
	if err != nil {
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewBufferString(body))
	if err != nil {
		logger.Msg(ctx, "ERROR", fmt.Sprintf("[notify] failed to send notification: %v", err))
		return
	}
	req.Header.Set("Content-Type", "application/json")
	name, value := os.Getenv("WEBHOOK_AUTH_HEADER_NAME"), os.Getenv("WEBHOOK_AUTH_HEADER_VALUE")
	if utils.IsNotEmpty(name) && utils.IsNotEmpty(value) {
		req.Header.Set(name, value)
	}

	resp, err := client.Do(req)
	if err != nil {
		logger.Msg(ctx, "ERROR", fmt.Sprintf("[notify] failed to send notification: %v", err))
		return
	}
	defer resp.Body.Close()
	if !utils.IsResponseOK(resp.StatusCode) {
		text, _ := io.ReadAll(resp.Body)
		logger.Msg(ctx, "ERROR", fmt.Sprintf("[notify] failed to send notification. Status code: %d, Response: %s", resp.StatusCode, text))
	}
}
