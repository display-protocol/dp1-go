package sign

import (
	"fmt"
	"strings"
	"time"
)

// MaxTsFutureSkew is how far ahead of the verifier's clock a signature's ts may be before it is
// no longer "reasonable". DP-1 §7.1.1, Signature Verification step 5: players SHOULD verify
// timestamps are "not future-dated beyond clock skew tolerance of ~5 minutes". A ts exactly
// MaxTsFutureSkew ahead is still accepted; one nanosecond more is [ErrTsInFuture].
//
// The spec states only this upper bound. It sets no maximum age, so an old ts is always
// reasonable here: freshness (how old a signature a consumer still honors) is policy the
// consumer owns, not something this SDK can decide for it.
const MaxTsFutureSkew = 5 * time.Minute

// CheckTs applies DP-1 §7.1.1 step 5 to one signature entry's ts, against the caller's clock now.
//
// It returns nil when ts is a timestamp no later than now + [MaxTsFutureSkew], [ErrTsInFuture]
// when it is later than that, and [ErrTsInvalid] when ts is not a timestamp at all — a value
// nobody can call reasonable.
//
// ts is read as the schema types it (signatures[].ts, format date-time, i.e. RFC 3339), which is
// wider than the one form the spec prose shows (YYYY-MM-DDTHH:MM:SSZ): a numeric UTC offset,
// fractional seconds, lowercase "t"/"z" and a leap second (:60) are all schema-valid and are all
// accepted. The comparison is on the instant, so an offset form is compared correctly.
//
// ts is not covered by the signature (§7.1 strips the whole "signatures" array before hashing;
// the spec: timestamps "are not enforced cryptographically"). Anyone who can alter the document
// can alter ts, so this check catches a signer with a wrong clock or a careless forgery, and
// proves nothing about when a signature was really made.
func CheckTs(ts string, now time.Time) error {
	at, err := parseTs(ts)
	if err != nil {
		return fmt.Errorf("%w: %q", ErrTsInvalid, ts)
	}
	if at.After(now.Add(MaxTsFutureSkew)) {
		return fmt.Errorf("%w: ts %s is more than %s after %s",
			ErrTsInFuture, at.UTC().Format(time.RFC3339), MaxTsFutureSkew, now.UTC().Format(time.RFC3339))
	}
	return nil
}

// parseTs parses an RFC 3339 date-time as JSON Schema's "date-time" format admits it.
//
// time.Parse(time.RFC3339) alone is narrower than the format in two ways a signer may
// legitimately use, and refusing them would make a schema-valid entry look invalid:
//
//   - RFC 3339 §5.6 allows lowercase "t" and "z"; Go wants them uppercase. A date-time has no
//     other letters, so uppercasing the whole string is exact.
//   - RFC 3339 allows a leap second, seconds == 60; Go refuses it. It is read as the last second
//     of that minute plus one second, which is the instant it denotes. Go checks the field ranges
//     before it reports that failure, so the fallback is reached only for an otherwise valid value.
func parseTs(ts string) (time.Time, error) {
	s := strings.ToUpper(ts)
	// time.Parse accepts fractional seconds on input even though the layout names none.
	at, err := time.Parse(time.RFC3339, s)
	if err == nil {
		return at, nil
	}
	// "YYYY-MM-DDTHH:MM:60…": the seconds field sits at a fixed offset in every RFC 3339 form.
	const secAt = len("2006-01-02T15:04:")
	if len(s) >= secAt+2 && s[secAt:secAt+2] == "60" {
		if at, err2 := time.Parse(time.RFC3339, s[:secAt]+"59"+s[secAt+2:]); err2 == nil {
			return at.Add(time.Second), nil
		}
	}
	return time.Time{}, err
}

// VerifyMultiSignaturesJSONAt verifies every entry of a document's top-level "signatures" array
// as [VerifyMultiSignaturesJSONDetailed] does, and additionally applies the DP-1 §7.1.1 step 5
// timestamp check ([CheckTs]) to each entry, against the caller's clock now. It is the call for a
// consumer that follows that SHOULD — a player, typically; pass time.Now().
//
// Each [SignatureResult.Err] is what [VerifyMultiSignaturesJSONDetailed] reports for the entry
// when that is non-nil. The ts check runs only on an entry whose signature verified, so it never
// hides why a signature failed: [ErrTsInFuture] or [ErrTsInvalid] on a result therefore means
// "this key did sign this document, and the entry's ts is not reasonable". What to do with such
// an entry is the caller's policy; the spec makes the check a SHOULD and does not say the entry
// must be refused.
//
// The call's own error, and the single canonicalization of the document, are exactly those of
// [VerifyMultiSignaturesJSONDetailed]. The legacy top-level "signature" carries no ts and is not
// looked at; see [VerifyLegacySignatureJSON].
func VerifyMultiSignaturesJSONAt(rawSignedJSON []byte, now time.Time) ([]SignatureResult, error) {
	results, err := VerifyMultiSignaturesJSONDetailed(rawSignedJSON)
	if err != nil {
		return nil, err
	}
	for i := range results {
		if results[i].Err == nil {
			results[i].Err = CheckTs(results[i].Signature.Ts, now)
		}
	}
	return results, nil
}
