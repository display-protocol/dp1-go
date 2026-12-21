package profile

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/crypto"

	"github.com/display-protocol/dp1-go/extension/identity"
	"github.com/display-protocol/dp1-go/internal/validate"
	"github.com/display-protocol/dp1-go/playlist"
	"github.com/display-protocol/dp1-go/sign"
)

const ts = "2026-12-10T00:00:00Z"

var fixedNow = func() time.Time { return time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC) }

func ed25519Key(t *testing.T) (sign.Signer, string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	did, err := sign.Ed25519DIDKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return sign.NewEd25519Signer(priv), did
}

func ethKey(t *testing.T) (sign.Signer, string) {
	t.Helper()
	priv, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	did, err := sign.EthereumAddressToDIDPKH(crypto.PubkeyToAddress(priv.PublicKey).Hex(), 1)
	if err != nil {
		t.Fatal(err)
	}
	return sign.NewEthereumSigner(priv, 1), did
}

const testID = "3b1f0a52-6f0e-4a56-9d3c-0d3d6d3a1c11"

// signed builds a profile about testID whose entity.key is subjectKey (omitted when empty),
// signed by each signer with its role, and returns the raw JSON with "signatures" filled in.
func signed(t *testing.T, subjectKey, updated string, signers map[string]sign.Signer) []byte {
	t.Helper()
	return signedID(t, testID, subjectKey, updated, signers)
}

