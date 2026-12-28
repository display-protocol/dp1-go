// Package validate loads embedded JSON Schema (draft 2020-12) documents and validates raw JSON payloads.
package validate

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path/filepath"
	"sync"
	"unicode/utf8"

	jsonschema "github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/display-protocol/dp1-go/internal/ijson"
	"github.com/display-protocol/dp1-go/internal/schema"
)

// Core documents are validated against the latest embedded minor, whatever dpVersion they
// declare: DP-1 §12 holds that a minor never invalidates a document an earlier one accepted,
// so the v1.2.0 schema is a superset of v1.1.0 and one schema serves both. The v1.1.0 copies
// stay embedded because the channels extension still references the v1.1.0 Ref Manifest
// $defs/Entity, and playlist-group exists only at v1.1.0 (see scripts/check-schema-sync.sh).
const (
	playlistSchemaURL                                            = "https://dp1.feralfile.com/schemas/v1.2.0/playlist.json"
	playlistItemSchemaURL                                        = playlistSchemaURL + "#/$defs/PlaylistItem"
	playlistGroupSchemaURL                                       = "https://dp1.feralfile.com/schemas/v1.1.0/playlist-group.json"
	refManifestSchemaURL                                         = "https://dp1.feralfile.com/schemas/v1.2.0/ref-manifest.json"
	profileSchemaURL                                             = "https://dp1.feralfile.com/schemas/v1.2.0/profile.json"
	channelsExtensionSchemaURL                                   = "https://dp1.feralfile.com/extensions/channels/v1.1.0/schema.json"
	playlistsExtensionSchemaURL                                  = "https://dp1.feralfile.com/extensions/playlists/v0.2.0/schema.json"
	playlistWithPlaylistsExtensionSchemaURL                      = "https://dp1.feralfile.com/extensions/playlists/v0.2.0/playlist_with_extension.json"
	playlistItemWithPlaylistsExtensionSchemaURL                  = "https://dp1.feralfile.com/extensions/playlists/v0.2.0/playlist_item_with_extension.json"
	contentRatingExtensionSchemaURL                              = "https://dp1.feralfile.com/extensions/content-rating/v0.1.0/schema.json"
	playlistWithContentRatingExtensionSchemaURL                  = "https://dp1.feralfile.com/extensions/content-rating/v0.1.0/playlist_with_extension.json"
	playlistItemWithContentRatingExtensionSchemaURL              = "https://dp1.feralfile.com/extensions/content-rating/v0.1.0/playlist_item_with_extension.json"
	playlistWithPlaylistsAndContentRatingExtensionsSchemaURL     = "https://dp1.feralfile.com/extensions/content-rating/v0.1.0/playlist_with_playlists_extension.json"
	playlistItemWithPlaylistsAndContentRatingExtensionsSchemaURL = "https://dp1.feralfile.com/extensions/content-rating/v0.1.0/playlist_item_with_playlists_extension.json"
)

var (
	compilerOnce sync.Once
	compiler     *jsonschema.Compiler
	errCompiler  error
	// jsonschema.Compiler.Compile is not safe for concurrent use on the same instance.
	compileMu sync.Mutex
)

func compilerSingleton() (*jsonschema.Compiler, error) {
	compilerOnce.Do(func() {
		c := jsonschema.NewCompiler()
		c.DefaultDraft(jsonschema.Draft2020)
		c.AssertFormat()

		walkErr := fs.WalkDir(schema.FS, ".", func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || filepath.Ext(path) != ".json" {
				return nil
			}
			b, err := schema.FS.ReadFile(path)
			if err != nil {
				return err
			}
			var meta struct {
				ID string `json:"$id"`
			}
			if err := json.Unmarshal(b, &meta); err != nil {
				return fmt.Errorf("schema %q: %w", path, err)
			}
			if meta.ID == "" {
				return fmt.Errorf("schema %q: missing $id", path)
			}
			var doc any
			if err := json.Unmarshal(b, &doc); err != nil {
				return fmt.Errorf("schema %q: %w", path, err)
			}
			if err := c.AddResource(meta.ID, doc); err != nil {
				return fmt.Errorf("schema %q: %w", path, err)
			}
			return nil
		})
		if walkErr != nil {
			errCompiler = walkErr
			return
		}
		compiler = c
	})
	return compiler, errCompiler
}

