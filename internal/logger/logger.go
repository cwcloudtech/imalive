// Package logger is the port of utils/logger.py: JSON log lines on stdout
// with the Python logging format ("INFO:root:{...}"), mirrored to the OTLP
// collector when configured, and optionally sent to Slack / Discord (see
// internal/discord, the cwclock-api webhook transport).
package logger

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	otellog "go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/log/global"

	"imalive/internal/cid"
	"imalive/internal/discord"
	"imalive/internal/pyjson"
	"imalive/internal/utils"
)

var (
	mu        sync.Mutex
	logLevel  = utils.GetEnv("LOG_LEVEL", "INFO")
	nodeName  = utils.GetEnv("IMALIVE_NODE_NAME", "anode")
	out       io.Writer
	threshold int
)

func init() {
	// logging.basicConfig: stderr only when the configured level is an error one.
	_, threshold = pyLevel(logLevel)
	out = os.Stdout
	if isError(logLevel) {
		out = os.Stderr
	}
}

func isLevelPartOf(level string, levels ...string) bool {
	l := strings.ToLower(level)
	for _, v := range levels {
		if v == l {
			return true
		}
	}
	return false
}

func isDebug(level string) bool { return isLevelPartOf(level, "debug", "notice") }
func isWarn(level string) bool  { return isLevelPartOf(level, "warning", "warn") }
func isError(level string) bool { return isLevelPartOf(level, "error", "fatal", "crit") }

// pyLevel maps a level to the Python logging level name and number.
func pyLevel(level string) (string, int) {
	switch {
	case isDebug(level):
		return "DEBUG", 10
	case isWarn(level):
		return "WARNING", 30
	case isError(level):
		return "ERROR", 40
	}
	return "INFO", 20
}

func colorLevel(level string) string {
	switch {
	case isDebug(level):
		return "#D4D5D7"
	case isWarn(level):
		return "#FDCB94"
	case isError(level):
		return "#D80020"
	}
	return "#95C8F3"
}

func intValueLevel(level string) int {
	switch {
	case isDebug(level):
		return 0
	case isWarn(level):
		return 2
	case isError(level):
		return 3
	}
	return 1
}

func otelSeverity(level string) otellog.Severity {
	switch {
	case isDebug(level):
		return otellog.SeverityDebug
	case isWarn(level):
		return otellog.SeverityWarn
	case isError(level):
		return otellog.SeverityError
	}
	return otellog.SeverityInfo
}

func toOrderedMessage(message any) *pyjson.OrderedMap {
	if s, ok := message.(string); ok {
		return pyjson.New().Set("message", s)
	}
	v, err := pyjson.ToOrdered(message)
	if m, ok := v.(*pyjson.OrderedMap); ok && err == nil {
		return m
	}
	return pyjson.New().Set("message", utils.Str(message))
}

func setIfEmpty(m *pyjson.OrderedMap, key string, value any) {
	if v, ok := m.Get(key); !ok || utils.IsEmpty(v) {
		m.Set(key, value)
	}
}

// Quiet logs without notifying Slack / Discord and returns the enriched
// message (level, time, node and cid added when missing), as quiet_log_msg.
func Quiet(ctx context.Context, level string, message any) *pyjson.OrderedMap {
	m := toOrderedMessage(message)
	setIfEmpty(m, "level", level)
	setIfEmpty(m, "time", utils.PyIsoNow())
	setIfEmpty(m, "node", nodeName)
	setIfEmpty(m, "cid", cid.Get(ctx))

	formatted, err := pyjson.Dumps(m)
	if err != nil {
		formatted = fmt.Sprintf(`{"message": %q}`, err.Error())
	}

	name, num := pyLevel(level)
	if num >= threshold {
		mu.Lock()
		fmt.Fprintf(out, "%s:root:%s\n", name, formatted)
		mu.Unlock()

		var rec otellog.Record
		rec.SetTimestamp(time.Now())
		rec.SetSeverity(otelSeverity(level))
		rec.SetSeverityText(name)
		rec.SetBody(attribute.StringValue(formatted))
		global.GetLoggerProvider().Logger("imalive").Emit(ctx, rec)
	}
	return m
}

// Msg logs and, when a *_TRIGGER is on and the level is high enough, sends
// the log to Slack / Discord (log_msg).
func Msg(ctx context.Context, level string, message any) *pyjson.OrderedMap {
	return msg(ctx, level, message, false)
}

// Public is Msg also sent to the public Slack / Discord channels.
func Public(ctx context.Context, level string, message any) *pyjson.OrderedMap {
	return msg(ctx, level, message, true)
}

func msg(ctx context.Context, level string, message any, public bool) *pyjson.OrderedMap {
	m := Quiet(ctx, level, message)
	if intValueLevel(level) >= intValueLevel(logLevel) && isNotifEnabled() {
		formatted, _ := pyjson.Dumps(m)
		send(ctx, discord.NewSlack, "SLACK_TOKEN", level, formatted, public)
		send(ctx, discord.NewDiscord, "DISCORD_TOKEN", level, formatted, public)
	}
	return m
}

func isNotifEnabled() bool {
	return utils.IsTrue(os.Getenv("SLACK_TRIGGER")) || utils.IsTrue(os.Getenv("DISCORD_TRIGGER"))
}

func username() string {
	if u := os.Getenv("SLACK_USERNAME"); utils.IsEnabled(u) {
		return u
	}
	if u := os.Getenv("DISCORD_USERNAME"); utils.IsEnabled(u) {
		return u
	}
	return "logger"
}

// send posts the log to the private webhook and, for a public log, also to
// the public one (when configured), like slack_message / discord_message.
func send(ctx context.Context, newHook func(string) *discord.Webhook, tokenEnv, level, message string, public bool) {
	hooks := []*discord.Webhook{newHook(os.Getenv(tokenEnv))}
	if pub := newHook(os.Getenv(tokenEnv + "_PUBLIC")); public && pub.Enabled() {
		hooks = append(hooks, pub)
	}
	for _, h := range hooks {
		if err := h.Send(ctx, colorLevel(level), level, message, username()); err != nil {
			Quiet(ctx, "ERROR", fmt.Sprintf("[logger] unable to send the %s notification: %v", strings.ToLower(strings.TrimSuffix(tokenEnv, "_TOKEN")), err))
		}
	}
}