func signedID(t *testing.T, id, subjectKey, updated string, signers map[string]sign.Signer) []byte {
	t.Helper()
	entity := map[string]any{
		"name": "Alice Example",
		"biographies": []any{
			map[string]any{"text": "One paragraph.", "source": "Alice Example"},
		},
	}
	if id != "" {
		entity["id"] = id
	}
	if subjectKey != "" {
		entity["key"] = subjectKey
	}
	doc := map[string]any{
		"profileVersion": Version,
		"updated":        updated,
		"entity":         entity,
	}
	unsigned, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var sigs []playlist.Signature
	for role, s := range signers {
		sig, err := sign.SignMulti(unsigned, s, role, ts)
		if err != nil {
			t.Fatal(err)
		}
		sigs = append(sigs, sig)
	}
	doc["signatures"] = sigs
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestAccept_SelfSignedEd25519(t *testing.T) {
	t.Parallel()
	subject, did := ed25519Key(t)
	raw := signed(t, did, ts, map[string]sign.Signer{RoleSubject: subject})
	acc, err := Accept(raw, identity.Entity{Name: "x", ID: testID, Key: did, Ref: "https://a/p.json"}, Options{Now: fixedNow})
	if err != nil {
		t.Fatal(err)
	}
	if acc.Trust != TrustSubject || acc.Signer != did || acc.Trust.String() != "subject" {
		t.Fatalf("got %v %q", acc.Trust, acc.Signer)
	}
	if acc.Profile.Entity.Name != "Alice Example" || acc.Profile.Entity.Key != did || len(acc.Signatures) != 1 {
		t.Fatalf("%+v", acc.Profile)
	}
}

func TestAccept_SelfSignedEIP191_AddressCaseInsensitive(t *testing.T) {
	t.Parallel()
	subject, did := ethKey(t)
	raw := signed(t, did, ts, map[string]sign.Signer{RoleSubject: subject})
	// The referring document wrote the address in lower case; §4.3 compares it case-insensitively.
	i := strings.LastIndexByte(did, ':')
	entryKey := did[:i+1] + strings.ToLower(did[i+1:])
	acc, err := Accept(raw, identity.Entity{Name: "x", ID: testID, Key: entryKey}, Options{Now: fixedNow})
	if err != nil {
		t.Fatal(err)
	}
	if acc.Trust != TrustSubject {
		t.Fatalf("trust %v", acc.Trust)
	}
}

func TestAccept_PublisherSigned(t *testing.T) {
	t.Parallel()
	publisher, pubDID := ed25519Key(t)
	// A publisher signs on the subject's behalf: no key anywhere, the id alone is the identity.
	raw := signed(t, "", ts, map[string]sign.Signer{RolePublisher: publisher})
	entry := identity.Entity{Name: "Studio", ID: testID}

	acc, err := Accept(raw, entry, Options{TrustedPublishers: []string{"did:key:other", pubDID}, Now: fixedNow})
	if err != nil {
		t.Fatal(err)
	}
	if acc.Trust != TrustPublisher || acc.Signer != pubDID || acc.Trust.String() != "publisher" {
		t.Fatalf("got %v %q", acc.Trust, acc.Signer)
	}

	// The same profile from an untrusted publisher does not count (§4.2 condition 4).
	if _, err := Accept(raw, entry, Options{Now: fixedNow}); !errors.Is(err, ErrNoCountedSigner) || !errors.Is(err, ErrNotAccepted) {
		t.Fatalf("err %v", err)
	}
}

// A profile carries the subject's key whichever party signs it. When only a trusted publisher
// signed, the signer is judged as that publisher: entity.key is not compared with it (§4.3).
func TestAccept_PublisherSignedProfileCarryingKey(t *testing.T) {
	t.Parallel()
	publisher, pubDID := ed25519Key(t)
	_, subjectDID := ed25519Key(t)
	raw := signed(t, subjectDID, ts, map[string]sign.Signer{RolePublisher: publisher})

	for name, entryKey := range map[string]string{"entry without key": "", "entry with the subject's key": subjectDID} {
		entry := identity.Entity{Name: "x", ID: testID, Key: entryKey}
		acc, err := Accept(raw, entry, Options{TrustedPublishers: []string{pubDID}, Now: fixedNow})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if acc.Trust != TrustPublisher || acc.Signer != pubDID || acc.Profile.Entity.Key != subjectDID {
			t.Fatalf("%s: got %v %q, key %q", name, acc.Trust, acc.Signer, acc.Profile.Entity.Key)
		}
	}
}

func TestAccept_SubjectPreferredOverPublisher(t *testing.T) {
	t.Parallel()
	subject, did := ed25519Key(t)
	publisher, pubDID := ethKey(t)
	raw := signed(t, did, ts, map[string]sign.Signer{RoleSubject: subject, RolePublisher: publisher})
	acc, err := Accept(raw, identity.Entity{Name: "x", ID: testID, Key: did}, Options{TrustedPublishers: []string{pubDID}, Now: fixedNow})
	if err != nil {
		t.Fatal(err)
	}
	if acc.Trust != TrustSubject || acc.Signer != did || len(acc.Signatures) != 2 {
		t.Fatalf("got %v %q", acc.Trust, acc.Signer)
	}
}

// The signature's declared role never grants trust: a stranger signing as "subject" is not
// the subject (§5.1, §4.3 goes by kid).
func TestAccept_RoleDoesNotGrantTrust(t *testing.T) {
	t.Parallel()
	stranger, _ := ed25519Key(t)
	_, subjectDID := ed25519Key(t)
	raw := signed(t, subjectDID, ts, map[string]sign.Signer{RoleSubject: stranger})
	if _, err := Accept(raw, identity.Entity{Name: "x", ID: testID, Key: subjectDID}, Options{Now: fixedNow}); !errors.Is(err, ErrNoCountedSigner) {
		t.Fatalf("err %v", err)
	}
}

// A profile about someone else is refused even when a trusted publisher signed it, and a
// subject's own profile is refused for an entry that names another id (§4.2 condition 3).
func TestAccept_SubjectMismatch(t *testing.T) {
	t.Parallel()
	publisher, pubDID := ed25519Key(t)
	const other = "9d2e7c10-0000-4000-8000-000000000001"
	raw := signedID(t, other, "", ts, map[string]sign.Signer{RolePublisher: publisher})
	_, err := Accept(raw, identity.Entity{Name: "Alice", ID: testID}, Options{TrustedPublishers: []string{pubDID}, Now: fixedNow})
	if !errors.Is(err, ErrSubjectMismatch) {
		t.Fatalf("err %v", err)
	}

	subject, did := ed25519Key(t)
	raw = signed(t, did, ts, map[string]sign.Signer{RoleSubject: subject})
	if _, err := Accept(raw, identity.Entity{Name: "x", ID: other, Key: did}, Options{Now: fixedNow}); !errors.Is(err, ErrSubjectMismatch) {
		t.Fatalf("same key, other id must not match: %v", err)
	}
}

// Identity is the id: a UUID compares after lower-casing, and neither key nor slug takes part.
func TestAccept_IDComparison(t *testing.T) {
	t.Parallel()
	publisher, pubDID := ed25519Key(t)
	opts := Options{TrustedPublishers: []string{pubDID}, Now: fixedNow}
	raw := signed(t, "", ts, map[string]sign.Signer{RolePublisher: publisher})
	if _, err := Accept(raw, identity.Entity{Name: "x", ID: strings.ToUpper(testID)}, opts); err != nil {
		t.Fatalf("upper-case id: %v", err)
	}
	// A key on the entry that is not the profile's (it has none) does not matter to condition 3.
	if _, err := Accept(raw, identity.Entity{Name: "x", ID: testID, Key: "did:key:zElse"}, opts); err != nil {
		t.Fatalf("declared key with a trusted publisher: %v", err)
	}
}

func TestNormalizeID(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		testID:                                 testID,
		strings.ToUpper(testID):                testID,
		"F226A1D8-F838-40E8-BCD7-420A58766C6D": "f226a1d8-f838-40e8-bcd7-420a58766c6d",
	} {
		if got, ok := NormalizeID(in); !ok || got != want {
			t.Errorf("NormalizeID(%q) = %q, %v", in, got, ok)
		}
	}
	for _, in := range []string{"", "lia", "urn:uuid:" + testID, "{" + testID + "}", testID + "0",
		"3b1f0a526f0e4a569d3c0d3d6d3a1c11", "3b1f0a52-6f0e-4a56-9d3c-0d3d6d3a1c1g", "did:key:z6Mk"} {
		if got, ok := NormalizeID(in); ok || got != "" {
			t.Errorf("NormalizeID(%q) = %q, %v; want not an identity", in, got, ok)
		}
	}
}

