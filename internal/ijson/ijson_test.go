package ijson

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestCheck(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]error{
		`{"a":1,"b":{"a":2},"c":[{"a":3},{"a":4}]}`: nil,
		`["a","a",{},[],"a"]`:                       nil,
		`{"a":"a","b":["b","b"]}`:                   nil,
		`{"a":{},"b":[],"c":"\ud83d\ude00\n\"\\"}`:  nil,
		`{"a\"":1,"a":2}`:                           nil,
		`"x"`:                                       nil,
		`{"a":1,"a":2}`:                             ErrDuplicateName,
		`{"a":1,"\u0061":2}`:                        ErrDuplicateName,
		`[{"x":{"a":1,"b":{},"a":2}}]`:              ErrDuplicateName,
		`{"x":[1,2],"x":3}`:                         ErrDuplicateName,
		"{\"a\":\"\xff\"}":                          ErrInvalidUTF8,
		`"\ud800"`:                                  ErrLoneSurrogate,
		`"\udc00"`:                                  ErrLoneSurrogate,
		`"\ud800\ud800"`:                            ErrLoneSurrogate,
		`"\ud800\u0041"`:                            ErrLoneSurrogate,
		`"\udc00\udc00"`:                            ErrLoneSurrogate,
		`"\ud800x"`:                                 ErrLoneSurrogate,
		`{"\ud800":1}`:                              ErrLoneSurrogate,
	} {
		if err := Check([]byte(in)); !errors.Is(err, want) {
			t.Errorf("Check(%q) = %v, want %v", in, err, want)
		}
	}
	var syn *json.SyntaxError
	if err := Check([]byte(`{"a":`)); !errors.As(err, &syn) {
		t.Errorf("syntax: %v", err)
	}
}
