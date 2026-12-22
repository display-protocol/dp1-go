package sign

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/display-protocol/dp1-go/playlist"
)

func legacySignedDoc(t *testing.T) (signed []byte, pub ed25519.PublicKey, legacy string) {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(nil)
	p := playlist.Playlist{DPVersion: "1.0.0", Title: "Legacy", Items: []playlist.PlaylistItem{{Source: "https://a"}}}
	unsigned, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	legacy, err = SignLegacyEd25519(unsigned, priv)
	if err != nil {
		t.Fatal(err)
	}
	p.Signature = legacy
	signed, err = json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return signed, pub, legacy
}

func otherKey(t *testing.T) ed25519.PublicKey {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return pub
}

// DP-1 §7.1.2: a legacy signature is verified "against a trusted Ed25519 public key"; the key
// is "not transmitted inside the playlist". The trust set is the caller's.
func TestVerifyLegacySignatureJSON(t *testing.T) {
	t.Parallel()
	signed, pub, _ := legacySignedDoc(t)

	for name, trusted := range map[string][]ed25519.PublicKey{
		"only key":   {pub},
		"first key":  {pub, otherKey(t)},
		"last key":   {otherKey(t), otherKey(t), pub},
		"duplicated": {pub, pub},
	} {
		signer, err := VerifyLegacySignatureJSON(signed, trusted)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if !signer.Equal(pub) {
			t.Errorf("%s: returned a key that is not the signer", name)
		}
	}

	// Signed by a key outside the trust set: a real signature, not a trusted one.
	if _, err := VerifyLegacySignatureJSON(signed, []ed25519.PublicKey{otherKey(t), otherKey(t)}); !errors.Is(err, ErrSigInvalid) {
		t.Fatalf("untrusted signer: %v, want ErrSigInvalid", err)
	}

	// Content changed after signing.
	tampered := []byte(strings.Replace(string(signed), `"Legacy"`, `"Changed"`, 1))
	if _, err := VerifyLegacySignatureJSON(tampered, []ed25519.PublicKey{pub}); !errors.Is(err, ErrSigInvalid) {
		t.Fatalf("tampered: %v, want ErrSigInvalid", err)
	}
}

// §7.1 strips both "signature" and "signatures" before hashing, so adding a signatures array to
// a legacy-signed document does not invalidate the legacy signature, and this call judges only
// the legacy field (§7.1.3: which of the two a player consults is its own sequencing).
func TestVerifyLegacySignatureJSON_ignoresSignaturesArray(t *testing.T) {
	t.Parallel()
	signed, pub, _ := legacySignedDoc(t)
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(signed, &doc); err != nil {
		t.Fatal(err)
	}
	doc["signatures"] = json.RawMessage(`[{"alg":"ed25519","kid":"did:key:zBogus","ts":"2026-01-01T00:00:00Z","payload_hash":"sha256:00","role":"curator","sig":"AA"}]`)
	both, _ := json.Marshal(doc)
	if _, err := VerifyLegacySignatureJSON(both, []ed25519.PublicKey{pub}); err != nil {
		t.Fatalf("legacy signature beside a signatures array: %v", err)
	}
}