// A person with no key is normal: an entry without one accepts only trusted publishers, and a
// trusted publisher still counts when the entry does declare a key (owner, 2026-12-15).
func TestAccept_KeyOptional(t *testing.T) {
	t.Parallel()
	publisher, pubDID := ed25519Key(t)
	raw := signed(t, "", ts, map[string]sign.Signer{RolePublisher: publisher})
	if _, err := Accept(raw, identity.Entity{Name: "x", ID: testID}, Options{Now: fixedNow}); !errors.Is(err, ErrNoCountedSigner) {
		t.Fatalf("untrusted publisher, no key: %v", err)
	}
	acc, err := Accept(raw, identity.Entity{Name: "x", ID: testID}, Options{TrustedPublishers: []string{pubDID}, Now: fixedNow})
	if err != nil || acc.Trust != TrustPublisher {
		t.Fatalf("%v %v", acc, err)
	}

	// An entry with no key does not accept a subject-signed profile, however it is signed:
	// without a declared key nothing marks the signer as the subject.
	subject, did := ed25519Key(t)
	self := signed(t, did, ts, map[string]sign.Signer{RoleSubject: subject})
	if _, err := Accept(self, identity.Entity{Name: "x", ID: testID}, Options{Now: fixedNow}); !errors.Is(err, ErrNoCountedSigner) {
		t.Fatalf("self-signed, entry declares no key: %v", err)
	}
	// Impostor: another key signs a profile for the same id; the declared key is not it.
	impostor, _ := ed25519Key(t)
	fake := signed(t, "", ts, map[string]sign.Signer{RoleSubject: impostor})
	if _, err := Accept(fake, identity.Entity{Name: "x", ID: testID, Key: did}, Options{Now: fixedNow}); !errors.Is(err, ErrNoCountedSigner) {
		t.Fatalf("impostor: %v", err)
	}
}

