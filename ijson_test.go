package dp1

import (
	"crypto/ed25519"
	"errors"
	"testing"

	"github.com/display-protocol/dp1-go/internal/ijson"
	"github.com/display-protocol/dp1-go/jcs"
	"github.com/display-protocol/dp1-go/sign"
)

// The documents dp1-js 2.13.0 refuses to canonicalize, on every path that hashes one.
func TestNonIJSON_refusedByJCSAndSigning(t *testing.T) {
	t.Parallel()
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		doc  string
		want error
	}{
		"duplicate top-level":  {`{"title":"a","title":"b"}`, ijson.ErrDuplicateName},
		"duplicate nested":     {`{"x":{"a":1,"a":2}}`, ijson.ErrDuplicateName},
		"duplicate signatures": {`{"signatures":[],"signatures":[]}`, ijson.ErrDuplicateName},
		"duplicate legacy":     {`{"signature":"a","signature":"b"}`, ijson.ErrDuplicateName},
		"invalid UTF-8":        {"{\"title\":\"\xff\"}", ijson.ErrInvalidUTF8},
		"lone surrogate":       {`{"title":"\ud800\ud800"}`, ijson.ErrLoneSurrogate},
	} {
		raw := []byte(tc.doc)
		_, jcsErr := jcs.Transform(raw)
		_, hashErr := sign.PayloadHashString(raw)
		_, legacyErr := sign.SignLegacyEd25519(raw, priv)
		for path, got := range map[string]error{"jcs": jcsErr, "hash": hashErr, "sign": legacyErr} {
			if !errors.Is(got, tc.want) {
				t.Errorf("%s: %s = %v, want %v", name, path, got, tc.want)
			}
		}
	}
}

func TestInvalidUTF8_refusedByParse(t *testing.T) {
	t.Parallel()
	_, err := ParseAndValidatePlaylist([]byte("{\"title\":\"\xff\"}"))
	if !errors.Is(err, ErrValidation) || !errors.Is(err, ijson.ErrInvalidUTF8) {
		t.Fatalf("got %v", err)
	}
}
