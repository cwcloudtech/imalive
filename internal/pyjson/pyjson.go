// Package pyjson keeps JSON objects in insertion order (like Python dicts) and
// renders them either compact (the HTTP responses, like FastAPI) or the way
// Python's json.dumps does by default (", " / ": " separators and ASCII only),
// which is the format of the stdout heartbit / monitor logs.
package pyjson

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"unicode/utf16"
	"unicode/utf8"
)

type KV struct {
	Key   string
	Value any
}

// OrderedMap is a JSON object that remembers its keys order.
type OrderedMap struct{ kvs []KV }

func New() *OrderedMap { return &OrderedMap{} }

// Set replaces the value in place when the key exists, appends it otherwise.
func (m *OrderedMap) Set(k string, v any) *OrderedMap {
	for i := range m.kvs {
		if m.kvs[i].Key == k {
			m.kvs[i].Value = v
			return m
		}
	}
	m.kvs = append(m.kvs, KV{k, v})
	return m
}

func (m *OrderedMap) Get(k string) (any, bool) {
	if m == nil {
		return nil, false
	}
	for _, kv := range m.kvs {
		if kv.Key == k {
			return kv.Value, true
		}
	}
	return nil, false
}

func (m *OrderedMap) Delete(k string) {
	for i, kv := range m.kvs {
		if kv.Key == k {
			m.kvs = append(m.kvs[:i:i], m.kvs[i+1:]...)
			return
		}
	}
}

func (m *OrderedMap) Len() int {
	if m == nil {
		return 0
	}
	return len(m.kvs)
}

func (m *OrderedMap) Keys() []string {
	keys := make([]string, 0, len(m.kvs))
	for _, kv := range m.kvs {
		keys = append(keys, kv.Key)
	}
	return keys
}

// Copy is a shallow copy (Python's dict.copy()).
func (m *OrderedMap) Copy() *OrderedMap {
	return &OrderedMap{kvs: append([]KV(nil), m.kvs...)}
}

func (m *OrderedMap) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, kv := range m.kvs {
		if i > 0 {
			buf.WriteByte(',')
		}
		k, err := Marshal(kv.Key)
		if err != nil {
			return nil, err
		}
		v, err := Marshal(kv.Value)
		if err != nil {
			return nil, err
		}
		buf.Write(k)
		buf.WriteByte(':')
		buf.Write(v)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// Marshal is a compact json.Marshal that doesn't HTML-escape <, > and &.
func Marshal(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// Decode parses JSON keeping objects order (*OrderedMap) and numbers as
// written (json.Number).
func Decode(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	v, err := decodeValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("pyjson: trailing data after JSON value")
	}
	return v, nil
}

func decodeValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			m := New()
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				key, _ := kt.(string)
				v, err := decodeValue(dec)
				if err != nil {
					return nil, err
				}
				m.Set(key, v)
			}
			_, err := dec.Token()
			return m, err
		case '[':
			arr := []any{}
			for dec.More() {
				v, err := decodeValue(dec)
				if err != nil {
					return nil, err
				}
				arr = append(arr, v)
			}
			_, err := dec.Token()
			return arr, err
		}
		return nil, fmt.Errorf("pyjson: unexpected delimiter %v", t)
	}
	return tok, nil
}

// ToOrdered converts any marshallable value (struct, map...) into the
// order-preserving representation returned by Decode. Struct fields keep
// their declaration order.
func ToOrdered(v any) (any, error) {
	if m, ok := v.(*OrderedMap); ok {
		return m, nil
	}
	b, err := Marshal(v)
	if err != nil {
		return nil, err
	}
	return Decode(b)
}

// Dumps renders v like Python's json.dumps defaults: ", " and ": "
// separators and non-ASCII characters escaped as \uXXXX.
func Dumps(v any) (string, error) {
	b, err := Marshal(v)
	if err != nil {
		return "", err
	}
	return pythonize(b), nil
}

func pythonize(b []byte) string {
	var out bytes.Buffer
	inStr, esc := false, false
	for i := 0; i < len(b); {
		r, size := utf8.DecodeRune(b[i:])
		i += size
		if inStr {
			switch {
			case esc:
				esc = false
				out.WriteRune(r)
			case r == '\\':
				esc = true
				out.WriteRune(r)
			case r == '"':
				inStr = false
				out.WriteRune(r)
			case r > 127:
				for _, u := range utf16.Encode([]rune{r}) {
					fmt.Fprintf(&out, `\u%04x`, u)
				}
			default:
				out.WriteRune(r)
			}
			continue
		}
		switch r {
		case '"':
			inStr = true
			out.WriteRune(r)
		case ',':
			out.WriteString(", ")
		case ':':
			out.WriteString(": ")
		default:
			out.WriteRune(r)
		}
	}
	return out.String()
}
