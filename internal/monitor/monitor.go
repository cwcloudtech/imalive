// Package monitor runs the http / tcp checks declared in imalive.yml every
// WAIT_TIME seconds, logging / pushing their result and exporting the
// monitor_<name>_result and monitor_<name>_duration gauges.
package monitor

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"gopkg.in/yaml.v3"

	"imalive/internal/heartbit"
	"imalive/internal/logger"
	"imalive/internal/metrics"
	"imalive/internal/notify"
	"imalive/internal/pyjson"
	"imalive/internal/sysmetrics"
	"imalive/internal/utils"
)

// ConfigPath is imalive.yml in the working dir (/app/imalive.yml in the
// image), overridable with IMALIVE_CONFIG_FILE.
func ConfigPath() string { return utils.GetEnv("IMALIVE_CONFIG_FILE", "imalive.yml") }

// Monitor is one entry of imalive.yml, kept as an ordered map so it's logged
// with its keys in the file order.
type Monitor struct{ *pyjson.OrderedMap }

func (m Monitor) get(key string) any {
	v, _ := m.Get(key)
	return v
}

func (m Monitor) has(key string) bool { return utils.IsNotEmpty(m.get(key)) }

func (m Monitor) str(key string) string { return utils.Str(m.get(key)) }

func (m Monitor) getOrElse(key string, def any) any {
	if m.has(key) {
		return m.get(key)
	}
	return def
}

// LoadConfig reads the monitors list of the yaml file.
func LoadConfig(path string) ([]Monitor, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	root, ok := nodeToValue(&doc).(*pyjson.OrderedMap)
	if !ok {
		return nil, nil
	}
	list, _ := root.Get("monitors")
	items, _ := list.([]any)
	var monitors []Monitor
	for _, it := range items {
		if m, ok := it.(*pyjson.OrderedMap); ok {
			monitors = append(monitors, Monitor{m})
		}
	}
	return monitors, nil
}

// nodeToValue converts a yaml node like yaml.safe_load does (ordered maps,
// lists, int, float, bool, null, string).
func nodeToValue(n *yaml.Node) any {
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) > 0 {
			return nodeToValue(n.Content[0])
		}
		return nil
	case yaml.AliasNode:
		return nodeToValue(n.Alias)
	case yaml.MappingNode:
		m := pyjson.New()
		for i := 0; i+1 < len(n.Content); i += 2 {
			m.Set(n.Content[i].Value, nodeToValue(n.Content[i+1]))
		}
		return m
	case yaml.SequenceNode:
		arr := []any{}
		for _, c := range n.Content {
			arr = append(arr, nodeToValue(c))
		}
		return arr
	}
	switch n.ShortTag() {
	case "!!null":
		return nil
	case "!!bool":
		var b bool
		_ = n.Decode(&b)
		return b
	case "!!int":
		var i int64
		if n.Decode(&i) == nil {
			return i
		}
	case "!!float":
		var f float64
		if n.Decode(&f) == nil {
			return f
		}
	}
	return n.Value
}

// Start loads the configuration and launches the monitors loop.
func Start(ctx context.Context) {
	monitors, err := LoadConfig(ConfigPath())
	if err != nil {
		logger.Msg(ctx, "ERROR", fmt.Sprintf("[monitor] unable to load %s: %v", ConfigPath(), err))
		return
	}
	go func() {
		for {
			runAll(ctx, monitors)
			select {
			case <-ctx.Done():
				return
			case <-time.After(heartbit.WaitTime()):
			}
		}
	}()
}

func runAll(parent context.Context, monitors []Monitor) {
	ctx, span := otel.Tracer("imalive").Start(parent, "imalive-monitors")
	defer span.End()
	for _, m := range monitors {
		if !m.has("name") {
			continue
		}
		Check(ctx, m)
	}
}

// Check runs one monitor according to its type.
func Check(ctx context.Context, m Monitor) {
	switch m.str("type") {
	case "http":
		checkHTTP(ctx, m)
	case "tcp":
		checkTCP(ctx, m)
	default:
		failMonitor(ctx, m)
	}
}

type vars struct {
	time     string
	name     string
	family   string
	public   *pyjson.OrderedMap
	level    string
	timeout  time.Duration
	gauges   metrics.MonitorGauge
	duration *float64
}

func initVars(m Monitor) *vars {
	v := &vars{time: utils.PyIsoNow(), name: m.str("name")}
	v.family = v.name
	if m.has("family") {
		v.family = m.str("family")
	}
	v.public = m.Copy()
	for _, k := range []string{"username", "password"} {
		if m.has(k) {
			v.public.Delete(k)
		}
	}
	v.timeout = 30 * time.Second
	if t, err := strconv.ParseFloat(utils.Str(m.getOrElse("timeout", 30)), 64); err == nil && t > 0 {
		v.timeout = time.Duration(t * float64(time.Second))
	}
	v.level = utils.Str(m.getOrElse("level", "DEBUG"))
	if v.level != "INFO" && v.level != "DEBUG" {
		v.level = "DEBUG"
	}
	v.gauges = metrics.MonitorGauges(v.name)
	return v
}

func (v *vars) result(ok bool) {
	val := 0.0
	if ok {
		val = 1
	}
	metrics.Record(v.gauges.Result, val, v.name, v.family, "result")
}

