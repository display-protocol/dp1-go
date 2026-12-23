// Package exactjson makes encoding/json match member names exactly.
//
// JSON member names are case-sensitive and the DP-1 schemas permit members they do not describe,
// so {"source":"https://a","SOURCE":"file:///x"} validates on "source" and carries one unknown
// member. encoding/json folds case when it matches a member to a struct field, and would hand Go
// code the unknown value: one no schema checked, under a signature that still verifies.
//
// [Filter] removes exactly those members before encoding/json sees them. It only shapes the typed
// decode: signatures and payload hashes are computed over the received bytes, which keep them.
//
// The field set comes from the target type by reflection, so a new field or a new nested struct
// is covered without being listed anywhere. What is not automatic is calling it: every decode of
// a DP-1 document goes through [Unmarshal], and every DP-1 struct except the playlist root
// shapes has an UnmarshalJSON that does, so a plain json.Unmarshal by a consumer is exact too.
package exactjson

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"sync"
)

// Unmarshal is [json.Unmarshal] with exact member names.
func Unmarshal(data []byte, v any) error {
	return json.Unmarshal(Filter(data, v), v)
}

// Filter returns data without the object members that encoding/json would assign to a field of
// v's type although their name differs from that field's in case. v is only read for its type.
//
// Members that match no field stay, as do the contents of json.RawMessage, interface and scalar
// targets, whose own decoders have to filter them. When there is nothing to remove, and when data
// is not valid JSON, data itself is returned, so such a document decodes exactly as it would
// without this package.
func Filter(data []byte, v any) []byte {
	t := reflect.TypeOf(v)
	if t == nil || !json.Valid(data) {
		return data
	}
	s := scanner{data: data}
	start := s.space(0)
	out, end := s.value(start, t)
	if out == nil {
		return data
	}
	return append(append(append([]byte(nil), data[:start]...), out...), data[end:]...)
}

var rawMessageType = reflect.TypeFor[json.RawMessage]()

// scanner walks data, which json.Valid has accepted: no bounds or syntax checks are repeated.
type scanner struct{ data []byte }

func (s scanner) space(i int) int {
	for i < len(s.data) {
		switch s.data[i] {
		case ' ', '\t', '\n', '\r':
			i++
		default:
			return i
		}
	}
	return i
}

// str returns the index just past the string that opens at i.
func (s scanner) str(i int) int {
	for i++; s.data[i] != '"'; i++ {
		if s.data[i] == '\\' {
			i++
		}
	}
	return i + 1
}

// skip returns the index just past the value that starts at i.
func (s scanner) skip(i int) int {
	depth := 0
	for i < len(s.data) {
		switch s.data[i] {
		case '"':
			i = s.str(i)
			if depth == 0 {
				return i
			}
			continue
		case '{', '[':
			depth++
		case '}', ']':
			if depth == 0 { // closes the container of a number or literal
				return i
			}
			depth--
			if depth == 0 {
				return i + 1
			}
		case ',', ' ', '\t', '\n', '\r':
			if depth == 0 {
				return i
			}
		}
		i++
	}
	return i
}

// value filters the value starting at i for a target of type t. It returns the replacement bytes,
// nil when the value is unchanged, and the index just past the original value.
func (s scanner) value(i int, t reflect.Type) (out []byte, end int) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t != rawMessageType {
		switch {
		case t.Kind() == reflect.Struct && s.data[i] == '{':
			fields := fieldsOf(t)
			return s.container(i, '}', func(name []byte) (reflect.Type, bool) { return fields.match(name) })
		case t.Kind() == reflect.Map && s.data[i] == '{':
			return s.container(i, '}', func([]byte) (reflect.Type, bool) { return t.Elem(), true })
		case (t.Kind() == reflect.Slice || t.Kind() == reflect.Array) && s.data[i] == '[':
			return s.container(i, ']', func([]byte) (reflect.Type, bool) { return t.Elem(), true })
		}
	}
	return nil, s.skip(i)
}

