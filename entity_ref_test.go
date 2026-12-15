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

const (
	profileURI = "https://alice.example.com/profile.json"
	aliceID    = "3b1f0a52-6f0e-4a56-9d3c-0d3d6d3a1c11"
)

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
// $ref to the core v1.2.0 Entity: accepted beside a UUID id (key optional), refused without it.
func TestPlaylistsExtension_curatorEntityRef(t *testing.T) {
	t.Parallel()
	ok := signedPlaylistWithCurator(t, identity.Entity{Name: "Alice", ID: aliceID, Ref: profileURI})
	out, err := dp1.ParseAndValidatePlaylistWithPlaylistsExtension(ok)
	if err != nil {
		t.Fatal(err)
	}
	if ref, follow := out.Curators[0].ProfileRef(); !follow || ref != profileURI {
		t.Fatalf("ProfileRef = %q, %v", ref, follow)
	}

	for name, e := range map[string]identity.Entity{
		"no id":      {Name: "Alice", Key: "did:key:z6MkpTHR8VNsBxYAAWHut2Geadd9jSwuBV8xRoAnwWsdvktH", Ref: profileURI},
		"opaque id":  {Name: "Alice", ID: "alice", Ref: profileURI},
		"upper-case": {Name: "Alice", ID: "3B1F0A52-6F0E-4A56-9D3C-0D3D6D3A1C11", Ref: profileURI},
		"urn form":   {Name: "Alice", ID: "urn:uuid:" + aliceID, Ref: profileURI},
		"bad slug":   {Name: "Alice", ID: aliceID, Slug: "Alice_Example"},
	} {
		_, err = dp1.ParseAndValidatePlaylistWithPlaylistsExtension(signedPlaylistWithCurator(t, e))
		if !errors.Is(err, dp1.ErrValidation) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

// The channels extension still references the frozen v1.1.0 Entity, which does not declare
// ref, so dp1#68 accepts a channel entity's ref unchecked — even without id. ProfileRef is
// what keeps a consumer from following it (profile.md §4.1).
func TestChannelEntityRef_uncheckedButNotFollowedWithoutID(t *testing.T) {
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
		t.Fatal("ProfileRef must refuse a ref without a UUID id")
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
		entity := map[string]any{"name": "Alice", "id": aliceID, "ref": ref}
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

func TestRefManifest_entityRefRequiresID(t *testing.T) {
	t.Parallel()
	manifest := func(artist string) []byte {
		return []byte(`{"refVersion":"1.5.0","id":"m","created":"2026-12-10T00:00:00Z","locale":"en",` +
			`"metadata":{"title":"T","artists":[` + artist + `]}}`)
	}
	for name, artist := range map[string]string{
		"id only":       `{"name":"A","id":"` + aliceID + `","ref":"` + profileURI + `"}`,
		"id and key":    `{"name":"A","id":"` + aliceID + `","key":"did:key:zA","ref":"` + profileURI + `"}`,
		"with slug":     `{"name":"A","id":"` + aliceID + `","slug":"a-b-2","ref":"` + profileURI + `"}`,
		"opaque no ref": `{"name":"A","id":"lia","key":"did:key:zA"}`,
	} {
		m, err := dp1.ParseAndValidateRefManifest(manifest(artist))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if _, ok := m.Metadata.Artists[0].ProfileRef(); ok != (m.Metadata.Artists[0].Ref != "") {
			t.Errorf("%s: %+v", name, m.Metadata.Artists[0])
		}
	}
	for name, artist := range map[string]string{
		"without id":                     `{"name":"A","key":"did:key:zA","ref":"` + profileURI + `"}`,
		"opaque id":                      `{"name":"A","id":"lia","key":"did:key:zA","ref":"` + profileURI + `"}`,
		"not a string":                   `{"name":"A","id":"` + aliceID + `","ref":{"uri":"` + profileURI + `"}}`,
		"not a uri":                      `{"name":"A","id":"` + aliceID + `","ref":"profile.json"}`,
		"case-variant id does not count": `{"name":"A","ID":"` + aliceID + `","ref":"` + profileURI + `"}`,
		"slug is not an id":              `{"name":"A","slug":"alice","ref":"` + profileURI + `"}`,
		"slug with underscore":           `{"name":"A","id":"lia","slug":"a_b"}`,
	} {
		if _, err := dp1.ParseAndValidateRefManifest(manifest(artist)); !errors.Is(err, dp1.ErrValidation) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

// A channel entity's slug is unchecked under the frozen v1.1.0 Entity, like its ref: a
// signed channel carrying a non-string slug validates and verifies, and must still decode
// (the base SDK read it), with the unusable slug dropped.
func TestChannelEntitySlug_nonStringIgnored(t *testing.T) {
	t.Parallel()
	for name, slug := range map[string]any{
		"object": map[string]any{"en": "alice"},
		"number": 42,
		"bool":   true,
		"array":  []any{"alice"},
	} {
		_, priv, _ := ed25519.GenerateKey(nil)
		entity := map[string]any{"name": "Alice", "slug": slug}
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
		if out.Curators[0].Slug != "" || out.Curators[0].Name != "Alice" || out.Publisher == nil || out.Publisher.Slug != "" {
			t.Fatalf("%s: curator %+v publisher %+v", name, out.Curators[0], out.Publisher)
		}
	}
}
