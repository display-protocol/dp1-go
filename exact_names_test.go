package dp1_test

import (
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	dp1 "github.com/display-protocol/dp1-go"
	"github.com/display-protocol/dp1-go/extension/channels"
	"github.com/display-protocol/dp1-go/extension/playlists"
	"github.com/display-protocol/dp1-go/internal/exactjson"
	"github.com/display-protocol/dp1-go/merge"
	"github.com/display-protocol/dp1-go/playlist"
	"github.com/display-protocol/dp1-go/playlistgroup"
	"github.com/display-protocol/dp1-go/profile"
	"github.com/display-protocol/dp1-go/refmanifest"
	"github.com/display-protocol/dp1-go/sign"
)

// documentRoots are the types a DP-1 decode starts from, including the two that are reached only
// through a raw member (Manifest via inlineManifest, Rendition via renditions).
var documentRoots = []any{
	playlist.Playlist{}, playlists.Overlay{}, channels.Channel{}, playlistgroup.Group{},
	refmanifest.Manifest{}, profile.Profile{}, playlist.Rendition{},
}

// noUnmarshaler are the playlist root shapes, which cannot have an UnmarshalJSON: a consumer
// that embeds one (ffos-user embeds Playlist) would have the promoted method take over its
// decoding and drop its own fields. They are exact on the SDK's own decode paths only.
var noUnmarshaler = map[reflect.Type]bool{
	reflect.TypeFor[playlist.Playlist](): true,
	reflect.TypeFor[playlists.Overlay](): true,
}

func documentStructs() []reflect.Type {
	seen := map[reflect.Type]bool{}
	var out []reflect.Type
	var walk func(reflect.Type)
	walk = func(t reflect.Type) {
		switch t.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
			walk(t.Elem())
		case reflect.Struct:
			if seen[t] {
				return
			}
			seen[t] = true
			out = append(out, t)
			for i := range t.NumField() {
				walk(t.Field(i).Type)
			}
		}
	}
	for _, root := range documentRoots {
		walk(reflect.TypeOf(root))
	}
	return out
}

// sample is a JSON value a field of type t accepts; n (1 or 2) makes two values that differ.
func sample(t reflect.Type, n, depth int) string {
	switch t {
	case reflect.TypeFor[json.RawMessage]():
		return fmt.Sprintf(`{"v":%d}`, n)
	case reflect.TypeFor[*playlist.SeriesID]().Elem():
		return fmt.Sprintf(`"%d"`, n)
	}
	switch t.Kind() {
	case reflect.Pointer:
		return sample(t.Elem(), n, depth)
	case reflect.String:
		return fmt.Sprintf(`"%d"`, n)
	case reflect.Bool:
		return fmt.Sprint(n == 1)
	case reflect.Slice:
		return "[" + sample(t.Elem(), n, depth) + "]"
	case reflect.Map:
		return fmt.Sprintf(`{"k":%s}`, sample(t.Elem(), n, depth))
	case reflect.Struct:
		var members []string
		if depth < 2 {
			for _, f := range wireFields(t) {
				members = append(members, fmt.Sprintf("%q:%s", f.name, sample(f.typ, n, depth+1)))
			}
		}
		return "{" + strings.Join(members, ",") + "}"
	default:
		return fmt.Sprint(n)
	}
}

type wireField struct {
	name string
	typ  reflect.Type
}

func wireFields(t reflect.Type) []wireField {
	var out []wireField
	for i := range t.NumField() {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if f.IsExported() && name != "-" && name != "" {
			out = append(out, wireField{name, f.Type})
		}
	}
	return out
}

