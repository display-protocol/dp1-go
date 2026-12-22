package sign

import "errors"

// ErrSigInvalid indicates signature verification failed.
var ErrSigInvalid = errors.New("dp1: invalid signature")

// ErrUnsupportedAlg is returned when a signature uses a non-Ed25519 algorithm (not yet implemented).
var ErrUnsupportedAlg = errors.New("dp1: signature algorithm not implemented")

// ErrNoSignatures is returned by [VerifyMultiSignaturesJSON] (and the playlist / playlist-group /
// channel wrappers) when the document has no "signatures" array or it is empty.
var ErrNoSignatures = errors.New("dp1: no signatures in document")

// ErrPayloadHashMismatch is returned when a signature entry's payload_hash does not match the
// canonical document digest (DP-1 §7.1) — the document is not the one that was signed. It is a
// distinct failure from [ErrSigInvalid], which means the signature itself did not verify over a
// document whose digest did match.
//
// Unlike the sentinels above it carries no "dp1: " prefix. Its text predates it being a sentinel,
// and consumers (feral-controld's sigverify among them) classify this failure with
// strings.Contains(err.Error(), "payload_hash") because there was nothing to match on with
// errors.Is. Keep the message byte-identical; new callers should use errors.Is instead.
var ErrPayloadHashMismatch = errors.New("payload_hash does not match canonical document digest")

// ErrTsInFuture is returned by [CheckTs] and [VerifyMultiSignaturesJSONAt] when a signature
// entry's ts is more than [MaxTsFutureSkew] ahead of the verifier's clock (DP-1 §7.1.1,
// Signature Verification step 5). It is not a signature failure: on a result from
// [VerifyMultiSignaturesJSONAt] it means the signature itself verified.
var ErrTsInFuture = errors.New("dp1: signature ts is in the future")

// ErrTsInvalid is returned by [CheckTs] and [VerifyMultiSignaturesJSONAt] when a signature
// entry's ts is not an RFC 3339 date-time, so it cannot be checked against a clock. A document
// that passed schema validation never produces it (signatures[].ts is format date-time).
var ErrTsInvalid = errors.New("dp1: signature ts is not a timestamp")

// ErrNoLegacySignature is returned by [VerifyLegacySignatureJSON] when the document has no
// legacy top-level "signature" (DP-1 §7.1.2) to verify: the member is absent, null or empty.
var ErrNoLegacySignature = errors.New("dp1: no legacy signature in document")

// ErrNoTrustedKeys is returned by [VerifyLegacySignatureJSON] when the caller's trust set is
// empty. A legacy signature names no key (§7.1.2), so without trusted keys nothing can verify;
// this is the caller's configuration, not a property of the document.
var ErrNoTrustedKeys = errors.New("dp1: no trusted keys to verify a legacy signature against")
