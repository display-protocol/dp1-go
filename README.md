# dp1-go

[![Test](https://github.com/display-protocol/dp1-go/actions/workflows/test.yaml/badge.svg)](https://github.com/display-protocol/dp1-go/actions/workflows/test.yaml?query=branch%3Amain)
[![Lint](https://github.com/display-protocol/dp1-go/actions/workflows/lint.yaml/badge.svg)](https://github.com/display-protocol/dp1-go/actions/workflows/lint.yaml?query=branch%3Amain)
[![codecov](https://codecov.io/gh/display-protocol/dp1-go/graph/badge.svg)](https://codecov.io/gh/display-protocol/dp1-go)

Go SDK for the [DP-1 protocol](https://github.com/display-protocol/dp1): playlists, playlist-groups (exhibitions), ref manifests, JCS signing payloads (RFC 8785), signature verification (Ed25519 + Ethereum EIP-191), and registered JSON Schema extensions.

**Module:** `github.com/display-protocol/dp1-go`

## Requirements

- Go 1.22+

## Install

```bash
go get github.com/display-protocol/dp1-go
```

## Usage

### Parse and validate

All entrypoints validate raw JSON against embedded JSON Schema (draft 2020-12), then decode into typed structs.

| Function | Document |
|----------|----------|
| `ParseAndValidatePlaylist` | Core playlist |
| `ParseAndValidatePlaylistWithPlaylistsExtension` | Core playlist + **playlists** extension overlay |
| `ParseAndValidatePlaylistByFields` | Core, playlists extension, content rating or both, chosen from the members the document carries |
| `ParseAndValidatePlaylistGroup` | Playlist-group (exhibition) |
| `ParseAndValidateRefManifest` | Ref manifest |
| `ParseAndValidateChannel` | **channels** extension document |
| `ParseAndValidateProfile` | Profile (core v1.2.0 `profile.md`, draft) |

```go
import "github.com/display-protocol/dp1-go"

p, err := dp1.ParseAndValidatePlaylist(playlistJSON)
if err != nil {
    return err
}

g, err := dp1.ParseAndValidatePlaylistGroup(groupJSON)
m, err := dp1.ParseAndValidateRefManifest(manifestJSON)
ch, err := dp1.ParseAndValidateChannel(channelJSON)
```

Playlist with the optional **playlists** extension overlay:

```go
p, err := dp1.ParseAndValidatePlaylistWithPlaylistsExtension(data)
```

Dynamic playlist items (playlists extension `dynamicQuery`): hydrate `{{placeholders}}` with `playlist.HydrationParams` (a query holding a `{{...}}` template that the params cannot resolve returns `playlist.ErrDynamicQueryHydration` and sends nothing), fetch the indexer, map response rows, validate each item with core `PlaylistItem` plus the playlists-extension overlay (`note` / `displayAt` / `inlineManifest` / `renditions`), and append after static items (an invalid row is discarded and reported to `DynamicQueryFetchOptions.OnInvalidItem`, or logged when that is nil; the valid rows are kept) via `(*playlist.Playlist).ResolveDynamicQuery` (pass `*http.Client`, or `nil` for `http.DefaultClient`, and `*playlist.DynamicQueryFetchOptions` or `nil` for HTTPS-only + SSRF-safe defaults). Set `AllowInsecureHTTP` on the options value to allow `http://` and local addresses (for example `httptest`). The same fetch and decode path is available as `playlist.PlaylistItemsFromDynamicQuery(ctx, dq, params, client, opts)` when you only need `[]PlaylistItem`. Use `errors.Is(err, playlist.ErrDynamicQueryEndpointPolicy)` when the outbound URL fails policy checks.

### Profiles (draft, DP-1 core `profile.md`)

An Entity's `name` is the full name and the optional `alias` the display name: show `Alias`, else `Name`, else `Key`. An Entity's `id` is the identity of a named person (an individual, a group or an organization): a UUID is globally unique, and any other `id` is an opaque label scoped to its producer that cannot carry `ref`. `key` is only a verification key, optional, and a Profile carries the subject's `key` whichever party signs it; `slug` labels the person's profile page for links and is never compared for identity. An Entity may point with `ref` to a signed, updatable Profile of that person; `ref` requires a UUID `id`. `Entity.ProfileRef()` returns the URI only when both are present (the channels extension still validates against the v1.1.0 Entity, which does not check `ref`). After fetching it, `profile.Accept` applies the acceptance rules of profile.md §4.2: schema, at least one verifying signature (`ed25519` `did:key`, `eip191` `did:pkh:eip155`), the profile's `entity.id` equal to the entry's `id` (`profile.NormalizeID`), and a signer that counts — the entry's `key` when it has one, or a publisher in `Options.TrustedPublishers` (the latter still counts when the entry declares a key; an entry with no `key` accepts only trusted publishers). An entry with a `key` and no `id` is still matched by key (a legacy rule, to be dropped):

```go
if uri, ok := entry.ProfileRef(); ok {
    raw := fetch(uri) // the SDK does no I/O
    acc, err := profile.Accept(raw, entry, profile.Options{TrustedPublishers: trusted})
    if err == nil {
        // acc.Profile.Entity replaces the entry's descriptive members (§4.5);
        // acc.Trust is profile.TrustSubject or profile.TrustPublisher.
    } // errors.Is(err, profile.ErrNotAccepted): show the inline entry.
}
```

Sign a profile with `sign.SignMulti` over the unsigned document, as for a playlist, with a `profile.Role*` role.

### Errors

- `errors.Is(err, dp1.ErrValidation)` — JSON Schema validation failed (after mapping, playlist failures still wrap `ErrValidation`).
- `errors.As` into `*dp1.CodedError` — stable `ErrorCode` for UI/telemetry (e.g. `dp1.CodePlaylistInvalid`; `dp1.CodeSigInvalid` is used by the `sign` package). Validation failures use codes such as `CodePlaylistInvalid`, `CodePlaylistGroupInvalid`, `CodeRefManifestInvalid`, `CodeChannelInvalid`, `CodeProfileInvalid`.

```go
var coded *dp1.CodedError
if errors.As(err, &coded) {
    _ = coded.Code
}
```

### `dpVersion` (DP-1 §12)

```go
v, err := dp1.ParseDPVersion(p.DPVersion)
if err != nil { /* ... */ }
_ = dp1.WarnMajorMismatch(v, 1) // optional: warn if document major ≠ player major
```

### Contract network (DP-1 §6, v1.2.0)

`provenance.contract.chain` is a family (`evm`, `tezos`, …) and names no network. The network is `chainId`, a CAIP-2 id such as `eip155:8453`. A contract without one has an **unspecified** network; it is never Ethereum mainnet.

```go
c := item.Provenance.Contract

if chainID, ok := c.Network(); ok {
    // the document names the network
} else {
    // unspecified: do not assume eip155:1. A legacy lookup there is allowed,
    // but its result is unverified and must not be stored as the item's network.
}

key, ok := c.TokenKey() // "<chainId>:<address>:<tokenId>"; false without all three

// Producer rule: dpVersion >= 1.2.0 requires chainId on every evm onChain /
// seriesRegistry contract. The schema cannot check it, so call this before signing.
findings, err := playlist.CheckChainIDs(&p)
```

`playlist.ParseChainID` splits a CAIP-2 id into namespace and reference. The schema checks that `chainId` agrees with `chain` (`eip155:*` with `evm`, `tezos:*` with `tezos`, none with `bitmark`).

### Signing (`github.com/display-protocol/dp1-go/sign`)

The `sign` package implements DP-1 §7.1 signing: strip signature fields → JCS (RFC 8785) → append LF → SHA-256. All algorithms sign the same 32-byte digest. Supports Ed25519 (`did:key`) and Ethereum EIP-191 (`did:pkh`).

#### Common

- `sign.PayloadHashString` / `sign.VerifyPayloadHash` — compute or verify `sha256:<hex>` for `payload_hash` field.

#### Verifying a whole document's `signatures[]`

Both calls below canonicalize the document **once**, whatever the entry count — each further entry
adds only its own signature check. Verify through them rather than looping over
`sign.VerifyMultiSignature` yourself: that pays a full JCS canonicalization per entry, which on a
multi-megabyte playlist is the dominant cost.

- `sign.VerifyMultiSignaturesJSON(raw) (ok bool, failed []playlist.Signature, err error)` — the
  verdict plus the entries that failed, in document order. Wrappers for known document types:
  `sign.VerifyPlaylistSignatures`, `sign.VerifyPlaylistGroupSignatures`,
  `sign.VerifyChannelSignatures`.
- `sign.VerifyMultiSignaturesJSONDetailed(raw) ([]sign.SignatureResult, error)` — the same single
  pass, reporting every entry's own error. Use it when you need to say *which* entry failed and
  *why*; do not re-run `sign.VerifyMultiSignature` over the `failed` slice to recover errors.

```go
results, err := sign.VerifyMultiSignaturesJSONDetailed(raw)
if errors.Is(err, sign.ErrNoSignatures) { /* unsigned document */ }
if err != nil { /* not a decodable signed document */ }
for _, r := range results {
    switch {
    case r.OK():
        // r.Signature.Kid attested this document
    case errors.Is(r.Err, sign.ErrPayloadHashMismatch): // or dp1.ErrPayloadHashMismatch
        // entry r.Index was signed over different content
    case errors.Is(r.Err, sign.ErrUnsupportedAlg):
        // entry r.Index uses an algorithm this build does not implement
    case errors.Is(r.Err, sign.ErrSigInvalid):
        // entry r.Index did not verify (bad signature, bad base64, bad key length)
    }
}
```

#### Signature timestamps (`ts`)

DP-1 §7.1.1 (Signature Verification, step 5): players SHOULD verify that `ts` is not future-dated
beyond ~5 minutes of clock skew. The calls above do not look at `ts`; these do:

- `sign.VerifyMultiSignaturesJSONAt(raw, now) ([]sign.SignatureResult, error)` — the Detailed call
  plus the `ts` check on every entry whose signature verified. Such an entry's `Err` is
  `sign.ErrTsInFuture` (more than `sign.MaxTsFutureSkew` ahead of `now`) or `sign.ErrTsInvalid`.
- `sign.CheckTs(ts, now) error` — the check on one value.

`ts` is not covered by the signature and the spec sets no maximum age, so this is a sanity check,
not proof of when a signature was made.

#### Legacy `signature` (v1.0.x, deprecated)

A legacy signature names no key (§7.1.2), so it is verified against keys the caller trusts — from
its trust store, the feed's JWKS, or a capsule root; the SDK does not fetch them.

```go
signer, err := sign.VerifyLegacySignatureJSON(raw, trusted) // trusted []ed25519.PublicKey
switch {
case err == nil:                                  // signer is the trusted key that signed raw
case errors.Is(err, sign.ErrNoLegacySignature):   // no "signature" member to verify
case errors.Is(err, sign.ErrNoTrustedKeys):       // empty trust set: caller configuration
case errors.Is(err, sign.ErrSigInvalid):          // malformed, or no trusted key verifies it
}
```

#### Not verified by this SDK

`ecdsa-secp256k1` and `ecdsa-p256` are named by §7.1.1 and the schema, but the spec defines neither
their signature encoding nor their `kid` form. No verifier is registered for them: an entry using
one fails with `sign.ErrUnsupportedAlg`. `sign.RegisterVerifier` accepts a caller's own.

#### Ed25519 (algorithm: `ed25519`)

- `sign.SignMultiEd25519(raw, priv, role, ts)` — create v1.1+ signature with `did:key` kid.
- `sign.VerifyMultiSignature(raw, sig)` — verify any supported algorithm (ed25519, eip191).
- `sign.Ed25519DIDKey` / `sign.Ed25519PublicKeyFromDIDKey` — encode/decode W3C `did:key` for Ed25519 public keys.
- Legacy v1.0.x: `sign.SignLegacyEd25519` / `sign.VerifyLegacyEd25519` — single `signature: ed25519:<hex>` field, one key. Against a trust set: `sign.VerifyLegacySignatureJSON` (above).

#### Ethereum EIP-191 (algorithm: `eip191`)

- `sign.SignMultiEIP191(raw, priv, chainID, role, ts)` — create signature using Ethereum personal_sign (EIP-191 version 0x45) with `did:pkh` kid.
- `sign.VerifyMultiSignature(raw, sig)` — verify (same function as Ed25519, dispatches by `sig.Alg`).
- `sign.EthereumAddressToDIDPKH(addr, chainID)` / `sign.EthereumAddressFromDIDPKH(kid)` — encode/decode `did:pkh:eip155:{chainID}:{address}` (CAIP-10).
- Works with all EVM chains: Ethereum (1), Polygon (137), Arbitrum (42161), Base (8453), etc.

**Example: Sign with Ethereum**

```go
import (
    "github.com/ethereum/go-ethereum/crypto"
    "github.com/display-protocol/dp1-go/sign"
    "github.com/display-protocol/dp1-go/playlist"
)

priv, _ := crypto.GenerateKey()  // or crypto.HexToECDSA(hexKey)
raw, _ := json.Marshal(playlist)

// Sign for Ethereum mainnet (chainID=1)
sig, err := sign.SignMultiEIP191(raw, priv, 1, playlist.RoleCurator, "2026-04-13T10:00:00Z")
// sig.Alg = "eip191"
// sig.Kid = "did:pkh:eip155:1:0xB9C5714089478a327F09197987f16f9E5d936E8a"

// Verify
err = sign.VerifyMultiSignature(raw, sig)
```

#### Multi-signature verification

- `sign.VerifyMultiSignaturesJSON(raw)` — decode `signatures[]` array and verify all entries; returns `(ok, failed, err)`.
- `sign.VerifyPlaylistSignatures` / `sign.VerifyPlaylistGroupSignatures` / `sign.VerifyChannelSignatures` — equivalent wrappers for clarity.
- Documents can mix Ed25519 and Ethereum signatures; each is verified independently.

**Replay protections:** Cross-document replay prevented by `payload_hash`. Cross-chain replay is not prevented; `ts` is checked only by `sign.VerifyMultiSignaturesJSONAt` / `sign.CheckTs`, and only against the future (see package docs).

### Display merge (`github.com/display-protocol/dp1-go/merge`)

Resolution order: defaults → item `inlineManifest` controls → ref manifest controls → item `override` → item-local display fields.

```go
import "github.com/display-protocol/dp1-go/merge"

prefs, err := merge.DisplayForItem(def, refManifest, item)
```

`item.InlineManifest` is applied automatically, so pass `nil` for `refManifest` when no manifest was fetched. `merge.ManifestForItem(refManifest, item)` returns the manifest a player should read for non-display fields (metadata, i18n): a fetched `ref` wins, the inline copy is the offline/degraded fallback. `merge.DurationForItem(defaults, item)` and `merge.LicenseForItem(defaults, item)` resolve the two other inherited fields: duration resolves item, then `override.duration`, then `defaults`; license resolves item, then `defaults` (it has no override step). Interaction settings merge per key, so a higher layer can switch a mouse flag or the keyboard list off (`MousePrefs` fields are `*bool`: nil means "not stated"). `ManifestForItem` and `DisplayForItem` return an error if the item's inline manifest cannot be decoded — the normal case for playlists parsed on the core-only path, where nothing has checked the field. `DisplayForItem` returns it only when `refManifest` is nil: with an authoritative manifest in hand the inline fallback goes unread, so a malformed one does not block rendering.

### Extension types (optional)

The draft content-rating extension uses `playlist.PlaylistItem.ContentRating` (`*contentrating.Rating`) and `ContentReasons` (`*[]string`). Nil rating means absent/unrated; the reasons pointer preserves absent versus a present empty array through decode/marshal. Use `ParseAndValidatePlaylistWithContentRatingExtension` for core playlists or `ParseAndValidatePlaylistWithPlaylistsAndContentRatingExtensions` when the playlists extension is also present; these reject present `null`, non-string ratings, and malformed reasons. **The rating vocabulary is open** ([spec §3.3](https://github.com/display-protocol/dp1/pull/52)): any string is a valid rating, `v0.1.0` defines only `general` and `mature`, and a value the consumer does not recognize means unrated — nothing is assumed from an unknown label, so only `mature` hides anything. Call `Rating.Known()` to branch on the values this SDK version defines; an unknown rating is a valid document, not an error, and it decodes and re-encodes unchanged. The parsers that do *not* implement the extension (`ParseAndValidatePlaylist`, `ParseAndValidatePlaylistWithPlaylistsExtension`) tolerate a rating they cannot type rather than failing the decode, leaving the field nil — core DP-1 permits item properties it does not describe, so a core-only consumer must still be able to read the playlist. Dynamic-query item resolution uses the combined item validator. Valid policy exclusions may use `dp1.CodeContentBlocked`; malformed metadata remains `dp1.CodePlaylistInvalid`.

Shared and extension-specific structs live under `extension/` (for example `extension/playlists` for the playlists overlay—`DynamicQuery`, experimental `Note` on `playlist.Playlist` and `playlist.PlaylistItem`; `extension/identity` for `Entity`; `extension/channels` for the channel document type). Item-level `displayAt` is a `*string` on `playlist.PlaylistItem` (validated with the playlists-extension overlay). Item-level `inlineManifest` is a `json.RawMessage` on `playlist.PlaylistItem` (playlists extension §3.6): a complete ref manifest carried inside the playlist instead of behind `ref`, validated by the unmodified ref-manifest schema and already covered by the playlist signature (no `refHash` counterpart). Raw, like `override`, so the core-only parser stays tolerant of a document it does not implement and the signed bytes survive a round trip verbatim — decode with `item.ParseInlineManifest()`, or pass `item.InlineManifest` to `dp1.ParseAndValidateRefManifest` for decode plus schema validation. Item-level `renditions` (§3.9) is raw JSON for the same reasons; `item.ParseRenditions()` decodes it into `[]playlist.Rendition` (`uri`, `mediaType`). `source` stays the default. Prefer `ParseAndValidate*` at the root package for full schema validation.

`refmanifest.Thumbnail.W` / `.H` are `*int`: the ref-manifest schema requires only `uri`, so dimensions may be absent and consumers must handle `nil`.

## Breaking changes

This module is `v0.x`; minor versions may break source compatibility. v0.6.0 changes `refmanifest.Thumbnail.W`/`.H` from `int` to `*int` so that an absent dimension is distinguishable from a zero one. [CHANGELOG.md](CHANGELOG.md) has the rationale and before/after.

Scheduling helpers for the playlists extension live in `displayat` (`Parse`, `ComputeActiveSet`, `NextDisplayAt`): resolve `displayAt` wire forms and compute eligible items when any item has `displayAt`. Per §3.5.6, the same rules apply whether items came from static `items` or `dynamicQuery`.

## Schemas

The embedded schemas are byte copies of the spec repo at the commit pinned in `internal/schema/dp1-commit.txt`; `scripts/check-schema-sync.sh <dp1-checkout>` checks them and CI runs it on every schema change.

Normative JSON Schemas are embedded from the spec repo under `internal/schema/` (core v1.2.0 + extensions, including `extensions/playlists/schema.json` with the optional item-level overlay `$defs/PlaylistItemExtension` — `note`, `displayAt`, `inlineManifest`, `renditions` — and `playlist_with_extension.json` / `playlist_item_with_extension.json`, which both reference that single overlay so whole-playlist and single-item validation cannot drift).

`extensions/content-rating/` is a **draft** overlay (`$id` … `/v0.1.0/`), embedded byte-for-byte from the spec repo's `extensions/content-rating/` (merged in [display-protocol/dp1#52](https://github.com/display-protocol/dp1/pull/52)); as a draft extension its shape may still change with a version bump. Its four composed files (`playlist_with_extension.json`, `playlist_item_with_extension.json`, and the `_with_playlists_extension` pair) resolve to the same `$defs/PlaylistItemExtension` — the item files `$ref` it directly, the playlist files reach it through `schema.json`'s `items` array — on the same no-drift rule as playlists.

Core documents are validated against the v1.2.0 schema whatever `dpVersion` they declare; a minor version is additive, so it accepts every v1.1.0 document. The v1.1.0 core schemas stay embedded because the channels extension still references the v1.1.0 Ref Manifest `Entity`.

## Testing

```bash
go test ./... -race -count=1
bash scripts/check-coverage.sh 80   # merged module coverage threshold (CI)
```

CI uploads the merged profile to [Codecov](https://codecov.io/gh/display-protocol/dp1-go) after the threshold check. If uploads require authentication, add a `CODECOV_TOKEN` repository secret from [codecov.io](https://codecov.io).

## License

See [LICENSE](LICENSE).