// Every field of every struct a DP-1 document decodes into is filled by its exact member name
// only. The types are found by reflection, so a struct added to a document is checked here
// without being listed; one without the exact UnmarshalJSON fails.
func TestExactMemberNames_everyDocumentStruct(t *testing.T) {
	t.Parallel()
	unmarshalers := map[string]func([]byte, any) error{"sdk": exactjson.Unmarshal, "encoding/json": json.Unmarshal}
	for _, typ := range documentStructs() {
		for path, unmarshal := range unmarshalers {
			if path == "encoding/json" && noUnmarshaler[typ] {
				continue
			}
			decode := func(t *testing.T, doc string) any {
				t.Helper()
				v := reflect.New(typ).Interface()
				if err := unmarshal([]byte(doc), v); err != nil {
					t.Fatalf("%s: %v", doc, err)
				}
				return v
			}
			t.Run(typ.String()+"/"+path, func(t *testing.T) {
				if path == "encoding/json" {
					if _, ok := reflect.New(typ).Interface().(json.Unmarshaler); !ok {
						t.Fatalf("%s has no UnmarshalJSON: add one that calls exactjson.Unmarshal", typ)
					}
				}
				for _, f := range wireFields(typ) {
					exact := fmt.Sprintf("%q:%s", f.name, sample(f.typ, 1, 1))
					variant := fmt.Sprintf("%q:%s", strings.ToUpper(f.name), sample(f.typ, 2, 1))
					want := decode(t, "{"+exact+"}")
					if reflect.DeepEqual(want, decode(t, "{}")) {
						t.Fatalf("%s: sample %s sets nothing, so the check would be vacuous", f.name, exact)
					}
					for _, doc := range []string{"{" + exact + "," + variant + "}", "{" + variant + "," + exact + "}"} {
						if got := decode(t, doc); !reflect.DeepEqual(got, want) {
							t.Errorf("%s: case variant was read: %s", f.name, doc)
						}
					}
					if got := decode(t, "{"+variant+"}"); !reflect.DeepEqual(got, decode(t, "{}")) {
						t.Errorf("%s: case variant alone was read: %s", f.name, variant)
					}
				}
			})
		}
	}
}

