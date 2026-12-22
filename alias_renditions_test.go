package dp1_test

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	dp1 "github.com/display-protocol/dp1-go"
	"github.com/display-protocol/dp1-go/playlist"
	"github.com/display-protocol/dp1-go/sign"
)

// A signed document carrying alias and renditions must still verify after decode and marshal:
// a dropped member changes the JCS payload (DP-1 §7.1). The rendition's "bitrate" is a member
// no Rendition field holds, which the schema permits.
func TestAliasAndRenditions_roundTripKeepsSignature(t *testing.T) {
	t.Parallel()
	const items = `[{"source":"https://example.com/a.mp4","renditions":[` +
		`{"uri":"https://example.com/a.m3u8","mediaType":"application/vnd.apple.mpegurl","bitrate":800},` +
		`{"uri":"https://example.com/a.webm","mediaType":"video/webm; codecs=vp9"}]}]`
	const doc = `{"dpVersion":"1.2.0","title":"T","curators":[{"name":"Full Name","alias":"Nick"}],` +
		`"note":{"text":"n","author":{"name":"Author","alias":"A"}},"items":` + items + `}`
	_, priv, _ := ed25519.GenerateKey(nil)
	sig, err := sign.SignMultiEd25519([]byte(doc), priv, playlist.RoleCurator, "2026-12-22T00:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	sigJSON, _ := json.Marshal([]playlist.Signature{sig})
	signed := []byte(strings.TrimSuffix(doc, "}") + `,"signatures":` + string(sigJSON) + `}`)

	for name, parse := range map[string]func([]byte) (*playlist.Playlist, error){
		"core":      dp1.ParseAndValidatePlaylist,
		"playlists": dp1.ParseAndValidatePlaylistWithPlaylistsExtension,
		"by fields": dp1.ParseAndValidatePlaylistByFields,
	} {
		p, err := parse(signed)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if p.Curators[0].Alias != "Nick" || p.Curators[0].Name != "Full Name" || p.Note.Author.Alias != "A" {
			t.Fatalf("%s: curator %+v author %+v", name, p.Curators[0], p.Note.Author)
		}
		r, err := p.Items[0].ParseRenditions()
		if err != nil || len(r) != 2 || r[0].URI != "https://example.com/a.m3u8" ||
			r[1].MediaType != "video/webm; codecs=vp9" {
			t.Fatalf("%s: renditions %+v %v", name, r, err)
		}
		out, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		if ok, _, err := sign.VerifyPlaylistSignatures(out); !ok {
			t.Fatalf("%s: signature broken by round trip (%v): %s", name, err, out)
		}
	}
}

// The spec's alias example carries the alias inside an inline manifest, and on a channel the
// field is declared by the channel schema itself.
func TestAlias_specExampleAndChannel(t *testing.T) {
	t.Parallel()
	b, err := os.ReadFile("testdata/items/item-with-entity-alias.json")
	if err != nil {
		t.Fatal(err)
	}
	var it playlist.PlaylistItem
	if err := json.Unmarshal(b, &it); err != nil {
		t.Fatal(err)
	}
	m, err := dp1.ParseAndValidateRefManifest(it.InlineManifest)
	if err != nil {
		t.Fatal(err)
	}
	if a := m.Metadata.Artists; a[0].Alias != "quill" || a[0].Name != "Maren Ilse Quillfeather" || a[1].Alias != "" {
		t.Fatalf("artists %+v", a)
	}
	out, _ := json.Marshal(m)
	if !strings.Contains(string(out), `"alias":"quill"`) {
		t.Fatalf("alias dropped: %s", out)
	}

	channel := func(alias string) []byte {
		return []byte(`{"id":"385f79b6-a45f-4c1c-8080-e93a192adccc","slug":"chan","title":"Ch","version":"1.0.0",` +
			`"created":"2025-06-01T12:00:00Z","playlists":["https://feed.example/p.json"],` +
			`"publisher":{"name":"Full","alias":` + alias + `},"signatures":[{"alg":"ed25519",` +
			`"kid":"did:key:z6MkpTHR8VNsBxYAAWHut2Geadd9jSwuBV8xRoAnwWsdvktH","ts":"2025-06-01T12:00:00Z",` +
			`"payload_hash":"sha256:` + strings.Repeat("0", 64) + `","role":"feed","sig":"AA"}]}`)
	}
	ch, err := dp1.ParseAndValidateChannel(channel(`"Nick"`))
	if err != nil {
		t.Fatal(err)
	}
	if ch.Publisher.Alias != "Nick" {
		t.Fatalf("publisher %+v", ch.Publisher)
	}
	for _, bad := range []string{`""`, `5`} {
		if _, err := dp1.ParseAndValidateChannel(channel(bad)); !errors.Is(err, dp1.ErrValidation) {
			t.Errorf("channel alias %s: got %v", bad, err)
		}
	}
}

// Core DP-1 describes neither member, so the core parser accepts any value: renditions is
// kept as received and a non-string alias decodes as absent. Every parser that knows the
// playlists extension refuses the same documents.
func TestAliasAndRenditions_coreTolerantExtensionStrict(t *testing.T) {
	t.Parallel()
	doc := func(curator, renditions string) []byte {
		return []byte(`{"dpVersion":"1.2.0","title":"T","curators":[` + curator + `],` +
			`"items":[{"source":"https://example.com/a.mp4","renditions":` + renditions + `}],` +
			`"signature":"ed25519:` + strings.Repeat("0", 128) + `"}`)
	}
	const good = `[{"uri":"https://example.com/a.m3u8","mediaType":"video/mp4"}]`
	for name, c := range map[string]struct{ curator, renditions string }{
		"renditions number": {`{"name":"A"}`, `5`},
		"renditions empty":  {`{"name":"A"}`, `[]`},
		"renditions null":   {`{"name":"A"}`, `null`},
		"alias empty":       {`{"name":"A","alias":""}`, good},
		"alias number":      {`{"name":"A","alias":5}`, good},
	} {
		raw := doc(c.curator, c.renditions)
		p, err := dp1.ParseAndValidatePlaylist(raw)
		if err != nil {
			t.Errorf("%s: core: %v", name, err)
			continue
		}
		if string(p.Items[0].Renditions) != c.renditions || p.Curators[0].Alias != "" {
			t.Errorf("%s: renditions %s curator %+v", name, p.Items[0].Renditions, p.Curators[0])
		}
		for _, parse := range []func([]byte) (*playlist.Playlist, error){
			dp1.ParseAndValidatePlaylistWithPlaylistsExtension,
			dp1.ParseAndValidatePlaylistByFields,
		} {
			if _, err := parse(raw); !errors.Is(err, dp1.ErrValidation) {
				t.Errorf("%s: extension: got %v", name, err)
			}
		}
	}

	// renditions alone must make the by-fields parser choose the extension.
	raw := []byte(`{"dpVersion":"1.2.0","title":"T","items":[{"source":"https://a","renditions":5}],` +
		`"signature":"ed25519:` + strings.Repeat("0", 128) + `"}`)
	if _, err := dp1.ParseAndValidatePlaylistByFields(raw); !errors.Is(err, dp1.ErrValidation) {
		t.Errorf("by fields: got %v", err)
	}
}

// The schemas permit unknown members, so a case variant validates and must not stand in for
// the checked one.
func TestAliasAndRenditions_exactKeys(t *testing.T) {
	t.Parallel()
	var it playlist.PlaylistItem
	if err := json.Unmarshal([]byte(`{"source":"https://a",`+
		`"renditions":[{"uri":"https://good","URI":"https://bad","mediaType":"video/mp4","MediaType":"x/y"}],`+
		`"Renditions":5}`), &it); err != nil {
		t.Fatal(err)
	}
	r, err := it.ParseRenditions()
	if err != nil || len(r) != 1 || r[0].URI != "https://good" || r[0].MediaType != "video/mp4" {
		t.Fatalf("%+v %v", r, err)
	}
	m, err := dp1.ParseAndValidateRefManifest([]byte(`{"refVersion":"1.5.0","id":"m","created":"2026-12-10T00:00:00Z",` +
		`"locale":"en","metadata":{"title":"T","artists":[{"name":"A","alias":"good","Alias":"bad"}]}}`))
	if err != nil || m.Metadata.Artists[0].Alias != "good" {
		t.Fatalf("%+v %v", m, err)
	}
}

func TestParseRenditions_absentAndMisshapen(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"", "null"} {
		r, err := playlist.PlaylistItem{Renditions: json.RawMessage(raw)}.ParseRenditions()
		if r != nil || err != nil {
			t.Errorf("%q: %v %v", raw, r, err)
		}
	}
	for _, raw := range []string{`5`, `[5]`, `[{"uri":5}]`} {
		if _, err := (playlist.PlaylistItem{Renditions: json.RawMessage(raw)}).ParseRenditions(); err == nil {
			t.Errorf("%s: want error", raw)
		}
	}
}
