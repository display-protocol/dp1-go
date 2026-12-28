# Changelog

Notable changes to the dp1-go SDK. The module is `v0.x`, so minor versions may break source
compatibility; every break is listed here with the migration.

## v0.14.0 — 2026-12-24

Exact DP-1 member names on every typed decode (dp1-go#31), and the signature `ts` check with legacy `signature`
verification against a trust set (dp1-go#30). Schema pin unchanged: `b0ea9c1`.

### Fixed

- **A `dynamicQuery` `itemMap` that swaps or chains names puts every field where the map says.** With
  `{"title":"source","source":"title"}` one of the two was lost, depending on Go's map order. Every source is now
  read from the response element as received.
- **Signing, verification and `jcs.Transform` refuse input that is not I-JSON** (RFC 8785 §3.1), as `dp1-js`
  does: a member name repeated in any object, a byte that is not UTF-8, or an unpaired surrogate escape. Before,
  the last top-level duplicate was the one hashed and a bad byte was signed as received, so a document that
  verified can now fail. `dp1.ParseAndValidate*` and `dynamicQuery` also refuse invalid UTF-8, which they read as
  U+FFFD; duplicate names and lone surrogates still parse.
- **A `dynamicQuery` template the SDK did not recognise is no longer sent to the indexer.** `{{ limit }}`,
  `{{viewer-address}}` and `{{}}` went out as written and `{{{{limit}}}}` as `{{20}}`. Every `{{...}}` is now a
  template (playlists extension §4.4): unless its content is exactly a name that `HydrationParams` holds,
  hydration returns `ErrDynamicQueryHydration` and no request is made.
- **A member whose name differs only in case is no longer read as the DP-1 member.** `encoding/json` folds case, so
  `{"source":"https://a","SOURCE":"file:///x"}` passed the schema on `source`, verified, and handed Go code
  `file:///x`. Such a member is now what the schema says it is, an unknown one: ignored by every
  `dp1.ParseAndValidate*`, by signature-entry decoding and by `json.Unmarshal` into any DP-1 struct, and still part
  of the signed bytes. `json.Unmarshal` straight into `playlist.Playlist` or `playlists.Overlay` still folds their
  top-level members (they have no `UnmarshalJSON`, so that embedding them keeps working): use a
  `dp1.ParseAndValidate*` entrypoint.
- Structs that gained an `UnmarshalJSON` for this (`Channel`, `Group`, `Defaults`, `Signature`, `Note`, `Link` and
  others) promote it when embedded anonymously, which skips the outer struct's own fields: use a named field.

### Also in this release

Signature `ts` check and legacy `signature` against a trust set (DP-1 v1.2.0 §7.1.1 step 5, §7.1.2). Additive.

### Added

- `sign.CheckTs`, `sign.VerifyMultiSignaturesJSONAt`, `sign.MaxTsFutureSkew`, `sign.ErrTsInFuture`, `sign.ErrTsInvalid`:
  the §7.1.1 SHOULD that a signature's `ts` is not more than ~5 minutes in the future. Opt-in: the existing verify
  functions still do not read `ts`.
- `sign.VerifyLegacySignatureJSON`, `sign.ErrNoLegacySignature`, `sign.ErrNoTrustedKeys`: verify a document's
  deprecated top-level `signature` against caller-supplied Ed25519 keys and learn which one signed.
- The four new sentinels are re-exported from the root package.

### Changed

- `sign.VerifyLegacyEd25519` returns an error for a public key that is not 32 bytes; it used to panic.

### Not changed

- `ecdsa-secp256k1` and `ecdsa-p256` still fail with `ErrUnsupportedAlg`: the spec names them without stating a
  signature encoding or `kid` form.

## v0.13.0 — 2026-12-22

Entity `alias` and item `renditions[]` ([display-protocol/dp1#66](https://github.com/display-protocol/dp1/pull/66), merged 2026-12-15, dp1-go#28).
Schema pin: `b0ea9c1`, the dp1#74 merge commit.

### Added

- `identity.Entity.Alias`, the display name; `Name` is the full name. Consumers show `Alias`, else `Name`, else `Key`.
- `playlist.PlaylistItem.Renditions` (raw JSON, kept verbatim), `playlist.Rendition` and `PlaylistItem.ParseRenditions()`.

### Changed

- An `alias` that is not a non-empty string is now refused in ref manifests (inline ones included), playlists-extension
  curators and note authors, and channel curators and publisher.
- A `renditions` member that is not a non-empty array of `{uri, mediaType}` is now refused by the playlists-extension
  parsers and for `dynamicQuery` items; `ParseAndValidatePlaylistByFields` chooses the extension when an item carries it.
  Core-only parsing still accepts and keeps any value.
- Documentation: a Profile carries the subject's `key` whichever party signs it ([display-protocol/dp1#74](https://github.com/display-protocol/dp1/pull/74)).

## v0.12.0 — 2026-12-15

Identity unification ([display-protocol/dp1#72](https://github.com/display-protocol/dp1/pull/72), merged 2026-12-15, dp1-go#25): `id` carries identity and `key` only verifies a signature. **Breaking** for callers of
`profile.Accept` and `Entity.ProfileRef`. Schema pin: `07795cb`, the dp1#72 merge commit.

### Changed

- `identity.Entity.ProfileRef()` requires a UUID `ID` (`identity.IsUUID`) instead of a `Key`.
- `profile.Accept`: condition 3 compares `entry.ID` with the profile's `entity.id` (`profile.NormalizeID`); condition 4
  counts the entry's `Key` when it has one, then `Options.TrustedPublishers`. An entry with no `Key` accepts only trusted
  publishers. Legacy: an entry with a `Key` and no `ID` is still matched by key (`acceptLegacyKeyOnly`, to be dropped); it is reached only by a direct `Accept` call on such an entry, since the
  schema refuses `ref` without `id` and `ProfileRef` does not surface it.
- `profile.ErrEntryWithoutKey` is now `profile.ErrEntryWithoutID`; `ErrSubjectMismatch` means an id mismatch.
- Profile (`profileVersion` stays 0.1.0, the spec changed the draft in place): `entity.id` is required (a UUID) and `entity.key` is optional.
- Ref Manifest `refVersion` 1.5.0: `ref` requires a UUID `id`, not a `key`.

### Added

- `identity.Entity.Slug`, `identity.IsUUID`, `profile.NormalizeID`. `Entity` decodes `id` and `slug` by their exact names; a non-string `slug` (possible only where no v1.2.0 schema checked it, such as channels) is ignored rather than failing the decode.

## v0.11.0 — 2026-12-12

Implements the DP-1 **Profile** ([display-protocol/dp1#68](https://github.com/display-protocol/dp1/pull/68),
merged). Schema pin: `53284db`, the dp1#68 merge commit on dp1 `main`; the embedded schemas are
byte-identical to the pre-squash branch head the pin held before. Additive.

### Added

- `identity.Entity.Ref` (Ref Manifest refVersion 1.4.0) and `Entity.ProfileRef()`, which returns it only beside a `key`.
  The core v1.2.0 Entity schema now refuses a `ref` without `key` or that is not a URI string — in ref manifests and
  in the playlists extension's curators and `note.author`. Channel entities, on the v1.1.0 Entity, carry it unchecked.
- `profile` package: the `Profile` document, `Accept` (profile.md §4.2 conditions plus the §4.4 future-`updated`
  check), `SameDID` (§4.3 comparison), `Trust`, role constants and the `ErrNotAccepted` family.
- `dp1.ParseAndValidateProfile`, `dp1.ProfileSchemaValidate`, `dp1.CodeProfileInvalid`, `dp1.CodeFromProfileValidation`,
  `validate.Profile`; the embedded `core/v1.2.0/profile.json`.

### Changed

- `identity.Entity` decodes `key` and `ref` by their exact JSON names: a case-variant member such as `"Key"`, which no
  Entity schema refuses, no longer overwrites (or supplies) them. Other members decode as before.

## v0.10.0 — 2026-12-09

Implements DP-1 **v1.2.0** ([display-protocol/dp1#70](https://github.com/display-protocol/dp1/pull/70),
[dp1#69](https://github.com/display-protocol/dp1/issues/69)). Schema pin: `ed10033`, the dp1
[v1.2.0](https://github.com/display-protocol/dp1/releases/tag/v1.2.0) release. Minor: new exported fields and helpers, and validation now refuses a malformed `chainId`.

### Added (DP-1 v1.2.0: `chainId`)

- `playlist.ProvenanceContract.ChainID` and `playlist.ProvenanceDep.ChainID`: the CAIP-2 id of
  the network a contract is on (`eip155:8453`, `tezos:NetXdQprcVkpaWU`). `chain` was always a
  family and never named a network. Source compatibility: both structs gain a field, so an
  unkeyed composite literal of either no longer compiles; use field names.
- `ProvenanceContract.Network()` returns the declared network and whether there is one. A
  contract without `chainId` is unspecified and is never reported as Ethereum mainnet.
- `ProvenanceContract.TokenKey()` returns `<chainId>:<address>:<tokenId>`, the identity §6
  defines, and nothing when any part is missing.
- `playlist.CheckChainIDs` reports items that break the producer rule: a document declaring
  `dpVersion` 1.2.0 or later must carry `chainId` on every `evm` contract of type `onChain` or
  `seriesRegistry`. The JSON Schema does not check this, so `ParseAndValidatePlaylist` accepts a
  document this function flags.
- `playlist.ParseChainID`, and the `ChainEVM` / `ChainTezos` / `ChainBitmark` / `ChainOther`
  constants.

### Changed (DP-1 v1.2.0)

- Core playlists, playlist items and ref manifests are validated against the **v1.2.0** schemas.
  Every document valid before is still valid. Newly refused: a `chainId` that is not CAIP-2, one
  with no `chain` beside it, one whose namespace disagrees with `chain`, or any `chainId` under
  `chain: "bitmark"`. No document written
  before v1.2.0 carries the field.
- **Decode and re-encode now keeps `chainId`.** Earlier versions had no field for it, so
  `json.Marshal` of a decoded playlist dropped it and the result no longer matched its
  signatures. Verification itself was never affected, because it reads the raw bytes. A service
  that decodes with an earlier version and rejects unknown members refuses documents carrying
  `chainId`, so such services upgrade before producers start writing it.
- The v1.1.0 core schemas remain embedded next to v1.2.0: the channels extension still
  references the v1.1.0 Ref Manifest `Entity`.
- Provenance is read by exact JSON key all the way down. The schema treats a case variant such
  as `ChainID`, `Contract` or `Provenance` as an unknown property, but encoding/json's
  case-insensitive matching let it replace the validated member (or stand in for a missing one),
  so `Network()` could report a network the document does not name. `ProvenanceBlock`,
  `ProvenanceContract` and `ProvenanceDep` gain an `UnmarshalJSON` method that reads exact keys
  and, like encoding/json, merges into the receiver (absent members keep their value; `null` is
  a no-op). `PlaylistItem` takes `provenance` by exact key, and the `ParseAndValidatePlaylist*`
  entrypoints take the top-level `dpVersion` and `items` by exact key, so an unknown `DPVersion`
  cannot change what `CheckChainIDs` applies. `Playlist` itself still has no `UnmarshalJSON`
  (see `Playlist.Visibility`): pass `CheckChainIDs` a playlist from those entrypoints.

## v0.9.0 — 2026-11-26

### Changed

- **Wire bytes:** `playlist.SeriesID` marshals as a JSON integer when its value is at most
  2^53−1 (core §6), and as a decimal string only above that or when the digits have a leading
  zero. It used to be a string always. Payload hashes and signatures of documents newly built
  from the Go types therefore differ from what earlier versions produced for the same value;
  already signed documents still verify, because verification reads their raw bytes. Do not
  re-marshal a received document and expect its signatures to hold.

- **dynamicQuery:** an invalid response item no longer fails the whole resolution. It is discarded,
  the valid items are returned (playlists extension §4.6.2), and no error comes back for it. It is
  reported to the new `DynamicQueryFetchOptions.OnInvalidItem`, or logged when that is nil.
  Migration: a caller that relied on `ErrDynamicQueryItemInvalid` being returned records it in the
  callback. `DynamicQueryFetchOptions` is no longer comparable with `==`.
  A number too large for float64 (`1e309`) now discards only its own item, and numbers in items
  keep their original spelling instead of being rounded through float64.

### Added

- `ParseAndValidatePlaylistByFields` validates a playlist against the schema its members call for,
  as dp1-js does. The existing parsers are unchanged.

### Fixed

- Schema `integer` members decode from every spelling the schema accepts (`100.0`, `1e3`):
  `identity.Thumbnail.W`/`.H` and `refmanifest.SafetyControls.MaxCPUPct`/`.MaxMemMB` (#7). Field
  types are unchanged; fractions and values outside `int` are still rejected. Both types gain an
  `UnmarshalJSON` method, so a struct that embeds one anonymously would have it promoted.

## v0.8.0 — 2026-11-25

### Breaking

- `playlist.MousePrefs` fields (`Click`, `Scroll`, `Drag`, `Hover`) are `*bool`, not `bool`
  (#6). An explicit `false` is now distinct from an absent key, so an item or manifest can
  switch off an interaction a lower layer enabled. Migration: write `ptr(true)` where you wrote
  `true`, and read with a nil check (nil = not stated).

### Changed

- `merge.DisplayForItem` merges interaction settings per key across every layer, including a
  ref or inline manifest's `interaction` block, which previously replaced the lower layer's
  `mouse` wholesale. An explicit `"keyboard": []` now clears the inherited key list.
- `refmanifest.Artist`, `Biography`, `Link`, `Thumbnail` and the `LinkType*` constants are
  aliases of the `extension/identity` types, so DP-1's one Entity model is one Go type.
  Existing code compiles unchanged.

### Added

- `merge.DurationForItem` and `merge.LicenseForItem`: the `defaults.duration` /
  `defaults.license` inheritance of §3.1. Duration resolves item, then `override.duration`, then
  defaults; license resolves item, then defaults.

## v0.7.3 — 2026-11-09

Adds the playlists extension's `satellites` field ([display-protocol/dp1#62](https://github.com/display-protocol/dp1/pull/62),
[#63](https://github.com/display-protocol/dp1/pull/63), now merged) and fixes two decoding
invariants the new field broke, alongside a signature-verification performance fix:
verifying a document's `signatures[]` now costs **one** JCS canonicalization of the document
however many entries it carries, and a caller can learn from that same pass which entries failed
and why.

`VerifyMultiSignature` computed the DP-1 §7.1 digest twice per entry — once inside
`VerifyPayloadHash`, once for the bytes it hands the algorithm verifier — and
`VerifyMultiSignaturesJSON` repeated both inside its loop, so an N-entry document paid 2N
canonicalizations of the whole document. The digest is JCS of the document with the top-level
`signature` / `signatures` keys stripped, so it does not depend on the entry being verified: the
2N values were byte-identical by construction. On an 8.5 MiB playlist one canonicalization is
~200 ms on a laptop, so 16 entries cost ~6.3 s where ~200 ms was the whole arithmetic — and
considerably worse on a player device, which is why
[feral-file/feral-file#3597](https://github.com/feral-file/feral-file/issues/3597) refuses large
documents before doing any cryptography.

### Added

- `playlist.Playlist.Satellites` and `playlists.Overlay.Satellites` (`[]playlists.Satellite`,
  each with `Playlist string`, `Kind string`, `Title string`, `Note string`) — the playlists
  extension's satellites (§3.8): smaller playlists published around this one (a burn
  record, a memento run, a catalog or launch-party edition) that `satellites[]` names on the
  parent so a consumer renders them as labeled sections of its page instead of peer shows.
  Playlist-only; does not touch items, channels, or `channel.playlists[]` membership.
  [display-protocol/dp1#63](https://github.com/display-protocol/dp1/pull/63) has merged upstream
  and `internal/schema/dp1-commit.txt` is pinned past it, so the vendored
  `extensions/playlists/schema.json` and the pin agree.
- `sign.VerifyMultiSignaturesJSONDetailed(raw) ([]sign.SignatureResult, error)` — verifies every
  entry in a document's `signatures` array and returns each entry's own outcome in array order:
  `SignatureResult{Index int, Signature playlist.Signature, Err error}`, with `OK()` for
  `Err == nil`. Each `Err` is exactly what `VerifyMultiSignature` would return for that entry, so
  it is classifiable with `errors.Is`. Additive: `VerifyMultiSignaturesJSON`'s signature is
  unchanged. Use it instead of re-running `VerifyMultiSignature` over the `failed` slice to
  recover errors — that re-run is one whole-document canonicalization per entry.
- `sign.ErrPayloadHashMismatch` — the sentinel for a `payload_hash` that does not match the
  canonical document digest, previously returnable only as an unwrapped error. Its message is
  byte-identical to before (no `dp1:` prefix) because consumers match it as a substring. Also
  re-exported as `dp1.ErrPayloadHashMismatch`, so a consumer importing only the root package can
  classify it like the other sentinels.

### Fixed

- `satellites[]` broke two decoding invariants the rest of this SDK already holds, caught by
  feralfile-bot before release. Core-only parsing (`ParseAndValidatePlaylist`) now tolerates an
  unvalidated `satellites` member of any shape instead of failing the decode, the same tolerance
  `inlineManifest` and the content-rating members already get — only the
  `*WithPlaylistsExtension` path validates its contents. And every `Satellite` member
  (`playlist`/`kind`/`title`/`note`) is now read by its exact JSON key: the extension schema
  permits properties it does not describe, so a document carrying both `"playlist"` and an
  unrecognized case variant like `"Playlist"` validates, and `encoding/json`'s case-insensitive
  field matching would otherwise let the second silently overwrite or drop the first. `Satellite`
  gets its own `UnmarshalJSON`, decoded from `map[string]json.RawMessage` rather than a typed
  struct, so no wrongly-cased, wrongly-typed property can fail the decode of a document the schema
  accepts. `Playlist` itself still has no `UnmarshalJSON` for this — the exact-key extraction of
  `satellites` lives in `parse.go` instead — because one would be promoted into structs that
  embed `Playlist` (ffos-user does) and take over their decoding, the same reasoning v0.7.2's
  `visibility` known limit gives for ruling out a `Playlist.UnmarshalJSON` there too.

### Changed

- `VerifyMultiSignature` computes the document digest once instead of twice. Its signature, its
  error values and its order of checks (payload_hash before signature) are unchanged.
- `VerifyMultiSignaturesJSON` and the `VerifyPlaylistSignatures` / `VerifyPlaylistGroupSignatures`
  / `VerifyChannelSignatures` wrappers canonicalize once for the whole call rather than twice per
  entry. Their signatures, `ErrNoSignatures` on a missing or empty array, the AND semantics of
  `ok` and `failed` being in document order are unchanged.
- `SignMulti` takes `payload_hash` from the digest it already computed rather than re-deriving the
  hex string.

### Compatibility

No change to what is canonicalized, hashed or signed. DP-1 §7.1 is implemented exactly as before:
strip `signature` / `signatures`, JCS (RFC 8785), append one LF, SHA-256, Ed25519 or EIP-191 over
those 32 bytes. `sign/compat_v072_test.go` pins this with fixtures captured from v0.7.2 — the
`payload_hash` and both algorithms' signature bytes for a fixed document and fixed keys — so a
document signed by v0.7.2 verifies here and one signed here verifies there.

## v0.7.2 — 2026-10-31

Catches the embedded schemas up with the rest of
[display-protocol/dp1#55](https://github.com/display-protocol/dp1/pull/55) and pins them to a spec
commit. The schemas already accepted the six members below, but the structs had no fields for
them: `json.Unmarshal` dropped them, and a strict decoder built on these types (dp1-feed-v2's
request models) refused the document.

### Added

- `playlist.Playlist.Visibility` and `playlists.Overlay.Visibility` (`*string`) — the playlists
  extension's listing request (§3.7): `public` or `unlisted`. Nil means absent, which is public. A
  pointer because the vocabulary is open and every present value other than exactly `public`,
  including `""`, means unlisted.
- `playlists.Note.Title` and `playlists.Note.Author` (an `identity.Entity`; nil means the note is
  the curators' own).
- `refmanifest.Metadata.Medium` (`Type` from a closed enumeration, `Details` as display lines),
  `refmanifest.Controls.Permissions` (`camera`, `microphone`) and
  `refmanifest.DisplayControls.ImageRendering` — refVersion 1.2.0.
- `scripts/check-schema-sync.sh` and the Schema sync workflow: `internal/schema/` must be byte
  copies of display-protocol/dp1 at the commit in `internal/schema/dp1-commit.txt`.
  `playlist-group.json` is the one embedded file the spec no longer has (removed in dp1#41); it
  stays while dp1-feed-v2, dp1-cli and dp1-validator import `playlistgroup`.

### Changed

- `merge.DisplayForItem` applies a manifest's `imageRendering` at the manifest's place in the
  resolution order: above defaults and the inline copy, below override and item-local fields.
- The channels extension schema is registered under its spec `$id`,
  `extensions/channels/v1.1.0/schema.json`; it was embedded under v1.0.0.
- Schema descriptions follow the spec text at the pinned commit.

### Compatibility

Documents that validated before still do, unless they use one of the six members with a value the
new schemas reject — a non-string `visibility`, a note `title` outside 1–200 characters or an
`author` without `name`, an empty, repeated or unknown `permissions` entry, a `medium` with an
unknown `type`, an extra member or an empty `details` line, an `imageRendering` other than `auto`
or `pixelated`. The old schemas did not describe these members, so any value passed.

`Playlist`, `Overlay`, `Note`, `Metadata`, `Controls` and `DisplayControls` gain exported fields,
so unkeyed composite literals of them stop compiling; keyed literals are unaffected.

### Known limits

- On the core-only path (`ParseAndValidatePlaylist`), a `visibility` or note `title`/`author` of
  the wrong JSON type fails the decode, as `openAt`, `summary`, `curators` and `note` already do;
  only `inlineManifest` and the content-rating members are tolerated there.
- `visibility` matches case-insensitively, like every field except the content-rating members.
  A directory deciding what to list should read the member by exact key from the signed bytes.
  An exact-key `Playlist.UnmarshalJSON` is ruled out: it would be promoted into structs that embed
  `Playlist` (ffos-user does) and take over their decoding.

## v0.7.1 — 2026-10-29

### Fixed

- `playlist.SeriesID` no longer lets a negative exponent reach `big.Rat` unbounded. The digit
  bound clamped a negative exponent to zero on the reasoning that it "only shrinks the value" —
  true of the value, false of the work: `big.Rat` holds `m e -k` as a fraction over `10^k`, so
  `SetString` materialized a k-digit denominator before `IsInt` could reject the literal as
  fractional. `{"seriesId": 1e-1000000}` is ten bytes on the wire and allocated roughly 3 MB,
  the same amplification the positive branch already refused, reached through the denominator
  instead of the numerator. The bound now reads the exponent's magnitude and ignores its sign,
  and bounds that magnitude on its own instead of against the mantissa — the denominator is
  the only amplification a negative exponent buys, while the mantissa's digits are already on
  the wire. A negative exponent the mantissa genuinely absorbs still decodes however long the
  mantissa is: `1500e-2` is `15`, and `1` followed by 512 zeros times `10^-512` is `1`. Every
  literal that decoded on v0.7.0 still decodes; the only refusals added are fractional ones
  `IsInt` already rejected, so what changes there is which error comes back, not whether one
  does. Reported against a feed built on v0.7.0.
- `playlist.SeriesID`'s digit bound is now total at the limits of `int`. It range-checked the
  exponent only after arithmetic on it, and Go's signed overflow wraps: `-math.MinInt64` is
  `math.MinInt64` again, and `math.MaxInt64 + len(mantissa)` wraps negative, so either limit
  satisfied the bound and passed the literal through. No amplification was reachable that way —
  `big.Rat.SetString` refuses an exponent that large on its own, for about 1.5 KB — so this was
  a guard correct only by accident of another package's internal limit. The range check now
  runs before the arithmetic. Closing that hole must not cost a zero mantissa its place:
  `0e9223372036854775807` is the integer `0`, `big.Rat` reads it as `0` for under 100 bytes
  without applying the exponent at all, and it decoded on v0.7.0 precisely because the sum
  wrapped. A mantissa with no non-zero digit is therefore accepted ahead of either magnitude
  test, on both signs — there is no expansion to bound.
- The doc comment on that bound claimed no path inside the module reaches it because the
  `ParseAndValidate*` entrypoints validate first. That is false for underflow: `internal/validate`
  decodes to `any` without `UseNumber`, and `encoding/json` errors on an overflowing literal
  (`1e400`) but turns an underflowing one into `float64 0` silently. Schema validation passes such
  a document and the decode that follows reaches the bound, so it guards the primary entrypoint,
  not merely a bare `json.Unmarshal`.

## v0.7.0 — 2026-10-29

Catches the SDK up with the DP-1 spec's Entity consolidation and
[display-protocol/dp1#55](https://github.com/display-protocol/dp1/pull/55), found by publishing a
real exhibition corpus through a feed built on this module. A minor bump, not a patch: one field
is retyped (see Changed).

### Added

- `playlist.Playlist.OpenAt` — when the playlist's own subject became public (an exhibition's
  opening), distinct from `Created`, which is the document's issuance time, and from item-level
  `DisplayAt` scheduling, which gates eligibility. `OpenAt` sets no eligibility, timer, or
  activation (dp1#55).
- `playlist.Playlist.Links` — editorial content about the playlist (articles, events, news), in
  display order. `identity.Link` gains `Title`, `Date`, `Thumbnail`, and `Authors` for that use,
  and its type enumeration gains `profile`, `publication`, `article`, `event`, and `news`.
- `identity.Entity` gains `Role`, `Location`, `Addresses`, `Avatar`, `Biographies`, and `Links`.
  Curators, publishers, and `metadata.artists[]` all name entities, and until now any of them
  carrying one of these was rejected as an unknown field. `Key` is no longer required — the
  spec's Entity requires only `name`, and a wallet-based publisher may hold no DID.
- `refmanifest.Artist` gains `Key`, `Role`, and `Location`; `refmanifest.Link` gains `Title`,
  `Date`, `Thumbnail`, and `Authors`. The ref-manifest schema's `Artist` is now a `$ref` to its
  `Entity`, so without these a manifest carrying them would validate and then lose them on
  decode. The Go struct keeps its own name and is not aliased to `identity.Entity`.
- `playlist.DisplayPrefs.ImageRendering` (`auto` | `pixelated`), resolved by `merge` in the usual
  precedence order. The ref-manifest `DisplayControls` has no counterpart, so a fetched manifest
  cannot set or clear it.

### Changed (breaking)

**`playlist.ProvenanceContract.SeriesID`: `*int` → `*playlist.SeriesID`**

The spec types `provenance.contract.seriesId` as `oneOf [integer, string]` — a decimal string for
ids too large for a JSON number to hold exactly, the same reason `tokenId` is a string. With
`*int`, half the wire format did not decode at all, and a 256-bit id could not be represented.

`SeriesID` is a string type that accepts either wire shape on decode and always re-emits a
string, which satisfies the `oneOf` either way and never risks the float64 precision loss a
round-tripped large integer would.

```go
// before
if c.SeriesID != nil { use(*c.SeriesID) }        // int

// after
if c.SeriesID != nil { use(string(*c.SeriesID)) } // decimal digits
// numeric comparison, when you need one:
n, err := strconv.ParseUint(string(*c.SeriesID), 10, 64)
// constructing
id := playlist.SeriesID("5")
c := playlist.ProvenanceContract{SeriesID: &id}
```

Decode rejects anything the schema's own `oneOf` rejects — a sign, a decimal point, an empty or
non-digit string — rather than accepting it and re-emitting a document this SDK would refuse to
validate. An exponent-form literal is accepted and canonicalized (`5e2` → `"500"`) up to 1024
expanded digits; past that it is refused, because the expansion is unbounded work an untrusted
document would otherwise buy for a handful of bytes.

## v0.6.2 — 2026-09-15

Adds the draft Content Rating Extension, spec text merged in
[display-protocol/dp1#52](https://github.com/display-protocol/dp1/pull/52). Additive: every document
that validated before still does. `PlaylistItem` gains two exported fields (see Source compatibility).

- Add draft content-rating extension types, embedded schemas, and parse helpers. `contentRating`
  is an optional per-item label; absence is unrated. Optional `contentReasons` are nonempty
  open-vocabulary strings.
- **The rating vocabulary is open** ([spec §3.3](https://github.com/display-protocol/dp1/pull/52)):
  any string is a valid rating, `v0.1.0` defines only `general` and `mature`, and a value the
  consumer does not recognize means unrated — nothing is assumed from an unknown label, so only
  `mature` hides anything. `contentrating.Rating` stays a string type with those two constants;
  use the new `Rating.Known()` to branch on the values this SDK version defines, never to decide
  whether a document is valid. `null` and non-string values remain schema-invalid.
- Dynamic-query items now use the combined playlists + content-rating validator, rejecting
  ratings of the wrong JSON type and malformed reasons while preserving unrated and
  unrecognized-rating items.
- Reserve `contentBlocked` for valid items excluded by consumer policy. Invalid metadata remains
  `playlistInvalid`. Existing JCS/signature behavior is unchanged; extension fields are signed.

### Source compatibility

`playlist.PlaylistItem` gains two exported fields (`ContentRating`, `ContentReasons`). No existing
field is removed or retyped, so keyed literals, field access, and JSON round-trips are unaffected.
An **unkeyed** composite literal — `playlist.PlaylistItem{"https://a", …}` — must supply every
field positionally and will fail to compile; migrate it to a keyed literal, which `go vet`'s
`composites` check already recommends for a struct from another package. This matches how v0.6.0
handled adding `InlineManifest` to the same struct (listed under Added, not under the breaking
section, which was reserved for the `Thumbnail.W`/`.H` retype).

### Parser tolerance

`playlist.PlaylistItem` now has an `UnmarshalJSON` that decodes the two content-rating members
leniently. Core DP-1 and the playlists extension both permit item properties they do not
describe, so `ParseAndValidatePlaylist` accepts a document carrying `"contentRating": 1`; with a
plain typed field the decode step that follows schema validation would then fail on a document
the schema had just accepted, locking a consumer that never opted into this draft extension out
of the playlist entirely. A member whose JSON type does not fit is left nil — the same "absent,
therefore unrated" state that consumer saw before the extension existed.

This is not leniency on the paths that implement the extension:
`ParseAndValidatePlaylistWithContentRatingExtension` and its combined sibling validate against
the extension schema *before* decoding, so a rating of the wrong JSON type is rejected there and
never reaches the tolerant decode.

Note this tolerance is only about JSON *type*, never about vocabulary. Every rating string —
including one this SDK version does not define — decodes and re-encodes byte-identically on every
parse path, so relaying a document with an unfamiliar rating leaves the JCS payload and the
signature over it intact. Only a value the spec already calls invalid (`null`, or a non-string)
is dropped on re-encode, and then only by the parsers that never validated the field. Sign and
verify the original bytes, per §7.1, not a re-encode.

Both members are taken by **exact JSON key**. Member names are case-sensitive and the item
schemas permit properties they do not describe, so `{"contentRating":"mature","ContentRating":
"general"}` validates as mature — the capitalized member is merely an unknown property.
`encoding/json`'s case-insensitive key fallback would otherwise match it to the field and report
`general`, admitting mature work as general despite the signed rating. Exact lookup keeps the
decoded value equal to the validated one. This is specific to the two content-rating members,
because they gate whether an item is shown; every other field still matches case-insensitively,
which is `encoding/json`'s behavior throughout this SDK.

Note that `note` and `displayAt` — the typed playlists-extension fields shipped through v0.6.1 —
still have the untolerated behavior on the core-only path; only `inlineManifest` (raw) and now
the content-rating members avoid it. Making those two consistent is a separate change.

## v0.6.1 — 2026-09-14

Aligns the SDK with the artist profile added to the Ref Manifest in
[display-protocol/dp1#51](https://github.com/display-protocol/dp1/pull/51) (refVersion 1.1.0,
core `ref-manifest.md` §4.1). Additive: every document that validated before still does, and no
exported type changes shape.

### Added

- `refmanifest.Artist` gains `Addresses []string`, `Avatar *Thumbnail`, `Biographies []Biography`
  and `Links []Link`, with new `refmanifest.Biography` (`Text`, `Source`, `SourceURL`) and
  `refmanifest.Link` (`Type`, `URL`) and the `LinkTypeWebsite` / `LinkTypeTwitter` /
  `LinkTypeInstagram` / `LinkTypeOther` constants for the schema's `links[].type` enumeration.
- The embedded `core/v1.1.0/ref-manifest.json` is byte-identical to upstream `main`, so
  `ParseAndValidateRefManifest` now enforces the new constraints: each address non-empty, each
  biography with non-empty `text`, each link with a full URL (`format: uri`, so a bare handle such
  as `@REAS` is rejected) and a `type` from the enumeration.

### Deprecated

- `refmanifest.Artist.URL` — the 1.0.0 single profile URL. Still accepted on the wire; write a
  `Links` entry of type `LinkTypeWebsite` instead. Per the spec, a producer that emits both keeps
  them equal and consumers read `Links` first, falling back to `URL` only when `Links` is absent
  or empty. The SDK checks neither rule; it validates shape only.

### Not enforced, by design

`Addresses` is the only field the spec lets a consumer use to recognise one artist across
producers, and it is a signed claim of the producer rather than a fact: a wallet can be shared, so
two records whose address lists intersect are not thereby one artist, and contract addresses
(Tezos `KT1…`, EVM collection contracts) must not be listed. None of that is expressible in JSON
Schema, so the SDK does not check it — the same posture it takes for every other prose rule.

## v0.6.0 — 2026-08-14

Aligns the SDK with two DP-1 spec changes: inline carriage of a Ref Manifest on a playlist item
(Playlist Extension §3.6) and the relaxation of the ref-manifest `Thumbnail` requirements.

### Added

- `playlist.PlaylistItem.InlineManifest` (`json.RawMessage`) — a complete Ref Manifest carried on
  an item instead of behind `ref` (§3.6). Decode it with `PlaylistItem.ParseInlineManifest()`, or
  pass the raw bytes to `dp1.ParseAndValidateRefManifest` for decode plus schema validation.

  Raw JSON rather than a decoded manifest for two reasons. The core schema describes no extension
  field and core DP-1 tolerates unknown ones, so a core-only player must be able to parse a
  playlist carrying an `inlineManifest` it does not implement — a typed field would fail the
  decode step on documents the core schema had just accepted. And the bytes are covered by the
  playlist signature with no `refHash` counterpart, so they must survive a decode/re-encode
  unchanged; re-encoding a decoded manifest drops present-but-empty fields (the artist `"id": ""`
  in the §3.6 example) and changes the JCS payload.
- `merge.ManifestForItem(ref, item)` — the §3.6 precedence for non-display fields: a fetched
  `ref` manifest wins, the inline copy is the offline fallback.

### Changed (breaking)

**`refmanifest.Thumbnail.W` / `.H`: `int` → `*int`**

The ref-manifest schema no longer requires `w`/`h` (core changelog 2026-08-12); producers holding
only a bare thumbnail URL omit them, and consumers must treat them as possibly absent. With `int`,
an absent dimension decoded to `0` — a value the schema forbids (`minimum: 1`) — and re-encoding
emitted `"w":0,"h":0`, producing an invalid document.

```go
// before
if th.W > 0 { use(th.W) }
// after
if th.W != nil { use(*th.W) }

// constructing
w, h := 1200, 900
th := refmanifest.Thumbnail{URI: "…", W: &w, H: &h}
```

### Known gaps

Found while implementing the above, tracked separately so this release stays scoped to the two
spec changes:

- [#6](https://github.com/display-protocol/dp1-go/issues/6) — interaction settings merge by Go
  zero value, so a higher-precedence layer can only switch an interaction on, never off, and a
  manifest's `mouse` block replaces the lower layer's wholesale. Predates inline manifests but is
  easier to reach now that two manifests stack.
- [#7](https://github.com/display-protocol/dp1-go/issues/7) — `merge.DisplayForItem` returns
  pointers into the playlist defaults, and thumbnail dimensions spelled `1e2` or `100.0` validate
  against the schema but fail to decode into `int`.
