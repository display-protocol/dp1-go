package identity

import (
	"encoding/json"
	"testing"
)

func TestEntity_JSONRoundTrip(t *testing.T) {
	t.Parallel()
	e := Entity{Name: "N", Key: "did:key:z", URL: "https://x"}
	b, err := json.Marshal(&e)
	if err != nil {
		t.Fatal(err)
	}
	var out Entity
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if out.Name != e.Name || out.Key != e.Key {
		t.Fatalf("%+v", out)
	}
}

// key and ref are read by exact name: a case variant the schema sees only as an unknown member
// never replaces them (or supplies them when absent), whatever its position in the document.
func TestEntity_UnmarshalExactKeyAndRef(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		in, key, ref string
	}{
		"exact":             {`{"name":"A","key":"did:key:zA","ref":"https://a/p.json"}`, "did:key:zA", "https://a/p.json"},
		"variant after":     {`{"name":"A","key":"did:key:zA","Key":"did:key:zM","ref":"https://a/p.json","REF":"https://m"}`, "did:key:zA", "https://a/p.json"},
		"variant only":      {`{"name":"A","Key":"did:key:zM","Ref":"https://m"}`, "", ""},
		"other fields fold": {`{"Name":"A","key":"k"}`, "k", ""},
	}
	for name, c := range cases {
		var e Entity
		if err := json.Unmarshal([]byte(c.in), &e); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if e.Key != c.key || e.Ref != c.ref || e.Name != "A" {
			t.Errorf("%s: got %+v", name, e)
		}
	}
	// An absent member keeps the receiver's value, as with the default decoder; a case
	// variant still does not replace it.
	e := Entity{Key: "kept", Ref: "https://kept"}
	if err := json.Unmarshal([]byte(`{"name":"B","Key":"did:key:zM"}`), &e); err != nil || e.Key != "kept" || e.Ref != "https://kept" || e.Name != "B" {
		t.Fatalf("%+v %v", e, err)
	}
	// A ref that is not a string is ignored, not an error: only an unchecked (channel)
	// entity can carry one, and it must not make the document unreadable. It counts as
	// absent, so the receiver's Ref is kept as for a missing member.
	for _, unusable := range []string{`{"name":"A","ref":{"uri":"x"}}`, `{"name":"A","ref":5}`, `{"name":"A","ref":true}`, `{"name":"A","ref":["x"]}`, `{"name":"A","ref":null}`} {
		var fresh Entity
		if err := json.Unmarshal([]byte(unusable), &fresh); err != nil || fresh.Ref != "" || fresh.Name != "A" {
			t.Errorf("%s: got %+v %v", unusable, fresh, err)
		}
		kept := Entity{Ref: "https://kept"}
		if err := json.Unmarshal([]byte(unusable), &kept); err != nil || kept.Ref != "https://kept" {
			t.Errorf("%s: receiver ref not kept: %+v %v", unusable, kept, err)
		}
	}
	for _, bad := range []string{`{"name":"A","key":5}`, `{"name":5}`, `[]`} {
		if err := json.Unmarshal([]byte(bad), &e); err == nil {
			t.Errorf("%s: expected error", bad)
		}
	}
}

func TestEntity_ProfileRef(t *testing.T) {
	t.Parallel()
	if ref, ok := (Entity{Key: "did:key:z", Ref: "https://a"}).ProfileRef(); !ok || ref != "https://a" {
		t.Fatal(ref, ok)
	}
	if _, ok := (Entity{Ref: "https://a"}).ProfileRef(); ok {
		t.Fatal("ref without key must not be followed")
	}
	if _, ok := (Entity{Key: "did:key:z"}).ProfileRef(); ok {
		t.Fatal("no ref")
	}
}
