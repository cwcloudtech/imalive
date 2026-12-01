package manifest

import (
	"os"
	"path/filepath"
	"testing"

	"imalive/internal/pyjson"
)

func TestReadFileAppendsStatusKeepingOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "manifest.json")
	_ = os.WriteFile(path, []byte(`{"version":"5.0.0", "sha":"1c7cb1f", "arch":"x86"}`), 0o600)
	m, ok := ReadFile(path)
	got, _ := pyjson.Marshal(m)
	if !ok || string(got) != `{"version":"5.0.0","sha":"1c7cb1f","arch":"x86","status":"success"}` {
		t.Fatalf("ok = %v, got %s", ok, got)
	}
}

func TestReadFileMissing(t *testing.T) {
	m, ok := ReadFile(filepath.Join(t.TempDir(), "nope.json"))
	if ok {
		t.Fatal("expected a failure")
	}
	if s, _ := m.Get("status"); s != "error" {
		t.Fatalf("status = %v", s)
	}
	if r, _ := m.Get("reason"); r == "" {
		t.Fatal("missing reason")
	}
}