func TestAccept_EntryWithoutID(t *testing.T) {
	t.Parallel()
	for _, e := range []identity.Entity{
		{Name: "x", Ref: "https://a"},
		{Name: "x", ID: "lia", Ref: "https://a"},                          // opaque label: not an identity
		{Name: "x", ID: "lia", Key: "did:key:z", Ref: "https://a"},        // a key does not rescue a non-UUID id
		{Name: "x", ID: "urn:uuid:" + testID, Key: "did:key:z", Ref: "u"}, // no URI form
	} {
		if _, err := Accept([]byte(`{}`), e, Options{}); !errors.Is(err, ErrEntryWithoutID) || !errors.Is(err, ErrNotAccepted) {
			t.Errorf("%+v: err %v", e, err)
		}
	}
}

// The legacy branch (acceptLegacyKeyOnly): an entry with ref and key and no id is matched by
// key, as under profile 0.1.0. Drop with the function.
func TestAccept_LegacyKeyOnlyEntry(t *testing.T) {
	t.Parallel()
	subject, did := ed25519Key(t)
	raw := signed(t, did, ts, map[string]sign.Signer{RoleSubject: subject})
	acc, err := Accept(raw, identity.Entity{Name: "x", Key: did, Ref: "https://a"}, Options{Now: fixedNow})
	if err != nil || acc.Trust != TrustSubject {
		t.Fatalf("%v %v", acc, err)
	}
	if _, err := Accept(raw, identity.Entity{Name: "x", Key: "did:key:zOther", Ref: "https://a"}, Options{Now: fixedNow}); !errors.Is(err, ErrSubjectMismatch) {
		t.Fatalf("err %v", err)
	}
	// A profile with no entity.key is never about a key-only entry.
	publisher, pubDID := ed25519Key(t)
	pub := signed(t, "", ts, map[string]sign.Signer{RolePublisher: publisher})
	if _, err := Accept(pub, identity.Entity{Name: "x", Key: did, Ref: "https://a"}, Options{TrustedPublishers: []string{pubDID}, Now: fixedNow}); !errors.Is(err, ErrSubjectMismatch) {
		t.Fatalf("err %v", err)
	}
}

func TestAccept_SchemaFailure(t *testing.T) {
	t.Parallel()
	_, err := Accept([]byte(`{"profileVersion":"0.1.0"}`), identity.Entity{Name: "x", ID: testID}, Options{})
	if !errors.Is(err, ErrNotAccepted) || !errors.Is(err, validate.ErrValidation) {
		t.Fatalf("err %v", err)
	}
	_, err = Accept([]byte(`not json`), identity.Entity{Name: "x", ID: testID}, Options{})
	if !errors.Is(err, ErrNotAccepted) {
		t.Fatalf("err %v", err)
	}
}

func TestAccept_TamperedOrUnverifiable(t *testing.T) {
	t.Parallel()
	subject, did := ed25519Key(t)
	raw := signed(t, did, ts, map[string]sign.Signer{RoleSubject: subject})
	// A host that edits the description breaks every signature (payload_hash no longer matches).
	tampered := []byte(strings.Replace(string(raw), "One paragraph.", "Something else.", 1))
	if _, err := Accept(tampered, identity.Entity{Name: "x", ID: testID, Key: did}, Options{Now: fixedNow}); !errors.Is(err, ErrNoVerifiedSignature) {
		t.Fatalf("err %v", err)
	}

	// An alg the schema admits but this SDK cannot verify confers nothing (§5.1).
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	doc["signatures"].([]any)[0].(map[string]any)["alg"] = "ecdsa-p256"
	b, _ := json.Marshal(doc)
	if _, err := Accept(b, identity.Entity{Name: "x", ID: testID, Key: did}, Options{Now: fixedNow}); !errors.Is(err, ErrNoVerifiedSignature) {
		t.Fatalf("err %v", err)
	}
}