// payload builds {"status", "type": "monitor", "time", ["duration"], "message", ...extra, "monitor"}.
func (v *vars) payload(status, message string, extra ...pyjson.KV) *pyjson.OrderedMap {
	p := pyjson.New().Set("status", status).Set("type", "monitor").Set("time", v.time)
	if v.duration != nil {
		p.Set("duration", sysmetrics.PyFloat(*v.duration))
	}
	p.Set("message", message)
	for _, kv := range extra {
		p.Set(kv.Key, kv.Value)
	}
	return p.Set("monitor", v.public)
}

func (v *vars) fail(ctx context.Context, message string, extra ...pyjson.KV) {
	notify.Notify(ctx, "ERROR", v.payload("ko", message, extra...))
	v.result(false)
}

func failMonitor(ctx context.Context, m Monitor) {
	v := initVars(m)
	typ := "undefined"
	if m.has("type") {
		typ = m.str("type")
	}
	v.fail(ctx, fmt.Sprintf("Bad configuration of monitor: name = %s, type = %s", v.name, typ))
}

var tcpURL = regexp.MustCompile(`^[a-zA-Z0-9.-]+:\d+$`)

func checkTCP(ctx context.Context, m Monitor) {
	v := initVars(m)
	if !m.has("url") {
		v.fail(ctx, "Missing mandatory url")
		return
	}
	url := m.str("url")
	if !tcpURL.MatchString(url) {
		v.fail(ctx, fmt.Sprintf("Incorrect url (expected host:port): actual = %s", url))
		return
	}

	start := time.Now()
	conn, err := (&net.Dialer{Timeout: v.timeout}).DialContext(ctx, "tcp", url)
	if err != nil {
		v.fail(ctx, fmt.Sprintf("Unable to open connection, e.type = %T, e.msg = %v", err, err))
		return
	}
	_ = conn.Close()
	d := time.Since(start).Seconds()
	v.duration = &d
	v.result(true)
	notify.Notify(ctx, v.level, v.payload("ok", "Monitor is healthy"))
}

// CheckStatusCodePattern matches a status code against a pattern where "*"
// means "any digits" (20* matches 200, 201...).
func CheckStatusCodePattern(code int, pattern string) bool {
	re, err := regexp.Compile("^" + strings.ReplaceAll(pattern, "*", "[0-9]+") + "$")
	return err == nil && re.MatchString(strconv.Itoa(code))
}

func checkHTTP(ctx context.Context, m Monitor) {
	v := initVars(m)
	if !m.has("url") {
		v.fail(ctx, "Missing mandatory url")
		return
	}

	method := utils.Str(m.getOrElse("method", "GET"))
	expectedCode := utils.Str(m.getOrElse("expected_http_code", "20*"))
	expectedContain := ""
	if m.has("expected_contain") {
		expectedContain = m.str("expected_contain")
	}
	// check_tls: true unless explicitly set to a false value.
	checkTLS := true
	if raw, ok := m.Get("check_tls"); ok && raw != nil && utils.Str(raw) != "" {
		checkTLS = utils.IsTrue(raw)
	}

	if method != "GET" && method != "POST" && method != "PUT" {
		v.fail(ctx, fmt.Sprintf("Not supported http method: actual = %s", method))
		return
	}

	var body io.Reader
	if method != "GET" && m.has("body") {
		body = strings.NewReader(m.str("body"))
	}

	req, err := http.NewRequestWithContext(ctx, method, m.str("url"), body)
	if err != nil {
		v.fail(ctx, "Unexpected error", pyjson.KV{Key: "error", Value: err.Error()})
		return
	}
	if m.has("username") && m.has("password") {
		req.SetBasicAuth(m.str("username"), m.str("password"))
	}
	if headers, ok := m.get("headers").([]any); ok {
		for _, h := range headers {
			hm, ok := h.(*pyjson.OrderedMap)
			if !ok {
				continue
			}
			mh := Monitor{hm}
			if mh.has("name") && mh.has("value") {
				req.Header.Set(utils.SanitizeHeaderName(mh.str("name")), mh.str("value"))
			}
		}
	}

	client := &http.Client{
		Timeout: v.timeout,
		Transport: &http.Transport{
			Proxy:           http.ProxyFromEnvironment,
			TLSClientConfig: &tls.Config{InsecureSkipVerify: !checkTLS}, //nolint:gosec // opt-out by configuration
		},
	}
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		v.fail(ctx, "Unexpected error", pyjson.KV{Key: "error", Value: err.Error()})
		return
	}
	defer resp.Body.Close()
	d := time.Since(start).Seconds()
	v.duration = &d
	metrics.Record(v.gauges.Duration, d, v.name, v.family, "duration")

	if !CheckStatusCodePattern(resp.StatusCode, expectedCode) {
		v.fail(ctx, fmt.Sprintf("Not expected status code: expected = %s, actual = %d", expectedCode, resp.StatusCode))
		return
	}

	if expectedContain != "" {
		text, err := io.ReadAll(resp.Body)
		if err != nil {
			v.duration = nil
			v.fail(ctx, "Unexpected error", pyjson.KV{Key: "error", Value: err.Error()})
			return
		}
		if !strings.Contains(string(text), expectedContain) {
			v.fail(ctx, fmt.Sprintf("Response not valid: expected = %s, actual = %s", expectedContain, text))
			return
		}
	}

	v.result(true)
	notify.Notify(ctx, v.level, v.payload("ok", "Monitor is healthy"))
}