func validateAgainst(url string, data []byte) error {
	c, err := compilerSingleton()
	if err != nil {
		return err
	}
	// encoding/json reads a bad byte as U+FFFD, so the value validated and decoded would not
	// be the one the document holds. JSON exchanged as bytes is UTF-8 (RFC 8259 §8.1).
	if !utf8.Valid(data) {
		return fmt.Errorf("%w: json: %w", ErrValidation, ijson.ErrInvalidUTF8)
	}
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		return fmt.Errorf("%w: json: %w", ErrValidation, err)
	}
	compileMu.Lock()
	defer compileMu.Unlock()
	sch, err := c.Compile(url)
	if err != nil {
		return fmt.Errorf("compile schema %s: %w", url, err)
	}
	if err := sch.Validate(v); err != nil {
		return fmt.Errorf("%w: %w", ErrValidation, err)
	}
	return nil
}

// Playlist validates a DP-1 playlist JSON document (core schema only).
func Playlist(data []byte) error {
	return validateAgainst(playlistSchemaURL, data)
}

// PlaylistItem validates raw JSON for a single playlist item against the core
// schema's PlaylistItem definition (v1.2.0). Callers use itemSchema from
// dynamic query responseMapping to select validator version in future minors;
// today all supported dp1/x.y itemSchema values are validated with this definition.
//
// When accepting items under the playlists extension (including dynamicQuery), use
// [PlaylistItemWithPlaylistsExtension] instead.
func PlaylistItem(data []byte) error {
	return validateAgainst(playlistItemSchemaURL, data)
}

// PlaylistItemWithPlaylistsExtension validates a single playlist item against core
// PlaylistItem composed with the playlists-extension item overlay (optional note,
// displayAt, and inlineManifest). This is the item validator used by dynamicQuery
// acceptance.
//
// Both composed schemas ($defs/PlaylistItemExtension in the extension fragment) share one
// definition of that overlay, so single-item and whole-playlist validation cannot drift —
// a malformed inlineManifest is rejected on either path (playlists extension §4.5.1).
func PlaylistItemWithPlaylistsExtension(data []byte) error {
	return validateAgainst(playlistItemWithPlaylistsExtensionSchemaURL, data)
}

// PlaylistWithPlaylistsExtension validates a playlist JSON document against the composed
// playlists extension schema (bundled core + extension fragment; see playlist_with_extension.json).
func PlaylistWithPlaylistsExtension(data []byte) error {
	return validateAgainst(playlistWithPlaylistsExtensionSchemaURL, data)
}

func ContentRatingExtensionFragment(data []byte) error {
	return validateAgainst(contentRatingExtensionSchemaURL, data)
}

func PlaylistWithContentRatingExtension(data []byte) error {
	return validateAgainst(playlistWithContentRatingExtensionSchemaURL, data)
}

func PlaylistItemWithContentRatingExtension(data []byte) error {
	return validateAgainst(playlistItemWithContentRatingExtensionSchemaURL, data)
}

func PlaylistWithPlaylistsAndContentRatingExtensions(data []byte) error {
	return validateAgainst(playlistWithPlaylistsAndContentRatingExtensionsSchemaURL, data)
}

func PlaylistItemWithPlaylistsAndContentRatingExtensions(data []byte) error {
	return validateAgainst(playlistItemWithPlaylistsAndContentRatingExtensionsSchemaURL, data)
}

// PlaylistGroup validates a DP-1 playlist-group (exhibition) document.
func PlaylistGroup(data []byte) error {
	return validateAgainst(playlistGroupSchemaURL, data)
}

// RefManifest validates a ref manifest JSON document.
func RefManifest(data []byte) error {
	return validateAgainst(refManifestSchemaURL, data)
}

// Profile validates a DP-1 Profile document (core v1.2.0 profile.json, profileVersion 0.1.0).
// The schema covers shape only; the acceptance rules of profile.md §4.2 beyond condition 1
// live in package profile.
func Profile(data []byte) error {
	return validateAgainst(profileSchemaURL, data)
}

// ChannelsExtension validates a channel extension document.
func ChannelsExtension(data []byte) error {
	return validateAgainst(channelsExtensionSchemaURL, data)
}

// PlaylistsExtensionFragment validates a JSON value against the playlists extension schema alone.
// Useful for partial documents; most callers should use PlaylistWithPlaylistsExtension on the full playlist.
func PlaylistsExtensionFragment(data []byte) error {
	return validateAgainst(playlistsExtensionSchemaURL, data)
}