// One failed signature does not sink a profile another signature makes acceptable.
func TestAccept_IgnoresFailedSignatures(t *testing.T) {
	t.Parallel()
	subject, did := ed25519Key(t)
	raw := signed(t, did, ts, map[string]sign.Signer{RoleSubject: subject})
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	sigs := doc["signatures"].([]any)
	bad := map[string]any{}
	for k, v := range sigs[0].(map[string]any) {
		bad[k] = v
	}
	bad["kid"] = "did:key:z6Mkf5rGMoatrSj1f4CyvuHBeXJELe9RPdzo2rqqC2DoEvwW"
	doc["signatures"] = append([]any{bad}, sigs...)
	b, _ := json.Marshal(doc)
	acc, err := Accept(b, identity.Entity{Name: "x", ID: testID, Key: did}, Options{Now: fixedNow})
	if err != nil {
		t.Fatal(err)
	}
	if acc.Signatures[0].OK() || !acc.Signatures[1].OK() {
		t.Fatalf("%+v", acc.Signatures)
	}
}

func TestAccept_UpdatedInFuture(t *testing.T) {
	t.Parallel()
	subject, did := ed25519Key(t)
	entry := identity.Entity{Name: "x", ID: testID, Key: did}
	now := fixedNow()

	within := signed(t, did, now.Add(4*time.Minute).Format(time.RFC3339), map[string]sign.Signer{RoleSubject: subject})
	if _, err := Accept(within, entry, Options{Now: fixedNow}); err != nil {
		t.Fatalf("within skew: %v", err)
	}
	beyond := signed(t, did, now.Add(6*time.Minute).Format(time.RFC3339), map[string]sign.Signer{RoleSubject: subject})
	if _, err := Accept(beyond, entry, Options{Now: fixedNow}); !errors.Is(err, ErrUpdatedInFuture) {
		t.Fatalf("err %v", err)
	}
	// Default clock: a 2026-12-10 profile is not in the future of time.Now.
	past := signed(t, did, ts, map[string]sign.Signer{RoleSubject: subject})
	if _, err := Accept(past, entry, Options{}); err != nil {
		t.Fatal(err)
	}
}

