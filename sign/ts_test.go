package sign

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/display-protocol/dp1-go/playlist"
)

// DP-1 §7.1.1, Signature Verification step 5: "players SHOULD verify timestamps are reasonable
// (not future-dated beyond clock skew tolerance of ~5 minutes)". The boundary is pinned on both
// sides, and the absence of any lower bound is pinned too: the spec states none.
func TestCheckTs(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		ts   string
		want error
	}{
		{"spec form, past", "2025-10-17T07:02:03Z", nil},
		{"decades old: the spec sets no maximum age", "1999-01-01T00:00:00Z", nil},
		{"now", "2026-12-22T12:00:00Z", nil},
		{"inside skew", "2026-12-22T12:04:59Z", nil},
		{"exactly at skew", "2026-12-22T12:05:00Z", nil},
		{"one second past skew", "2026-12-22T12:05:01Z", ErrTsInFuture},
		{"fraction past skew", "2026-12-22T12:05:00.000000001Z", ErrTsInFuture},
		{"far future", "2030-01-01T00:00:00Z", ErrTsInFuture},
		// Schema-valid date-time forms beyond the one the prose shows.
		{"fractional seconds", "2026-12-22T11:59:59.123456Z", nil},
		{"offset, same instant as inside skew", "2026-12-22T19:04:00+07:00", nil},
		{"offset, past skew as an instant", "2026-12-22T19:06:00+07:00", ErrTsInFuture},
		{"offset looks later, instant is earlier", "2026-12-22T13:00:00+07:00", nil},
		{"lowercase t and z", "2026-12-22t12:00:00z", nil},
		{"leap second in the past", "2016-12-31T23:59:60Z", nil},
		{"leap second in the future", "2030-12-31T23:59:60Z", ErrTsInFuture},
		// Not timestamps.
		{"empty", "", ErrTsInvalid},
		{"date only", "2026-12-22", ErrTsInvalid},
		{"no zone", "2026-12-22T12:00:00", ErrTsInvalid},
		{"unix seconds", "1766404800", ErrTsInvalid},
		{"words", "yesterday", ErrTsInvalid},
		{"month 13", "2026-13-01T00:00:00Z", ErrTsInvalid},
		{"seconds 61", "2026-12-22T12:00:61Z", ErrTsInvalid},
		{"leap second with bad hour", "2026-12-22T25:00:60Z", ErrTsInvalid},
	}
	for _, c := range cases {
		err := CheckTs(c.ts, now)
		if c.want == nil {
			if err != nil {
				t.Errorf("%s: CheckTs(%q) = %v, want nil", c.name, c.ts, err)
			}
			continue
		}
		if !errors.Is(err, c.want) {
			t.Errorf("%s: CheckTs(%q) = %v, want %v", c.name, c.ts, err, c.want)
		}
	}
}

// A leap second is read as the instant it denotes, not as an approximation that could move it
// across the skew boundary.
func TestParseTs_leapSecondIsTheNextSecond(t *testing.T) {
	t.Parallel()
	got, err := parseTs("2016-12-31T23:59:60Z")
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2017, 1, 1, 0, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func signedDoc(t *testing.T, tss ...string) (raw []byte, privs []ed25519.PrivateKey) {
	t.Helper()
	p := playlist.Playlist{DPVersion: "1.2.0", Title: "T", Items: []playlist.PlaylistItem{{Source: "https://a"}}}
	unsigned, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, ts := range tss {
		_, priv, _ := ed25519.GenerateKey(nil)
		sig, err := SignMultiEd25519(unsigned, priv, playlist.RoleCurator, ts)
		if err != nil {
			t.Fatal(err)
		}
		p.Signatures = append(p.Signatures, sig)
		privs = append(privs, priv)
	}
	raw, err = json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return raw, privs
}

func TestVerifyMultiSignaturesJSONAt(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	raw, _ := signedDoc(t,
		"2026-12-22T11:00:00Z", // fine
		"2026-12-22T12:05:00Z", // at the tolerance
		"2026-12-22T12:05:01Z", // future
		"not a time",           // invalid
	)
	results, err := VerifyMultiSignaturesJSONAt(raw, now)
	if err != nil {
		t.Fatal(err)
	}
	want := []error{nil, nil, ErrTsInFuture, ErrTsInvalid}
	if len(results) != len(want) {
		t.Fatalf("got %d results, want %d", len(results), len(want))
	}
	for i, w := range want {
		if results[i].Index != i {
			t.Errorf("entry %d: Index = %d", i, results[i].Index)
		}
		if w == nil {
			if results[i].Err != nil {
				t.Errorf("entry %d: %v, want nil", i, results[i].Err)
			}
			continue
		}
		if !errors.Is(results[i].Err, w) {
			t.Errorf("entry %d: %v, want %v", i, results[i].Err, w)
		}
		// A ts failure is not a signature failure.
		if errors.Is(results[i].Err, ErrSigInvalid) {
			t.Errorf("entry %d: ts failure also reads as ErrSigInvalid", i)
		}
	}

	// The existing functions are unchanged: they do not read ts, so the same document verifies.
	if ok, failed, err := VerifyMultiSignaturesJSON(raw); err != nil || !ok || failed != nil {
		t.Fatalf("VerifyMultiSignaturesJSON changed: ok=%v failed=%v err=%v", ok, failed, err)
	}
	detailed, err := VerifyMultiSignaturesJSONDetailed(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range detailed {
		if !r.OK() {
			t.Fatalf("Detailed entry %d now fails: %v", r.Index, r.Err)
		}
	}
}

// The ts check never replaces the reason a signature failed: an entry that fails verification
// keeps exactly the error VerifyMultiSignaturesJSONDetailed gives it, whatever its ts.
func TestVerifyMultiSignaturesJSONAt_signatureFailureWins(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	raw, _ := signedDoc(t, "2030-01-01T00:00:00Z", "2030-01-01T00:00:00Z", "2030-01-01T00:00:00Z")

	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	var sigs []playlist.Signature
	if err := json.Unmarshal(doc["signatures"], &sigs); err != nil {
		t.Fatal(err)
	}
	sigs[0].Sig = sigs[1].Sig                                                       // another key's signature
	sigs[1].Alg = playlist.AlgECDSAP256                                             // named by the spec, no encoding defined
	sigs[2].PayloadHash = "sha256:" + "00" + sigs[2].PayloadHash[len("sha256:00"):] // other document
	doc["signatures"], _ = json.Marshal(sigs)
	raw, _ = json.Marshal(doc)

	at, err := VerifyMultiSignaturesJSONAt(raw, now)
	if err != nil {
		t.Fatal(err)
	}
	for i, w := range []error{ErrSigInvalid, ErrUnsupportedAlg, ErrPayloadHashMismatch} {
		if !errors.Is(at[i].Err, w) {
			t.Errorf("entry %d: %v, want %v", i, at[i].Err, w)
		}
		if errors.Is(at[i].Err, ErrTsInFuture) {
			t.Errorf("entry %d: ts error hides the signature failure", i)
		}
	}
}

func TestVerifyMultiSignaturesJSONAt_callErrorsMatchDetailed(t *testing.T) {
	t.Parallel()
	now := time.Now()
	if _, err := VerifyMultiSignaturesJSONAt([]byte(`{"dpVersion":"1.2.0"}`), now); !errors.Is(err, ErrNoSignatures) {
		t.Fatalf("unsigned: %v, want ErrNoSignatures", err)
	}
	if _, err := VerifyMultiSignaturesJSONAt([]byte(`not json`), now); err == nil {
		t.Fatal("not JSON: want error")
	}
}
