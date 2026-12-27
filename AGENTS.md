# AGENTS.md - dp1-go

Repository contract for coding agents working on `dp1-go`, the Go SDK for [DP-1](https://github.com/display-protocol/dp1) (playlists, deprecated playlist-groups, ref manifests, profiles, registered JSON Schema extensions, RFC 8785 JCS canonicalization, payload hashing, and Ed25519 / EIP-191 signing and verification).

**Non-goals:** Full network player, license server, or UI. Supply parsing, validation, signing primitives, and display-field merge order consistent with the spec.

**Normative source of truth:** Upstream [display-protocol/dp1](https://github.com/display-protocol/dp1). Keep embedded schemas under `internal/schema/`, composed extension bundles, and affected Go types/tests updated in the **same change**.

## Engineering principles

Follow [Canon's engineering principles](https://github.com/feral-file/canon/blob/main/reference/engineering-principles.md) (the 5-step algorithm: question requirements, delete, simplify, shorten the cycle, automate last) and Canon's Error Correction Culture: PRs have no named approver or merge gate; safety comes from checks, harnesses, and fast correction.

## Protocol and API invariants

- **Validation before decode:** Public `ParseAndValidate*` entrypoints validate raw JSON against embedded JSON Schema (draft 2020-12), then `json.Unmarshal` into typed structs. Keep that order so decoded values always reflect schema-valid documents.
- **Stable error semantics:** `ErrValidation` and `ErrSigInvalid` (and related sentinels) are re-exported for `errors.Is` / `errors.As`. `CodedError` + `ErrorCode` map to DP-1 §14 where applicable; reserved §14 codes that this SDK does not emit remain documented in `errors.go` for players — do not repurpose them.
- **Signing and hashing:** DP-1 §7.1 canonicalization strips top-level `signature` / `signatures`, JCS-canonicalizes the remainder, appends a single trailing LF, and SHA-256 hashes it; Ed25519 and EIP-191 sign that **32-byte** digest. Any change is a wire compatibility break — lock behavior with spec-backed tests.
- **Merge precedence:** `merge` resolves `defaults → item inlineManifest controls → ref manifest controls → item override → item-local fields`. `inlineManifest` sits immediately below `ref` per Playlist Extension §3.6 (fetched `ref` is authoritative; inline copy is the offline fallback). Preserve this ordering.
- **Test hooks:** `PlaylistCoreSchemaValidate` and the other `*SchemaValidate` vars in `parse.go` exist only for tests and must not be reassigned concurrently in production. Save the original, stub, and restore with `t.Cleanup`; assert `errors.As` to `*CodedError` and the expected `ErrorCode` on decode-path tests.

## Repo-specific change rules

- **Schemas (`internal/schema/`):** Embedded via `internal/schema/embed.go` as byte copies of `display-protocol/dp1` at the commit in `internal/schema/dp1-commit.txt` (upstream `core/<v>/schemas/X.json` → `core/<v>/X.json`). Never edit embedded schemas in place — fix upstream in `dp1` first, bump the pin, run `scripts/check-schema-sync.sh <dp1-checkout> --write`, and port Go types, merge rules, and tests in the same change. Every schema `$id` must match what `internal/validate` registers; composed playlist + playlists-extension validation uses `extensions/playlists/playlist_with_extension.json`. `go generate` is not used — embedded copies are committed.
- **New document types or extensions:** Add schema → compiler registration in `internal/validate` → `ParseAndValidate*` in root package → typed structs in `playlist`, `playlistgroup`, `refmanifest`, `profile`, or `extension/…` → `ErrorCode` + `CodeFrom*Validation` when needed.
- **Signing boundaries:** Keep signing logic in `sign/` and JCS in `jcs/`; do not duplicate canonicalization in callers.
- **Concurrency:** `jsonschema.Compiler.Compile` is not safe for concurrent use on the same instance; `internal/validate` guards compile with a mutex — preserve it when touching validation.
- **Coverage:** `scripts/check-coverage.sh` merges coverage across packages while excluding embed-only `internal/schema`. Keep total merged coverage at or above the CI threshold (80%).

## Verification

```bash
go test ./... -race -count=1
golangci-lint run   # config is .golangci.yml (CI runs v2.8.x)
bash scripts/check-coverage.sh 80
```
