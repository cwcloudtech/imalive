package sysmetrics

import (
	"encoding/json"
	"testing"
)

func TestBytes2HumanMatchesPsutil(t *testing.T) {
	for n, want := range map[uint64]string{
		0:          "0.0B",
		1023:       "1023.0B",
		1024:       "1.0K",
		1073741824: "1.0G",
		2040109466: "1.9G",
		556793856:  "531.0M",
	} {
		if got := Bytes2Human(n); got != want {
			t.Errorf("Bytes2Human(%d) = %s, want %s", n, got, want)
		}
	}
}

func TestPyFloatKeepsDecimalPoint(t *testing.T) {
	b, _ := json.Marshal([]PyFloat{5, 0.2, 102.11687469482422, 0})
	if want := `[5.0,0.2,102.11687469482422,0.0]`; string(b) != want {
		t.Fatalf("got %s, want %s", b, want)
	}
}
