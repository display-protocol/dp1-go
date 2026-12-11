// Package profile implements the DP-1 Profile document (core v1.2.0 profile.md,
// schemas/profile.json, profileVersion 0.1.0): a signed, updatable description of one person
// or organization that an Entity points to with ref.
//
// The package covers the document and the acceptance rules a consumer applies to a profile it
// has already fetched (profile.md §4.2-§4.4). Fetching, caching and discovery are the
// consumer's: this SDK does no network I/O, and §1.2 leaves discovery, revocation and
// multi-wallet proofs undefined.
//
// Signing a profile needs nothing new. A profile is signed as DP-1 §7.1.1 signs a playlist
// (profile.md §5.1), so [sign.SignMulti] over the unsigned document produces each entry of
// "signatures"; pass one of the Role* constants below as its role.
package profile

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/display-protocol/dp1-go/extension/identity"
	"github.com/display-protocol/dp1-go/internal/validate"
	"github.com/display-protocol/dp1-go/playlist"
	"github.com/display-protocol/dp1-go/sign"
)

// Version is the profileVersion this package implements.
const Version = "0.1.0"

// Signature roles a profile's signatures may declare (profile.md §5.1). A role is what the
// signer says it is: it is not covered by the signature, and [Accept] never grants trust on
// it. Trust follows the signer's kid (§4.3).
const (
	RoleSubject     = "subject"
	RolePublisher   = "publisher"
	RoleInstitution = "institution"
	RoleAgent       = "agent"
	RoleFeed        = "feed"
)

// Profile is one Profile document.
//
// Entity is the core Entity with Key required and without Role or Ref, both of which the
// schema refuses: a profile carries no role (it follows from where a document names someone)
// and profiles do not chain.
type Profile struct {
	ProfileVersion string `json:"profileVersion"`
	// Updated is the RFC 3339 time this version of the profile was written. It is inside the
	// signed bytes and orders versions (§4.4); see [Profile.UpdatedTime].
	Updated    string               `json:"updated"`
	Entity     identity.Entity      `json:"entity"`
	Signatures []playlist.Signature `json:"signatures"`
}

// UnmarshalJSON reads the four members by their exact JSON names. A member the document does
// not carry leaves the receiver's field as it was, as with the default decoder and the other
// exact-key decoders in this module (identity.Entity, PlaylistItem, refmanifest.Manifest).
//
// The profile schema does not set additionalProperties, so a document may carry an "Entity"
// or "UPDATED" member the schema sees only as unknown. encoding/json would fold such a member
// onto the field (the last case variant in document order wins), and the entity.key that
// [Accept] binds the profile to would then be one the schema never validated. Entity's own
// UnmarshalJSON does the same for "key" one level down.
func (p *Profile) UnmarshalJSON(data []byte) error {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return err
	}
	out := *p // receiver-merge: start from what the receiver holds, not from zero
	for name, dst := range map[string]any{
		"profileVersion": &out.ProfileVersion,
		"updated":        &out.Updated,
		"entity":         &out.Entity,
		"signatures":     &out.Signatures,
	} {
		raw, ok := top[name]
		if !ok {
			continue
		}
		if err := json.Unmarshal(raw, dst); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	*p = out
	return nil
}

// UpdatedTime parses Updated as RFC 3339 (§5.6), accepting every form the schema's date-time
// format accepts: [time.Parse] with [time.RFC3339] alone takes fewer. It refuses a lowercase
// "t" separator or "z" offset, both of which RFC 3339 §5.6 allows, and a leap second (":60"),
// which it reports as out of range. A profile carrying one would pass [ParseAndValidateProfile]
// and then fail [Accept], so a valid, trusted profile would fall back to the inline Entity.
//
// Updated itself is never rewritten: it is inside the signed bytes. Only the copy handed to
// the parser is normalised. A leap second is read as the first instant of the next minute
// (23:59:60Z → 00:00:00Z the next day), as Go's time has no leap seconds; it is accepted only
// where RFC 3339 allows one, at 23:59 UTC.
func (p *Profile) UpdatedTime() (time.Time, error) {
	return parseRFC3339(p.Updated)
}