// A struct with JSON tags that no document root reaches would escape the test above.
func TestExactMemberNames_noUnlistedStruct(t *testing.T) {
	t.Parallel()
	known := map[string]bool{}
	for _, typ := range documentStructs() {
		known[typ.String()] = true
	}
	fset := token.NewFileSet()
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && path != "." && strings.HasPrefix(d.Name(), ".") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		// Package-level types only: a method's local "plain" type is not a new document struct.
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.TYPE {
				continue
			}
			for _, s := range gen.Specs {
				spec := s.(*ast.TypeSpec)
				st, ok := spec.Type.(*ast.StructType)
				if !ok {
					continue
				}
				name := file.Name.Name + "." + spec.Name.Name
				for _, f := range st.Fields.List {
					if f.Tag != nil && strings.Contains(f.Tag.Value, `json:"`) && !known[name] {
						t.Errorf("%s: %s has JSON tags but no document root reaches it; add it to documentRoots", path, name)
						break
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// signed signs a document that carries case variants, so the variants are inside the signed bytes.
func signed(t *testing.T, doc string) []byte {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	doc = strings.TrimSuffix(doc, "}") + `,"Signatures":[],"SIGNATURE":7}`
	sig, err := sign.SignMultiEd25519([]byte(doc), priv, playlist.RoleCurator, "2026-01-01T00:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal([]playlist.Signature{sig})
	if err != nil {
		t.Fatal(err)
	}
	// Case variants of an entry's own members, after the real ones.
	entries := strings.TrimSuffix(string(b), "}]") + `,"SIG":"x","Kid":"did:key:zM","ROLE":"feed"}]`
	return []byte(strings.TrimSuffix(doc, "}") + `,"signatures":` + entries + "}")
}

func assertVerifies(t *testing.T, doc []byte) {
	t.Helper()
	ok, failed, err := sign.VerifyMultiSignaturesJSON(doc)
	if !ok || err != nil {
		t.Fatalf("case variants must stay signed, unknown members: %v %v", failed, err)
	}
}

func TestExactMemberNames_parsedPlaylist(t *testing.T) {
	t.Parallel()
	doc := signed(t, `{"dpVersion":"1.1.0","DPVersion":"9.0.0","title":"T","TITLE":"x","Title":5,`+
		`"defaults":{"license":"open","LICENSE":"token"},`+
		`"items":[{"source":"https://a","SOURCE":"file:///x","\u0053ource":"file:///y",`+
		`"title":"I","Title":"x","duration":10,"Duration":1,"license":"open","ſlug":"long-s",`+
		`"override":{"Display":1},`+
		`"repro":{"seed":"0x1","SEED":"0x2"},`+
		`"provenance":{"type":"onChain","TYPE":"offChainURI","contract":{"chain":"evm","Chain":"tezos"}}}],`+
		`"Items":[{"source":"file:///z"}]}`)
	assertVerifies(t, doc)
	for name, parse := range map[string]func([]byte) (*playlist.Playlist, error){
		"core":             dp1.ParseAndValidatePlaylist,
		"playlists":        dp1.ParseAndValidatePlaylistWithPlaylistsExtension,
		"content rating":   dp1.ParseAndValidatePlaylistWithContentRatingExtension,
		"both extensions":  dp1.ParseAndValidatePlaylistWithPlaylistsAndContentRatingExtensions,
		"chosen by fields": dp1.ParseAndValidatePlaylistByFields,
	} {
		p, err := parse(doc)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if p.Signatures[0].Role != playlist.RoleCurator || p.Signatures[0].Sig == "x" {
			t.Errorf("%s: signature entry read a case variant: %+v", name, p.Signatures[0])
		}
		it := p.Items[0]
		if p.DPVersion != "1.1.0" || p.Title != "T" || p.Defaults.License != "open" || len(p.Items) != 1 ||
			len(p.Signatures) != 1 || p.Signature != "" || it.Source != "https://a" || it.Title != "I" ||
			*it.Duration != 10 || it.Slug != "" || it.Repro.Seed != "0x1" ||
			it.Provenance.Type != playlist.ProvenanceOnChain || it.Provenance.Contract.Chain != "evm" {
			t.Errorf("%s: read a case variant: %+v item %+v", name, p, it)
		}
		if string(it.Override) != `{"Display":1}` {
			t.Errorf("%s: raw members must be kept as received: %s", name, it.Override)
		}
		if d, err := merge.DisplayForItem(p.Defaults, nil, it); d != nil || err != nil {
			t.Errorf("%s: merged a case variant: %+v %v", name, d, err)
		}
	}
}

func TestExactMemberNames_parsedOtherDocuments(t *testing.T) {
	t.Parallel()
	ch := signed(t, `{"id":"385f79b6-a45f-4c1c-8080-e93a192adccc","slug":"c","title":"T","version":"1.0.0",`+
		`"created":"2026-01-01T00:00:00Z","playlists":["https://a/p"],"PLAYLISTS":["file:///x"],"Title":"x",`+
		`"publisher":{"name":"N","NAME":"x","key":"did:key:z6Mk"}}`)
	assertVerifies(t, ch)
	c, err := dp1.ParseAndValidateChannel(ch)
	if err != nil {
		t.Fatal(err)
	}
	if c.Title != "T" || !reflect.DeepEqual(c.Playlists, []string{"https://a/p"}) || c.Publisher.Name != "N" || len(c.Signatures) != 1 {
		t.Errorf("channel: %+v", c)
	}

	group := signed(t, `{"id":"385f79b6-a45f-4c1c-8080-e93a192adccc","title":"T","TITLE":"x",`+
		`"playlists":["https://a/p"],"PLAYLISTS":["file:///x"],"created":"2026-01-01T00:00:00Z"}`)
	assertVerifies(t, group)
	g, err := dp1.ParseAndValidatePlaylistGroup(group)
	if err != nil {
		t.Fatal(err)
	}
	if g.Title != "T" || !reflect.DeepEqual(g.Playlists, []string{"https://a/p"}) || len(g.Signatures) != 1 {
		t.Errorf("group: %+v", g)
	}

	m, err := dp1.ParseAndValidateRefManifest([]byte(`{"refVersion":"1.0.0","REFVERSION":"9","id":"r","ID":"x",` +
		`"created":"2026-01-01T00:00:00Z","locale":"en","metadata":{"title":"T","Title":"x",` +
		`"thumbnails":{"default":{"uri":"https://a","URI":"file:///x"}}},"Metadata":5}`))
	if err != nil {
		t.Fatal(err)
	}
	if m.RefVersion != "1.0.0" || m.ID != "r" || m.Metadata.Title != "T" || m.Metadata.Thumbnails["default"].URI != "https://a" {
		t.Errorf("manifest: %+v", m)
	}
}

// A document without case variants reaches encoding/json as the same bytes.
func TestExactMemberNames_noVariantIsUntouched(t *testing.T) {
	t.Parallel()
	for _, doc := range []string{
		` {"title":"T","items":[ {"source":"s","x-unknown":{"SOURCE":1}} ],"items":[]} `,
		`{"items":null,"defaults":[],"title":1.5e3}`, `null`, `[1,"a",{}]`, `not json`, ``,
	} {
		got := exactjson.Filter([]byte(doc), (*playlist.Playlist)(nil))
		if string(got) != doc {
			t.Errorf("%q became %q", doc, got)
		}
	}
	for in, want := range map[string]string{
		`{"Title":1}`:                                 `{}`,
		` { "slug" : "s" , "Title" : "x" } `:          ` { "slug" : "s"} `,
		`{"TITLE":1,"slug":"s","Slug":2,"id":"i"}`:    `{"slug":"s","id":"i"}`,
		`{"items":[{"source":"s"}, {"Source":"x"} ]}`: `{"items":[{"source":"s"},{}]}`,
	} {
		if got := string(exactjson.Filter([]byte(in), (*playlist.Playlist)(nil))); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}
