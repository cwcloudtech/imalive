package utils

import (
	"encoding/json"
	"testing"
	"time"
)

func TestEmptySemanticsMatchPython(t *testing.T) {
	empty := []any{nil, false, 0, int64(0), "", "None", "null", "FALSE", "nil", []any{}, json.Number("0")}
	for _, v := range empty {
		if IsNotEmpty(v) {
			t.Errorf("%#v should be empty", v)
		}
	}
	notEmpty := []any{true, 1, "x", 0.0, json.Number("0.0"), []any{1}}
	for _, v := range notEmpty {
		if IsEmpty(v) {
			t.Errorf("%#v should not be empty", v)
		}
	}
}

func TestIsTrueAndEnabled(t *testing.T) {
	for _, v := range []any{"off", "no", "KO", "false", false, ""} {
		if IsTrue(v) {
			t.Errorf("%#v should be false", v)
		}
	}
	if !IsTrue("yes") || !IsTrue(true) {
		t.Error("yes/true should be true")
	}
	if IsEnabled("changeit") || IsEnabled("") || !IsEnabled("token") {
		t.Error("IsEnabled mismatch")
	}
}

func TestSanitizers(t *testing.T) {
	if got := SanitizeMetricName("my-app.v2"); got != "my_app_v2" {
		t.Errorf("got %s", got)
	}
	if got := SanitizeHeaderName("content-TYPE"); got != "Content-Type" {
		t.Errorf("got %s", got)
	}
}

func TestPyIso(t *testing.T) {
	d := time.Date(2021, 11, 5, 6, 55, 28, 274736000, time.Local)
	if got := PyIso(d); got != "2021-11-05T06:55:28.274736" {
		t.Errorf("got %s", got)
	}
	if got := PyIso(d.Truncate(time.Second)); got != "2021-11-05T06:55:28" {
		t.Errorf("got %s", got)
	}
}