func parseRFC3339(s string) (time.Time, error) {
	b := []byte(s)
	// "YYYY-MM-DDTHH:MM:SS" is fixed-width in RFC 3339, so the separator is byte 10 and the
	// seconds are bytes 17–18; anything shorter is left for time.Parse to refuse.
	if len(b) > 10 && b[10] == 't' {
		b[10] = 'T'
	}
	if n := len(b); n > 0 && b[n-1] == 'z' {
		b[n-1] = 'Z'
	}
	leap := len(b) >= 19 && string(b[17:19]) == "60"
	if leap {
		b[17], b[18] = '5', '9'
	}
	t, err := time.Parse(time.RFC3339, string(b))
	if err != nil {
		return time.Time{}, err
	}
	if leap {
		if u := t.UTC(); u.Hour() != 23 || u.Minute() != 59 {
			return time.Time{}, fmt.Errorf("parsing time %q: leap second not at 23:59 UTC", s)
		}
		t = t.Add(time.Second)
	}
	return t, nil
}

// SameDID reports whether two DIDs name the same identity under profile.md §4.3: compared as
// strings, except that the address in a did:pkh:eip155 identifier is case-insensitive (an EVM
// address may be written checksummed or in lower case). The chain id is part of the string:
// did:pkh:eip155:1:0xabc and did:pkh:eip155:137:0xabc are different DIDs here, as the spec's
// string comparison makes them. An empty DID matches nothing, itself included.
func SameDID(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	const pkh = "did:pkh:eip155:"
	if !strings.HasPrefix(a, pkh) || !strings.HasPrefix(b, pkh) {
		return false
	}
	ai, bi := strings.LastIndexByte(a, ':'), strings.LastIndexByte(b, ':')
	return a[:ai] == b[:bi] && strings.EqualFold(a[ai+1:], b[bi+1:])
}

// Trust is the standing of the signer whose signature made a profile acceptable, in the order
// of preference of profile.md §4.3: the subject first, then a trusted publisher.
type Trust int

const (
	// TrustNone is the zero value; an accepted profile never carries it.
	TrustNone Trust = iota
	// TrustPublisher: signed by a publisher the consumer listed in [Options.TrustedPublishers]
	// ("on behalf of" the subject).
	TrustPublisher
	// TrustSubject: signed by the DID in the referring entry's key, which condition 3 makes
	// the profile's entity.key too ("self-signed"). It proves only that the holder of that key
	// wrote the profile; the referring document's signer is who tied the key to the person.
	TrustSubject
)

func (t Trust) String() string {
	switch t {
	case TrustSubject:
		return "subject"
	case TrustPublisher:
		return "publisher"
	default:
		return "none"
	}
}

// Errors from [Accept]. Every one of them wraps [ErrNotAccepted], so a caller that only needs
// to fall back to the inline Entity checks that one; the others say which §4.2 condition
// failed. A schema failure also wraps the validate package's ErrValidation (dp1.ErrValidation).
var (
	ErrNotAccepted = errors.New("dp1: profile not accepted")

	// ErrEntryWithoutKey: the referring entry has no key, so no profile may be followed or
	// accepted for it (§4.1).
	ErrEntryWithoutKey = fmt.Errorf("%w: referring entry has no key", ErrNotAccepted)
	// ErrNoVerifiedSignature: no signature verified (§4.2 condition 2). Signatures that do not
	// verify, including every alg this SDK has no verifier for, confer nothing (§5.1).
	ErrNoVerifiedSignature = fmt.Errorf("%w: no signature verifies", ErrNotAccepted)
	// ErrSubjectMismatch: the profile's entity.key is not the referring entry's key (§4.2
	// condition 3), whoever signed it.
	ErrSubjectMismatch = fmt.Errorf("%w: profile is about another subject", ErrNotAccepted)
	// ErrNoCountedSigner: signatures verified, but none by the subject or a trusted publisher
	// (§4.2 condition 4). The profile MUST NOT replace the inline Entity; a consumer MAY still
	// show it separately, attributed to its signer.
	ErrNoCountedSigner = fmt.Errorf("%w: no signer counts for this entry", ErrNotAccepted)
	// ErrUpdatedInFuture: updated is more than [MaxFutureSkew] ahead of the consumer's clock
	// (§4.4, a SHOULD this package applies).
	ErrUpdatedInFuture = fmt.Errorf("%w: updated is in the future", ErrNotAccepted)
)