// container filters the object or array opening at i. member is asked about each entry, with the
// quoted member name for an object and nil for an array; it returns the type to filter the value
// for (nil: leave it) and whether to keep the entry at all. Kept entries are copied verbatim and
// in order, so duplicate members still resolve as they did.
func (s scanner) container(i int, closing byte, member func(name []byte) (reflect.Type, bool)) ([]byte, int) {
	var (
		buf     bytes.Buffer
		changed bool
		kept    int // entries written to buf
		seen    int // entries read
	)
	open := i
	i = s.space(i + 1)
	for s.data[i] != closing {
		start := i
		var name []byte
		if closing == '}' {
			i = s.str(i)
			name = s.data[start:i]
			i = s.space(s.space(i) + 1) // past ':'
		}
		t, keep := member(name)
		var repl []byte
		valueStart := i
		if keep && t != nil {
			repl, i = s.value(i, t)
		} else {
			i = s.skip(i)
		}
		if !changed && (!keep || repl != nil) {
			// First change: replay the entries already passed, which were all kept as they were.
			changed = true
			buf.WriteByte(s.data[open])
			if seen > 0 {
				buf.Write(bytes.TrimRight(s.data[open+1:start], ", \t\n\r"))
				kept = seen
			}
		}
		seen++
		if changed && keep {
			if kept > 0 {
				buf.WriteByte(',')
			}
			if repl != nil {
				buf.Write(s.data[start:valueStart])
				buf.Write(repl)
			} else {
				buf.Write(s.data[start:i])
			}
			kept++
		}
		i = s.space(i)
		if s.data[i] == ',' {
			i = s.space(i + 1)
		}
	}
	if !changed {
		return nil, i + 1
	}
	buf.WriteByte(closing)
	return buf.Bytes(), i + 1
}

// fieldSet is the wire names of a struct's fields and their types.
type fieldSet map[string]reflect.Type

// match reports how to treat the member whose quoted name is given: the type of the field it
// names exactly, or keep=false when encoding/json would fold it onto a field it does not name.
func (f fieldSet) match(quoted []byte) (reflect.Type, bool) {
	name := quoted[1 : len(quoted)-1]
	if bytes.IndexByte(name, '\\') >= 0 {
		var s string
		if json.Unmarshal(quoted, &s) != nil {
			return nil, true
		}
		name = []byte(s)
	}
	if t, ok := f[string(name)]; ok {
		return t, true
	}
	// strings.EqualFold is the folding encoding/json applies, non-ASCII pairs (ſ/s) included.
	for field := range f {
		if strings.EqualFold(field, string(name)) {
			return nil, false
		}
	}
	return nil, true
}

var fieldCache sync.Map // reflect.Type -> fieldSet

// fieldsOf follows embedded structs the way encoding/json promotes them: a shallower field wins.
func fieldsOf(t reflect.Type) fieldSet {
	if f, ok := fieldCache.Load(t); ok {
		return f.(fieldSet)
	}
	out := fieldSet{}
	level := []reflect.Type{t}
	visited := map[reflect.Type]bool{}
	for len(level) > 0 {
		var next []reflect.Type
		found := fieldSet{}
		for _, st := range level {
			if visited[st] {
				continue
			}
			visited[st] = true
			for i := range st.NumField() {
				f := st.Field(i)
				tag := f.Tag.Get("json")
				if tag == "-" {
					continue
				}
				name, _, _ := strings.Cut(tag, ",")
				if f.Anonymous && name == "" {
					et := f.Type
					for et.Kind() == reflect.Pointer {
						et = et.Elem()
					}
					if et.Kind() == reflect.Struct {
						next = append(next, et)
						continue
					}
				}
				if !f.IsExported() {
					continue
				}
				if name == "" {
					name = f.Name
				}
				found[name] = f.Type
			}
		}
		for name, ft := range found {
			if _, shallower := out[name]; !shallower {
				out[name] = ft
			}
		}
		level = next
	}
	fieldCache.Store(t, out)
	return out
}