func TestVerifyLegacySignatureJSON_errors(t *testing.T) {
	t.Parallel()
	signed, pub, legacy := legacySignedDoc(t)
	trusted := []ed25519.PublicKey{pub}

	withSignature := func(value string) []byte {
		var doc map[string]json.RawMessage
		if err := json.Unmarshal(signed, &doc); err != nil {
			t.Fatal(err)
		}
		if value == "<absent>" {
			delete(doc, "signature")
		} else {
			doc["signature"] = json.RawMessage(value)
		}
		out, _ := json.Marshal(doc)
		return out
	}
	hexPart := strings.TrimPrefix(legacy, "ed25519:")

	cases := []struct {
		name    string
		raw     []byte
		trusted []ed25519.PublicKey
		want    error
	}{
		{"no signature member", withSignature("<absent>"), trusted, ErrNoLegacySignature},
		{"null signature", withSignature("null"), trusted, ErrNoLegacySignature},
		{"empty signature", withSignature(`""`), trusted, ErrNoLegacySignature},
		// "Nothing to verify" is reported before the trust set is looked at.
		{"no signature, no keys", withSignature("<absent>"), nil, ErrNoLegacySignature},
		{"nil trust set", signed, nil, ErrNoTrustedKeys},
		{"empty trust set", signed, []ed25519.PublicKey{}, ErrNoTrustedKeys},
		{"signature is a number", withSignature("42"), trusted, ErrSigInvalid},
		{"signature is an object", withSignature(`{"sig":"x"}`), trusted, ErrSigInvalid},
		{"wrong prefix", withSignature(`"rsa:` + hexPart + `"`), trusted, ErrSigInvalid},
		{"no prefix", withSignature(`"` + hexPart + `"`), trusted, ErrSigInvalid},
		{"not hex", withSignature(`"ed25519:zz"`), trusted, ErrSigInvalid},
		{"short signature", withSignature(`"ed25519:` + hexPart[:126] + `"`), trusted, ErrSigInvalid},
		{"long signature", withSignature(`"ed25519:` + hexPart + `00"`), trusted, ErrSigInvalid},
	}
	for _, c := range cases {
		signer, err := VerifyLegacySignatureJSON(c.raw, c.trusted)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
		if signer != nil {
			t.Errorf("%s: returned a signer with an error", c.name)
		}
	}

	// An empty trust set is the caller's configuration, never the document's fault.
	if _, err := VerifyLegacySignatureJSON(signed, nil); errors.Is(err, ErrSigInvalid) {
		t.Error("empty trust set reads as ErrSigInvalid")
	}

	// Not a JSON object: a plain error, none of the sentinels.
	for _, raw := range []string{`not json`, `[1,2]`, `"x"`, `null`, `42`} {
		_, err := VerifyLegacySignatureJSON([]byte(raw), trusted)
		if err == nil || errors.Is(err, ErrSigInvalid) || errors.Is(err, ErrNoLegacySignature) {
			t.Errorf("%s: %v, want a plain decode error", raw, err)
		}
	}

	// A malformed trusted key is reported, and never reaches crypto/ed25519 (which panics on
	// it) — even when another key in the set would have verified.
	for name, set := range map[string][]ed25519.PublicKey{
		"short key":            {pub[:31]},
		"empty key":            {{}},
		"bad key after a good": {pub, pub[:16]},
	} {
		signer, err := VerifyLegacySignatureJSON(signed, set)
		if err == nil || signer != nil || errors.Is(err, ErrSigInvalid) {
			t.Errorf("%s: signer=%v err=%v, want a plain key-length error", name, signer, err)
		}
	}
}

// The document-level call decodes once and hashes the decoded form; that must be the very digest
// signingDigest(raw) yields, or the two legacy verifiers would disagree on one document. Checked
// on members whose order, escaping and number spelling JCS has to normalise.
func TestSigningDigestOfDecoded_matchesSigningDigest(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		`{"dpVersion":"1.0.0","title":"x","items":[]}`,
		`{"z":1,"a":{"y":[1.0,2e3,"\u00e9"],"b":null},"signature":"ed25519:00","signatures":[{"alg":"ed25519"}]}`,
		`{ "title" : "sp aces" , "n" : 1E2 , "signature" : null }`,
		`{}`,
	} {
		want, err := signingDigest([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		m, err := decodeTopLevel([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		got, err := signingDigestOfDecoded(m)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s: decoded digest %x, want %x", raw, got, want)
		}
	}
}

// Both legacy verifiers accept the same document and key.
func TestLegacyVerifiersAgree(t *testing.T) {
	t.Parallel()
	signed, pub, legacy := legacySignedDoc(t)
	if err := VerifyLegacyEd25519(signed, legacy, pub); err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyLegacySignatureJSON(signed, []ed25519.PublicKey{pub}); err != nil {
		t.Fatal(err)
	}
}

// VerifyLegacyEd25519 used to hand a wrong-length key straight to ed25519.Verify, which panics.
func TestVerifyLegacyEd25519_badKeyLengthIsAnError(t *testing.T) {
	t.Parallel()
	signed, pub, legacy := legacySignedDoc(t)
	for _, bad := range []ed25519.PublicKey{nil, pub[:31], append(append(ed25519.PublicKey{}, pub...), 0)} {
		if err := VerifyLegacyEd25519(signed, legacy, bad); err == nil || errors.Is(err, ErrSigInvalid) {
			t.Errorf("key of %d bytes: %v, want a plain key-length error", len(bad), err)
		}
	}
	// A malformed signature is still reported as such before the key is looked at.
	if err := VerifyLegacyEd25519(signed, "ed25519:zz", nil); !errors.Is(err, ErrSigInvalid) {
		t.Errorf("bad signature with bad key: %v, want ErrSigInvalid", err)
	}
}
