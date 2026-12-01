package pyjson

import "testing"

// bs is a backslash, kept out of the literals so the expectations read as the raw log line.
const bs = string(rune(92))

func TestDecodeKeepsOrderAndDumpsLikePython(t *testing.T) {
	v, err := Decode([]byte(`{"z":1,"a":{"y":"é<>","b":[1.0,true,null]}}`))
	if err != nil {
		t.Fatal(err)
	}
	m := v.(*OrderedMap)
	m.Set("level", "INFO")

	compact, _ := Marshal(m)
	if want := `{"z":1,"a":{"y":"é<>","b":[1.0,true,null]},"level":"INFO"}`; string(compact) != want {
		t.Fatalf("compact = %s, want %s", compact, want)
	}
	dumped, _ := Dumps(m)
	if want := `{"z": 1, "a": {"y": "` + bs + `u00e9<>", "b": [1.0, true, null]}, "level": "INFO"}`; dumped != want {
		t.Fatalf("dumps = %s, want %s", dumped, want)
	}
}

func TestDumpsKeepsSeparatorsInsideStrings(t *testing.T) {
	got, _ := Dumps(New().Set("message", "a, b: \"c\" "+string(rune(0x1F600))))
	if want := `{"message": "a, b: ` + bs + `"c` + bs + `" ` + bs + `ud83d` + bs + `ude00"}`; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestSetReplacesInPlace(t *testing.T) {
	m := New().Set("a", 1).Set("b", 2).Set("a", 3)
	if got, _ := Marshal(m); string(got) != `{"a":3,"b":2}` {
		t.Fatalf("got %s", got)
	}
}
