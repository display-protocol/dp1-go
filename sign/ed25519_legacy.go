package sign

import (
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

const legacyPrefix = "ed25519:"

// parseLegacySignature decodes a legacy "ed25519:<hex>" value (DP-1 §7.1.2) into the 64
// signature bytes. Every failure is an [ErrSigInvalid]: the value cannot be a signature.
func parseLegacySignature(legacySig string) ([]byte, error) {
	if legacySig == "" {
		return nil, fmt.Errorf("%w: empty legacy signature", ErrSigInvalid)
	}
	if !strings.HasPrefix(legacySig, legacyPrefix) {
		return nil, fmt.Errorf("%w: expected prefix %q", ErrSigInvalid, legacyPrefix)
	}
	sig, err := hex.DecodeString(strings.TrimPrefix(legacySig, legacyPrefix))
	if err != nil {
		return nil, fmt.Errorf("%w: decode hex: %w", ErrSigInvalid, err)
	}
	if len(sig) != ed25519.SignatureSize {
		return nil, fmt.Errorf("%w: bad signature length %d", ErrSigInvalid, len(sig))
	}
	return sig, nil
}

// VerifyLegacyEd25519 verifies a v1.0.x legacy playlist signature (DP-1 §7.1.2).
// The signed message is the raw 32-byte SHA-256 digest of the §7.1 signing octets (same as v1.1+ multi-sig).
//
// pub must be a 32-byte Ed25519 public key; any other length is an error (it used to panic inside
// crypto/ed25519). To verify the "signature" a document carries against a set of trusted keys,
// use [VerifyLegacySignatureJSON].
func VerifyLegacyEd25519(rawPlaylistJSON []byte, legacySig string, pub ed25519.PublicKey) error {
	sig, err := parseLegacySignature(legacySig)
	if err != nil {
		return err
	}
	if len(pub) != ed25519.PublicKeySize {
		return fmt.Errorf("ed25519 public key must be %d bytes, got %d", ed25519.PublicKeySize, len(pub))
	}
	digest, err := signingDigest(rawPlaylistJSON)
	if err != nil {
		return err
	}
	if !ed25519.Verify(pub, digest[:], sig) {
		return ErrSigInvalid
	}
	return nil
}

// VerifyLegacySignatureJSON verifies the deprecated top-level "signature" of rawSignedJSON
// (DP-1 §7.1.2, "ed25519:<hex>") against a caller-supplied trust set, and returns the trusted key
// that made it.
//
// A legacy signature names no key: "the public key is not transmitted inside the playlist"
// (§7.1.2), so it can only be judged against keys the verifier already trusts. Where those come
// from is the caller's — §7.1.2 and §7.1.3 list the player's embedded trust store or
// pre-configured trust anchors, the feed's JWKS endpoint, and the root of a signed capsule. This
// function does no I/O and resolves nothing; it takes the resulting Ed25519 public keys.
//
// The document verifies when any one key in trusted verifies the signature; signer is that key
// (the first in trusted order — an Ed25519 signature verifies under one key only, so order does
// not change the answer). The document is parsed and canonicalized once, whatever the size of the
// trust set.
//
// Errors, each classifiable with errors.Is:
//   - [ErrNoLegacySignature]: the document has no "signature" member, or it is null or "".
//     Checked first, so a caller can tell "nothing to verify" from a configuration problem.
//   - [ErrNoTrustedKeys]: trusted is empty. Nothing can verify against no keys, and reporting
//     that as an invalid signature would blame the document for the caller's configuration.
//   - [ErrSigInvalid]: "signature" is not a string of the "ed25519:<hex>" form with a 64-byte
//     signature, or no trusted key verifies it.
//   - a plain error when rawSignedJSON is not a JSON object, or a key in trusted is not 32 bytes.
//     The whole set is checked before any verification, so a malformed key is reported even when
//     another key would have verified: a trust set with a bad entry is misconfigured.
//
// This function looks only at "signature". A document that also carries "signatures" is not
// judged by it: §7.1.3 has players prioritize "signatures" when both are present, which is the
// caller's sequencing — verify the array with [VerifyMultiSignaturesJSONDetailed] or
// [VerifyMultiSignaturesJSONAt], and call this for the legacy field when the policy wants it.
func VerifyLegacySignatureJSON(rawSignedJSON []byte, trusted []ed25519.PublicKey) (signer ed25519.PublicKey, err error) {
	// The one parse of the document: the signature is read from it and the digest is computed
	// from it below. Decoding here and then calling signingDigest(rawSignedJSON) would parse a
	// multi-megabyte playlist twice.
	envelope, err := decodeTopLevel(rawSignedJSON)
	if err != nil {
		return nil, err
	}
	if envelope == nil {
		// JSON null decodes into a nil map without error; it is not a document.
		return nil, fmt.Errorf("strip signatures: document is not a JSON object")
	}
	rawSig, ok := envelope["signature"]
	if !ok || string(rawSig) == "null" {
		return nil, ErrNoLegacySignature
	}
	var legacySig string
	if err := json.Unmarshal(rawSig, &legacySig); err != nil {
		return nil, fmt.Errorf("%w: legacy signature is not a string", ErrSigInvalid)
	}
	if legacySig == "" {
		return nil, ErrNoLegacySignature
	}
	if len(trusted) == 0 {
		return nil, ErrNoTrustedKeys
	}
	for i, pub := range trusted {
		if len(pub) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("trusted key %d: ed25519 public key must be %d bytes, got %d", i, ed25519.PublicKeySize, len(pub))
		}
	}
	sig, err := parseLegacySignature(legacySig)
	if err != nil {
		return nil, err
	}
	digest, err := signingDigestOfDecoded(envelope)
	if err != nil {
		return nil, err
	}
	for _, pub := range trusted {
		if ed25519.Verify(pub, digest[:], sig) {
			return pub, nil
		}
	}
	return nil, fmt.Errorf("%w: no trusted key verifies the legacy signature", ErrSigInvalid)
}

// SignLegacyEd25519 produces "ed25519:<hex>" over the same digest as PayloadHashString (same pipeline as multi-sig).
func SignLegacyEd25519(rawPlaylistJSON []byte, priv ed25519.PrivateKey) (string, error) {
	digest, err := signingDigest(rawPlaylistJSON)
	if err != nil {
		return "", err
	}
	sig := ed25519.Sign(priv, digest[:])
	return legacyPrefix + hex.EncodeToString(sig), nil
}
