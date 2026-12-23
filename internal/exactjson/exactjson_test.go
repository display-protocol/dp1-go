package exactjson

import (
	"encoding/json"
	"testing"
)

type Embedded struct {
	Slug string `json:"slug"`
}

type doc struct {
	*Embedded
	Title    string            `json:"title"`
	Items    []*doc            `json:"items"`
	ByName   map[string]doc    `json:"byName"`
	Raw      json.RawMessage   `json:"raw"`
	Labels   map[string]string `json:"labels"`
	Untagged int
	Skipped  int `json:"-"`
	hidden   int
}

func TestFilter(t *testing.T) {
	t.Parallel()
	_ = doc{}.hidden
	// An empty want means the input comes back as it is.
	for in, want := range map[string]string{
		` {"title":"T","items":[ {"title":"s","x-unknown":{"TITLE":1}} ],"items":[]} `: "",
		`{"items":null,"byName":[],"title":1.5e3}`:                                     "",
		`{"raw":{"TITLE":1},"labels":{"Title":"k"},"skipped":1,"Hidden":2}`:            "",
		`null`: "", `[1,"a",{}]`: "", `not json`: "", ``: "",
		`{"Title":1}`:                                       `{}`,
		` { "slug" : "s" , "Title" : "x" } `:                `{ "slug" : "s"}`,
		`{"TITLE":1,"title":"t","Slug":2,"untagged":3}`:     `{"title":"t"}`,
		`{"items":[{"title":"s"}, {"Items":"x"} ], "a":1 }`: `{"items":[{"title":"s"},{}],"a":1}`,
		`{"byName":{"Title":{"TITLE":1}}}`:                  `{"byName":{"Title":{}}}`,
		`{"titl\u0065":"t","TITL\u0045":1,"q\"":"\\"}`:      `{"titl\u0065":"t","q\"":"\\"}`,
	} {
		if want == "" {
			want = in
		} else if in[0] == ' ' {
			want = " " + want + " "
		}
		if got := string(Filter([]byte(in), &doc{})); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
	if got := string(Filter([]byte(`{"Title":1}`), nil)); got != `{"Title":1}` {
		t.Errorf("nil target: %s", got)
	}
}

func TestUnmarshal(t *testing.T) {
	t.Parallel()
	var d doc
	if err := Unmarshal([]byte(`{"title":"t","TITLE":"x"}`), &d); err != nil || d.Title != "t" {
		t.Fatalf("%+v %v", d, err)
	}
}