func TestSameDID(t *testing.T) {
	t.Parallel()
	cases := []struct {
		a, b string
		want bool
	}{
		{"did:key:z6Mk", "did:key:z6Mk", true},
		{"did:key:z6Mk", "did:key:z6MK", false},
		{"did:web:example.com", "DID:web:example.com", false},
		{"did:pkh:eip155:1:0xAbC", "did:pkh:eip155:1:0xabc", true},
		{"did:pkh:eip155:1:0xabc", "did:pkh:eip155:137:0xabc", false},
		{"did:pkh:EIP155:1:0xabc", "did:pkh:eip155:1:0xABC", false},
		{"did:pkh:tezos:NetX:tz1Ab", "did:pkh:tezos:NetX:tz1ab", false},
		{"", "", false},
		{"did:key:z", "", false},
	}
	for _, c := range cases {
		if got := SameDID(c.a, c.b); got != c.want {
			t.Errorf("SameDID(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

func TestTrust_String(t *testing.T) {
	t.Parallel()
	if TrustNone.String() != "none" {
		t.Fatal(TrustNone.String())
	}
}

// Members are read by exact name: an unknown "Entity" (which the schema does not refuse) never
// replaces the validated "entity" that Accept binds the profile to.
func TestProfile_UnmarshalExactKeys(t *testing.T) {
	t.Parallel()
	raw := `{"profileVersion":"0.1.0","updated":"` + ts + `",` +
		`"entity":{"name":"Alice","key":"did:key:zAlice"},` +
		`"Entity":{"name":"Mallory","key":"did:key:zMallory"},` +
		`"signatures":[]}`
	var p Profile
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	if p.Entity.Key != "did:key:zAlice" || p.Entity.Name != "Alice" || p.ProfileVersion != "0.1.0" {
		t.Fatalf("%+v", p)
	}
	// An absent member keeps the receiver's value; a present one replaces it.
	if err := json.Unmarshal([]byte(`{"updated":"2026-12-11T00:00:00Z"}`), &p); err != nil {
		t.Fatal(err)
	}
	if p.Updated != "2026-12-11T00:00:00Z" || p.Entity.Key != "did:key:zAlice" || p.ProfileVersion != "0.1.0" {
		t.Fatalf("%+v", p)
	}
	if err := json.Unmarshal([]byte(`{"entity":5}`), &p); err == nil {
		t.Fatal("expected type error")
	}
	if err := json.Unmarshal([]byte(`[]`), &p); err == nil {
		t.Fatal("expected error")
	}
}

func TestProfile_UpdatedTime(t *testing.T) {
	t.Parallel()
	p := Profile{Updated: ts}
	got, err := p.UpdatedTime()
	if err != nil || !got.Equal(time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)) {
		t.Fatal(got, err)
	}
}

// UpdatedTime accepts every RFC 3339 §5.6 form the schema's date-time format accepts, so a
// profile that passes the schema never fails Accept on its own timestamp.
func TestProfile_UpdatedTime_RFC3339Forms(t *testing.T) {
	t.Parallel()
	nextDay := time.Date(2017, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		in   string
		want time.Time
	}{
		{"2026-12-10t00:00:00Z", time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)},
		{"2026-12-10T00:00:00z", time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)},
		{"2026-12-10t00:00:00z", time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)},
		{"2026-12-10t07:00:00+07:00", time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)},
		{"2026-12-10T00:00:00.5Z", time.Date(2026, 12, 10, 0, 0, 0, 5e8, time.UTC)},
		{"2016-12-31T23:59:60Z", nextDay},
		{"2016-12-31t23:59:60z", nextDay},
		{"2016-12-31T23:59:60.25Z", nextDay.Add(250 * time.Millisecond)},
		{"2017-01-01T06:59:60+07:00", nextDay}, // 23:59:60 UTC written in another offset
	} {
		p := Profile{Updated: tc.in}
		got, err := p.UpdatedTime()
		if err != nil || !got.Equal(tc.want) {
			t.Errorf("%q: got %v, %v; want %v", tc.in, got, err, tc.want)
		}
		if err := validate.Profile(signedShape(tc.in)); err != nil {
			t.Errorf("%q: schema refuses a form UpdatedTime accepts: %v", tc.in, err)
		}
	}
	for _, bad := range []string{
		"2016-12-31T12:30:60Z", // leap second only at 23:59 UTC
		"2016-12-31T23:59:61Z",
		"2026-12-10 00:00:00Z",
		"2026-12-10",
		"",
	} {
		if _, err := (&Profile{Updated: bad}).UpdatedTime(); err == nil {
			t.Errorf("%q: expected error", bad)
		}
	}
}

// signedShape is a minimal schema-valid profile document carrying updated, for checking that
// the schema and UpdatedTime agree on a timestamp form; it is not checked for signatures.
func signedShape(updated string) []byte {
	raw, _ := json.Marshal(map[string]any{
		"profileVersion": Version,
		"updated":        updated,
		"entity":         map[string]any{"name": "A", "id": testID, "key": "did:key:z6MkhaXgBZDvotDkL5257faiztiGiC2QtKLGpbnnEGta2doK"},
		"signatures": []any{map[string]any{
			"alg": "ed25519", "kid": "did:key:z6MkhaXgBZDvotDkL5257faiztiGiC2QtKLGpbnnEGta2doK",
			"ts": ts, "payload_hash": "sha256:" + strings.Repeat("0", 64), "role": RoleSubject,
			"sig": "AA",
		}},
	})
	return raw
}

// A correctly self-signed profile whose updated uses lowercase separators or a leap second is
// accepted; the signed bytes are not rewritten (the signature still verifies over them).
func TestAccept_UpdatedLowercaseAndLeapSecond(t *testing.T) {
	t.Parallel()
	subject, did := ed25519Key(t)
	entry := identity.Entity{Name: "x", ID: testID, Key: did}
	for _, updated := range []string{"2026-12-10t00:00:00z", "2016-12-31T23:59:60Z"} {
		raw := signed(t, did, updated, map[string]sign.Signer{RoleSubject: subject})
		acc, err := Accept(raw, entry, Options{Now: fixedNow})
		if err != nil {
			t.Fatalf("%q: %v", updated, err)
		}
		if acc.Profile.Updated != updated {
			t.Fatalf("Updated rewritten: %q", acc.Profile.Updated)
		}
	}
}
