package monitor

import (
	"os"
	"path/filepath"
	"testing"

	"imalive/internal/pyjson"
)

func TestCheckStatusCodePattern(t *testing.T) {
	cases := []struct {
		code    int
		pattern string
		want    bool
	}{
		{200, "20*", true}, {204, "20*", true}, {301, "20*", false}, {404, "404", true}, {500, "2*", false},
	}
	for _, c := range cases {
		if got := CheckStatusCodePattern(c.code, c.pattern); got != c.want {
			t.Errorf("%d ~ %s = %v, want %v", c.code, c.pattern, got, c.want)
		}
	}
}

func TestLoadConfigKeepsOrderAndTypes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "imalive.yml")
	_ = os.WriteFile(path, []byte(`---
monitors:
  - type: http
    name: imalive
    url: http://localhost:8081
    check_tls: false
    timeout: 5
    expected_http_code: 200
    headers:
      - name: accept
        value: application/json
`), 0o600)
	monitors, err := LoadConfig(path)
	if err != nil || len(monitors) != 1 {
		t.Fatalf("monitors = %v, err = %v", monitors, err)
	}
	got, _ := pyjson.Marshal(monitors[0].OrderedMap)
	want := `{"type":"http","name":"imalive","url":"http://localhost:8081","check_tls":false,"timeout":5,"expected_http_code":200,"headers":[{"name":"accept","value":"application/json"}]}`
	if string(got) != want {
		t.Fatalf("got %s\nwant %s", got, want)
	}
}

func TestLoadConfigEmptyList(t *testing.T) {
	path := filepath.Join(t.TempDir(), "imalive.yml")
	_ = os.WriteFile(path, []byte("---\nmonitors: []\n"), 0o600)
	monitors, err := LoadConfig(path)
	if err != nil || len(monitors) != 0 {
		t.Fatalf("monitors = %v, err = %v", monitors, err)
	}
}
