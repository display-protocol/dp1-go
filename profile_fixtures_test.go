package dp1

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/display-protocol/dp1-go/internal/validate"
)

// dp1#68 fixtures (testdata/README.md): every profile under testdata/profiles MUST validate and
// every one under testdata/profiles/rejected MUST be refused (profile.md §7). Item fixtures are
// the spec's playlists-extension examples (Entity.ref, Entity.alias, renditions): every file
// under testdata/items is accepted and every one under testdata/items/rejected is refused.
func fixtureFiles(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("testdata", dir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatalf("no fixtures in %s", dir)
	}
	out := make(map[string][]byte, len(paths))
	for _, p := range paths {
		b, err := os.ReadFile(p) //nolint:gosec // p comes from a fixed testdata glob
		if err != nil {
			t.Fatal(err)
		}
		out[filepath.Base(p)] = b
	}
	return out
}

func TestProfileFixtures_Accepted(t *testing.T) {
	t.Parallel()
	for name, b := range fixtureFiles(t, "profiles") {
		p, err := ParseAndValidateProfile(b)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if p.Entity.ID == "" || len(p.Signatures) == 0 || p.ProfileVersion != "0.1.0" {
			t.Errorf("%s: decoded %+v", name, p)
		}
	}
}

func TestProfileFixtures_Rejected(t *testing.T) {
	t.Parallel()
	for name, b := range fixtureFiles(t, "profiles/rejected") {
		_, err := ParseAndValidateProfile(b)
		var ce *CodedError
		if !errors.As(err, &ce) || ce.Code != CodeProfileInvalid || !errors.Is(err, ErrValidation) {
			t.Errorf("%s: want %s validation error, got %v", name, CodeProfileInvalid, err)
		}
	}
}

func TestParseAndValidateProfile_DecodeError(t *testing.T) {
	orig := ProfileSchemaValidate
	t.Cleanup(func() { ProfileSchemaValidate = orig })
	ProfileSchemaValidate = func([]byte) error { return nil }
	_, err := ParseAndValidateProfile([]byte(`{"entity":5}`))
	var ce *CodedError
	if !errors.As(err, &ce) || ce.Code != CodeProfileInvalid {
		t.Fatalf("err %v", err)
	}
}

func TestItemFixtures(t *testing.T) {
	t.Parallel()
	for name, b := range fixtureFiles(t, "items") {
		if err := validate.PlaylistItemWithPlaylistsExtension(b); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, b := range fixtureFiles(t, "items/rejected") {
		if err := validate.PlaylistItemWithPlaylistsExtension(b); !errors.Is(err, validate.ErrValidation) {
			t.Errorf("%s: want validation error, got %v", name, err)
		}
	}
}
