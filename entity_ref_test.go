package dp1_test

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"testing"

	dp1 "github.com/display-protocol/dp1-go"
	"github.com/display-protocol/dp1-go/extension/channels"
	"github.com/display-protocol/dp1-go/extension/identity"
	"github.com/display-protocol/dp1-go/playlist"
	"github.com/display-protocol/dp1-go/sign"
)

const profileURI = "https://alice.example.com/profile.json"

func signedPlaylistWithCurator(t *testing.T, curator identity.Entity) []byte {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(nil)
	pl := playlist.Playlist{
		DPVersion: "1.2.0",
		Title:     "Ext",
		Items:     []playlist.PlaylistItem{{Source: "https://a"}},
		Curators:  []identity.Entity{curator},
	}
	body, _ := json.Marshal(pl)
	sig, err := sign.SignMultiEd25519(body, priv, playlist.RoleCurator, "2026-12-10T00:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	pl.Signatures = []playlist.Signature{sig}
	out, _ := json.Marshal(pl)
	return out
}

// Entity.ref (Ref Manifest 1.4.0) reaches playlist curators through the playlists extension's
// $ref to the core v1.2.0 Entity: accepted beside key, refused without it.
func TestPlaylistsExtension_curatorEntityRef(t *testing.T) {
	t.Parallel()
	ok := signedPlaylistWithCurator(t, identity.Entity{Name: "Alice", Key: "did:key:z6MkpTHR8VNsBxYAAWHut2Geadd9jSwuBV8xRoAnwWsdvktH", Ref: profileURI})
	out, err := dp1.ParseAndValidatePlaylistWithPlaylistsExtension(ok)
	if err != nil {
		t.Fatal(err)
	}
	if ref, follow := out.Curators[0].ProfileRef(); !follow || ref != profileURI {
		t.Fatalf("ProfileRef = %q, %v", ref, follow)
	}

	noKey := signedPlaylistWithCurator(t, identity.Entity{Name: "Alice", Ref: profileURI})
	_, err = dp1.ParseAndValidatePlaylistWithPlaylistsExtension(noKey)
	if !errors.Is(err, dp1.ErrValidation) {
		t.Fatalf("ref without key: got %v", err)
	}
}

// The channels extension still references the frozen v1.1.0 Entity, which does not declare
// ref, so dp1#68 accepts a channel entity's ref unchecked — even without key. ProfileRef is
// what keeps a consumer from following it (profile.md §4.1).
func TestChannelEntityRef_uncheckedButNotFollowedWithoutKey(t *testing.T) {
	t.Parallel()
	_, priv, _ := ed25519.GenerateKey(nil)
	ch := channels.Channel{
		ID:        "385f79b6-a45f-4c1c-8080-e93a192adccc",
		Slug:      "chan",
		Title:     "Ch",
		Version:   "1.0.0",
		Created:   "2025-06-01T12:00:00Z",
		Playlists: []string{"https://feed.example/p.json"},
		Curators:  []identity.Entity{{Name: "Alice", Ref: profileURI}},
	}
	body, _ := json.Marshal(ch)
	sig, _ := sign.SignMultiEd25519(body, priv, playlist.RoleFeed, "2025-06-01T12:00:00Z")
	ch.Signatures = []playlist.Signature{sig}
	signed, _ := json.Marshal(ch)
	out, err := dp1.ParseAndValidateChannel(signed)
	if err != nil {
		t.Fatal(err)
	}
	if out.Curators[0].Ref != profileURI {
		t.Fatalf("ref not decoded: %+v", out.Curators[0])
	}
	if _, follow := out.Curators[0].ProfileRef(); follow {
		t.Fatal("ProfileRef must refuse a ref without key")
	}
}

// A channel entity's ref is unchecked under the frozen v1.1.0 Entity, so a channel whose
// curator or publisher carries a non-string ref still validates and verifies; it must also
// still decode (as it did before Entity.Ref existed), with the unusable ref dropped.
func TestChannelEntityRef_nonStringIgnored(t *testing.T) {
	t.Parallel()
	for name, ref := range map[string]any{
		"object": map[string]any{"uri": profileURI},
		"number": 42,
		"bool":   true,
		"array":  []any{profileURI},
	} {
		_, priv, _ := ed25519.GenerateKey(nil)
		entity := map[string]any{"name": "Alice", "key": "did:key:z6MkpTHR8VNsBxYAAWHut2Geadd9jSwuBV8xRoAnwWsdvktH", "ref": ref}
		ch := map[string]any{
			"id":        "385f79b6-a45f-4c1c-8080-e93a192adccc",
			"slug":      "chan",
			"title":     "Ch",
			"version":   "1.0.0",
			"created":   "2025-06-01T12:00:00Z",
			"playlists": []string{"https://feed.example/p.json"},
			"curators":  []any{entity},
			"publisher": entity,
		}
		body, _ := json.Marshal(ch)
		sig, err := sign.SignMultiEd25519(body, priv, playlist.RoleFeed, "2025-06-01T12:00:00Z")
		if err != nil {
			t.Fatal(err)
		}
		ch["signatures"] = []playlist.Signature{sig}
		signed, _ := json.Marshal(ch)
		out, err := dp1.ParseAndValidateChannel(signed)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if out.Curators[0].Ref != "" || out.Curators[0].Name != "Alice" || out.Publisher == nil || out.Publisher.Ref != "" {
			t.Fatalf("%s: curator %+v publisher %+v", name, out.Curators[0], out.Publisher)
		}
		if _, follow := out.Curators[0].ProfileRef(); follow {
			t.Fatalf("%s: an unusable ref must not be followed", name)
		}
	}
}

func TestRefManifest_entityRefRequiresKey(t *testing.T) {
	t.Parallel()
	manifest := func(artist string) []byte {
		return []byte(`{"refVersion":"1.4.0","id":"m","created":"2026-12-10T00:00:00Z","locale":"en",` +
			`"metadata":{"title":"T","artists":[` + artist + `]}}`)
	}
	m, err := dp1.ParseAndValidateRefManifest(manifest(`{"name":"A","key":"did:key:zA","ref":"` + profileURI + `"}`))
	if err != nil {
		t.Fatal(err)
	}
	if m.Metadata.Artists[0].Ref != profileURI {
		t.Fatalf("%+v", m.Metadata.Artists[0])
	}
	for name, artist := range map[string]string{
		"without key":                     `{"name":"A","ref":"` + profileURI + `"}`,
		"not a string":                    `{"name":"A","key":"did:key:zA","ref":{"uri":"` + profileURI + `"}}`,
		"not a uri":                       `{"name":"A","key":"did:key:zA","ref":"profile.json"}`,
		"case-variant key does not count": `{"name":"A","Key":"did:key:zA","ref":"` + profileURI + `"}`,
	} {
		if _, err := dp1.ParseAndValidateRefManifest(manifest(artist)); !errors.Is(err, dp1.ErrValidation) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}
