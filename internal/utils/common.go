// Package utils holds the small helpers shared across imalive, ported from
// the former Python utils/common.py so the "empty" / "true" semantics of the
// configuration (env vars, imalive.yml monitors) stay exactly the same.
package utils

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var emptyValues = []string{"", "null", "nil", "false", "none"}
var falseValues = []string{"false", "ko", "no", "off"}

// IsEmpty mirrors Python's is_empty: nil, false, 0 (integer), an empty
// list/map and the strings "", "null", "nil", "false", "none" (any case) are
// empty. A float (even 0.0) is not, like in the Python version.
func IsEmpty(v any) bool { return !IsNotEmpty(v) }

func IsNotEmpty(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case int:
		return t != 0
	case int64:
		return t != 0
	case uint64:
		return t != 0
	case json.Number:
		s := t.String()
		if !strings.ContainsAny(s, ".eE") {
			i, err := strconv.ParseInt(s, 10, 64)
			return err != nil || i != 0
		}
		return true
	case []any:
		return len(t) > 0
	case interface{ Len() int }:
		return t.Len() > 0
	case string:
		return !inLower(t, emptyValues)
	}
	return !inLower(Str(v), emptyValues)
}

// IsTrue mirrors Python's is_true: not empty and not "false", "ko", "no", "off".
func IsTrue(v any) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return IsNotEmpty(v) && !inLower(Str(v), falseValues)
}

// IsEnabled is true for a non-empty value that doesn't contain "changeit".
func IsEnabled(v string) bool { return IsNotEmpty(v) && !strings.Contains(v, "changeit") }

func inLower(v string, values []string) bool {
	l := strings.ToLower(v)
	for _, c := range values {
		if c == l {
			return true
		}
	}
	return false
}

// Str formats a value the way Python's "{}".format(v) would for the scalar
// types found in imalive.yml.
func Str(v any) string {
	switch t := v.(type) {
	case nil:
		return "None"
	case bool:
		if t {
			return "True"
		}
		return "False"
	case string:
		return t
	case float64:
		return FormatPyFloat(t)
	}
	return fmt.Sprint(v)
}

// FormatPyFloat renders a float like Python's repr (always a decimal point or
// an exponent, so 5 prints as "5.0").
func FormatPyFloat(f float64) string {
	s := strconv.FormatFloat(f, 'g', -1, 64)
	if !strings.ContainsAny(s, ".eEnN") {
		s += ".0"
	}
	return s
}

// GetEnv returns the env var or def when it's unset or blank.
func GetEnv(key, def string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return def
}

// GetEnvInt returns the env var as an int, or def when unset / not numeric.
func GetEnvInt(key string, def int) int {
	if i, err := strconv.Atoi(GetEnv(key, "")); err == nil {
		return i
	}
	return def
}

var metricNamePattern = regexp.MustCompile(`[^a-zA-Z0-9]`)

// SanitizeMetricName replaces any non alphanumeric char by "_".
func SanitizeMetricName(name string) string { return metricNamePattern.ReplaceAllString(name, "_") }

// SanitizeHeaderName capitalizes each dash-separated word ("content-TYPE" -> "Content-Type").
func SanitizeHeaderName(name string) string {
	words := strings.Split(name, "-")
	for i, w := range words {
		if w != "" {
			words[i] = strings.ToUpper(w[:1]) + strings.ToLower(w[1:])
		}
	}
	return strings.Join(words, "-")
}

func IsResponseOK(code int) bool { return code >= 200 && code < 400 }

// PyIsoNow is Python's datetime.now().isoformat(): local time, no timezone,
// microseconds only when non zero.
func PyIsoNow() string { return PyIso(time.Now()) }

func PyIso(t time.Time) string {
	s := t.Format("2006-01-02T15:04:05")
	if us := t.Nanosecond() / 1000; us != 0 {
		s += fmt.Sprintf(".%06d", us)
	}
	return s
}
