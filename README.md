# dp1-go

[![Test](https://github.com/display-protocol/dp1-go/actions/workflows/test.yaml/badge.svg)](https://github.com/display-protocol/dp1-go/actions/workflows/test.yaml?query=branch%3Amain)
[![Lint](https://github.com/display-protocol/dp1-go/actions/workflows/lint.yaml/badge.svg)](https://github.com/display-protocol/dp1-go/actions/workflows/lint.yaml?query=branch%3Amain)
[![codecov](https://codecov.io/gh/display-protocol/dp1-go/graph/badge.svg)](https://codecov.io/gh/display-protocol/dp1-go)

Go SDK for the [DP-1 protocol](https://github.com/display-protocol/dp1): playlists, playlist-groups (exhibitions), ref manifests, profiles, JCS signing payloads (RFC 8785), signature verification (Ed25519 + Ethereum EIP-191), and registered JSON Schema extensions.

**Module:** `github.com/display-protocol/dp1-go` · **Requires:** Go 1.22+

## Install

```bash
go get github.com/display-protocol/dp1-go
```

## Parse and Validate

All entrypoints validate raw JSON against embedded JSON Schema (draft 2020-12), then decode into typed structs.

| Function | Document |
| -------- | -------- |
| `ParseAndValidatePlaylist` | Core playlist |
| `ParseAndValidatePlaylistWithPlaylistsExtension` | Core playlist + **playlists** extension overlay |
| `ParseAndValidatePlaylistByFields` | Core, playlists extension, content rating, or both, chosen from members present |
| `ParseAndValidatePlaylistGroup` | Playlist-group (exhibition, deprecated) |
| `ParseAndValidateRefManifest` | Ref manifest |
| `ParseAndValidateChannel` | **channels** extension document |
| `ParseAndValidateProfile` | Profile (core v1.2.0 `profile.md`, draft) |

```go
import "github.com/display-protocol/dp1-go"

p, err := dp1.ParseAndValidatePlaylist(playlistJSON)
m, err := dp1.ParseAndValidateRefManifest(manifestJSON)
ch, err := dp1.ParseAndValidateChannel(channelJSON)
```

For package-level APIs (`merge`, `displayat`, `profile`, `playlist.ResolveDynamicQuery`, `extension/*`), see Go package docs (`go doc`).

### Errors & `dpVersion`

- `errors.Is(err, dp1.ErrValidation)` — JSON Schema validation failed (mapped playlist errors still wrap `ErrValidation`).
- `errors.As(err, &coded)` into `*dp1.CodedError` — stable `ErrorCode` (`CodePlaylistInvalid`, `CodePlaylistGroupInvalid`, `CodeRefManifestInvalid`, `CodeChannelInvalid`, `CodeProfileInvalid`, `CodeSigInvalid`).
- `dp1.ParseDPVersion(p.DPVersion)` and `dp1.WarnMajorMismatch(v, 1)` implement DP-1 §12 version checks.

## Contract Network (DP-1 §6, v1.2.0)

`provenance.contract.chain` is a family (`evm`, `tezos`, …) and **never names a network**. The network is `chainId`, a CAIP-2 id such as `eip155:8453`. A contract carrying `chain: "evm"` without `chainId` has an **unspecified** network — never assume Ethereum mainnet (`eip155:1`).

```go
c := item.Provenance.Contract

if chainID, ok := c.Network(); ok {
    // document names the network
} else {
    // unspecified: a legacy lookup on eip155:1 is unverified and must not be stored as the item's network
}

key, ok := c.TokenKey() // "<chainId>:<address>:<tokenId>"; false without all three

// Producer rule: dpVersion >= 1.2.0 requires chainId on every evm onChain /
// seriesRegistry contract. The schema cannot check it, so call before signing.
findings, err := playlist.CheckChainIDs(&p)
```

`playlist.ParseChainID` splits a CAIP-2 id into namespace and reference. The schema checks `chainId` against `chain` (`eip155:*` with `evm`, `tezos:*` with `tezos`, none with `bitmark`).

## Signing (`github.com/display-protocol/dp1-go/sign`)

Implements DP-1 §7.1: strip signature fields → JCS (RFC 8785) → append LF → SHA-256. Every algorithm signs that 32-byte digest. Supports Ed25519 (`ed25519`, `did:key`) and Ethereum EIP-191 (`eip191`, `did:pkh:eip155`).

### Sign & Verify

```go
import (
    "encoding/json"
    "github.com/ethereum/go-ethereum/crypto"
    "github.com/display-protocol/dp1-go/playlist"
    "github.com/display-protocol/dp1-go/sign"
)

priv, _ := crypto.GenerateKey()
raw, _ := json.Marshal(doc)

sig, err := sign.SignMultiEIP191(raw, priv, 1, playlist.RoleCurator, "2026-04-13T10:00:00Z")
err = sign.VerifyMultiSignature(raw, sig) // dispatches by sig.Alg (ed25519 or eip191)
```

For Ed25519, use `sign.SignMultiEd25519` and `sign.Ed25519DIDKey` / `sign.Ed25519PublicKeyFromDIDKey`. For payload hashes, use `sign.PayloadHashString` / `sign.VerifyPayloadHash`.

### Verifying a Whole Document's `signatures[]`

Prefer the whole-document calls over looping `sign.VerifyMultiSignature` yourself: they canonicalize the document **once** regardless of entry count (dominant cost on multi-megabyte playlists). Documents may mix `ed25519` and `eip191` entries.

- `sign.VerifyMultiSignaturesJSON(raw) (ok bool, failed []playlist.Signature, err error)` — plus typed wrappers `VerifyPlaylistSignatures`, `VerifyPlaylistGroupSignatures`, `VerifyChannelSignatures`.
- `sign.VerifyMultiSignaturesJSONDetailed(raw) ([]sign.SignatureResult, error)` — single pass returning every entry's own error (`sign.ErrPayloadHashMismatch`, `sign.ErrUnsupportedAlg`, `sign.ErrSigInvalid`).

```go
results, err := sign.VerifyMultiSignaturesJSONDetailed(raw)
if errors.Is(err, sign.ErrNoSignatures) { /* unsigned document */ }
for _, r := range results {
    switch {
    case r.OK():
        // r.Signature.Kid attested this document
    case errors.Is(r.Err, sign.ErrUnsupportedAlg):
        // entry uses an algorithm this build does not implement
    case errors.Is(r.Err, sign.ErrPayloadHashMismatch), errors.Is(r.Err, sign.ErrSigInvalid):
        // mismatch or invalid signature
    }
}
```

### Non-Obvious Signing Boundaries

- **Unsupported algorithms fail closed:** `ecdsa-secp256k1` and `ecdsa-p256` are listed in §7.1.1 and the schema, but the spec defines neither their signature encoding nor their `kid` form. No verifier is registered for them, so they fail with `sign.ErrUnsupportedAlg` (`sign.RegisterVerifier` accepts a caller's own).
- **Timestamps (`ts`) & replay:** `payload_hash` prevents cross-document replay; cross-chain replay is not prevented. `ts` is not covered by the signature and is checked only via `sign.VerifyMultiSignaturesJSONAt(raw, now)` or `sign.CheckTs(ts, now)` (rejects future timestamps beyond `sign.MaxTsFutureSkew` with `sign.ErrTsInFuture` or malformed ones with `sign.ErrTsInvalid`).
- **Legacy `signature` (v1.0.x, deprecated):** names no key (§7.1.2), so verify against caller-trusted keys with `sign.VerifyLegacySignatureJSON(raw, trusted)` (returns the matching `ed25519.PublicKey`, or `ErrNoLegacySignature` / `ErrNoTrustedKeys` / `ErrSigInvalid`).

## Breaking Changes

This module is `v0.x`; minor versions may break source compatibility (for example, `v0.6.0` changed `refmanifest.Thumbnail.W`/`.H` from `int` to `*int` so absent dimensions are distinguishable from zero). See [CHANGELOG.md](CHANGELOG.md) for rationale and migration notes.

## Schemas

Embedded schemas under `internal/schema/` are byte copies of [`display-protocol/dp1`](https://github.com/display-protocol/dp1) at the commit pinned in `internal/schema/dp1-commit.txt`. `scripts/check-schema-sync.sh <dp1-checkout>` checks parity and runs in CI on every schema change.

Core documents validate against the v1.2.0 schema regardless of declared `dpVersion` (minor versions are additive); v1.1.0 core schemas remain embedded because the channels extension references the v1.1.0 Ref Manifest `Entity`. `extensions/content-rating/` is a draft overlay (`v0.1.0`) whose shape may change with a version bump.

## Testing

```bash
go test ./... -race -count=1
bash scripts/check-coverage.sh 80   # merged module coverage threshold (CI)
```

## License

See [LICENSE](LICENSE).