// MaxFutureSkew is how far ahead of the consumer's clock a profile's updated may be before
// [Accept] rejects it (profile.md §4.4: "more than five minutes in the future").
const MaxFutureSkew = 5 * time.Minute

// Options configures [Accept].
type Options struct {
	// TrustedPublishers are the signers this consumer has chosen to trust for profiles
	// (§4.3), compared with [SameDID]. How it chooses them is its own policy. Signing the
	// referring document does not put a signer here on its own: a playlist's or channel's
	// signer vouches for what it wrote inline, not for a profile it points to.
	TrustedPublishers []string
	// Now is the consumer's clock, for the §4.4 future-updated check. Nil means time.Now.
	Now func() time.Time
}

// Acceptance is the outcome of a profile [Accept] took.
type Acceptance struct {
	Profile *Profile
	// Trust is the standing of Signer: TrustSubject when the subject's signature verified,
	// otherwise TrustPublisher.
	Trust Trust
	// Signer is the kid of the signature that made the profile acceptable, the subject's when
	// both the subject and a trusted publisher signed.
	Signer string
	// Signatures is every entry's verification outcome, in array order. Entries that failed
	// confer nothing; they are reported so a caller can log why.
	Signatures []sign.SignatureResult
}

// Accept decides whether raw, a profile fetched for the referring entry entry, may replace
// that entry's inline description (profile.md §4.2). It holds only when:
//
//  1. raw validates against schemas/profile.json;
//  2. at least one signature verifies (§5.1: the public key comes from the kid DID itself,
//     never from the profile's host; ed25519 did:key and eip191 did:pkh:eip155 are the
//     algorithms this SDK verifies, so a Tezos or ecdsa-* signature confers nothing);
//  3. the profile's entity.key and entry.Key are the same DID ([SameDID]), whoever signed;
//  4. a verified signer is the subject (entry.Key) or one of opts.TrustedPublishers.
//
// It also rejects a profile whose updated is more than [MaxFutureSkew] in the future (§4.4).
// Conditions are checked in that order and the first that fails is returned.
//
// Accept does not look at entry.Ref and does no I/O: the caller fetched raw, from entry.Ref or
// from its own cache. It does not order versions either: keeping the newer of two accepted
// profiles for one subject and signer (§4.4) needs state only the caller holds; compare
// [Profile.UpdatedTime]. On any error the consumer shows the inline Entity, and the referring
// document stays valid (§4.1).
func Accept(raw []byte, entry identity.Entity, opts Options) (*Acceptance, error) {
	if entry.Key == "" {
		return nil, ErrEntryWithoutKey
	}
	if err := validate.Profile(raw); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotAccepted, err)
	}
	var p Profile
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("%w: decode: %w", ErrNotAccepted, err)
	}

	results, err := sign.VerifyMultiSignaturesJSONDetailed(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNoVerifiedSignature, err)
	}
	var verified []string
	for _, r := range results {
		if r.OK() {
			verified = append(verified, r.Signature.Kid)
		}
	}
	if len(verified) == 0 {
		return nil, ErrNoVerifiedSignature
	}

	if !SameDID(entry.Key, p.Entity.Key) {
		return nil, ErrSubjectMismatch
	}

	acc := &Acceptance{Profile: &p, Signatures: results}
	for _, kid := range verified {
		if SameDID(kid, entry.Key) {
			acc.Trust, acc.Signer = TrustSubject, kid
			break
		}
	}
	if acc.Trust == TrustNone {
	publishers:
		for _, kid := range verified {
			for _, pub := range opts.TrustedPublishers {
				if SameDID(kid, pub) {
					acc.Trust, acc.Signer = TrustPublisher, kid
					break publishers
				}
			}
		}
	}
	if acc.Trust == TrustNone {
		return nil, ErrNoCountedSigner
	}

	// The schema's date-time format already held, and UpdatedTime accepts every form it does
	// (lowercase separators, leap seconds), so a parse failure here is not expected; it is
	// still refused rather than treated as "not in the future".
	updated, err := p.UpdatedTime()
	if err != nil {
		return nil, fmt.Errorf("%w: updated: %w", ErrNotAccepted, err)
	}
	now := time.Now
	if opts.Now != nil {
		now = opts.Now
	}
	if updated.After(now().Add(MaxFutureSkew)) {
		return nil, ErrUpdatedInFuture
	}
	return acc, nil
}
