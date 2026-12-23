// Package identity holds shared types used by multiple DP-1 registry extensions.
package identity

import (
	"encoding/json"

	"github.com/display-protocol/dp1-go/internal/exactjson"

	"github.com/display-protocol/dp1-go/internal/jsonint"
)

// Entity is a person or organization named by a DP-1 document: an artist credited on a
// work, a curator or partner of a playlist or channel, a channel publisher, or the author
// of a note. One model for every place DP-1 names someone (core ref-manifest schema
// $defs/Entity). Beyond Name and Key, the fields are a profile snapshot taken when the
// document was authored; consumers MAY overlay fresher registry data keyed by Addresses
// or Key. Role/Location/Addresses/Avatar/Biographies/Links were added alongside dp1#55's
// playlist-level OpenAt — both landed in the same upstream spec change, and this SDK had
// fallen behind the spec's own Entity consolidation (which had already folded the older,
// artist-only "Artist" shape into this one) even before #55.
type Entity struct {
	// Name is the full name. It is also what to display when Alias is empty. Required, may be
	// empty.
	Name string `json:"name"`
	// Alias is the display name: the name the person or organization goes by (Ref Manifest
	// §4.2). Display Alias, else Name, else Key. A label, never an identity.
	//
	// The schemas require a non-empty string. Only paths that validate no Entity (core
	// playlist curators) can carry anything else, and there it decodes as absent.
	Alias string `json:"alias,omitempty"`
	// Key is a DID: the key whose signature on a Profile of this ID counts as the subject's
	// own (profile.md §4.3). It is only a verification key, not the identity.
	Key string `json:"key,omitempty"`
	// ID is the identity of a named person: an individual, a group or an organization. A
	// UUID (see [IsUUID]) is globally unique and the only form that may carry Ref; any other
	// value is an opaque label scoped to its producer. Compare UUIDs after lower-casing
	// (profile.NormalizeID), never by Key or Slug.
	ID string `json:"id,omitempty"`
	// Slug labels the person's profile page, for links (lowercase letters, digits and single
	// hyphens). It is not an identity: it is minted by the host of the page, so two hosts may
	// use one slug for two people. Never compare or merge entities by it.
	Slug string `json:"slug,omitempty"`
	URL  string `json:"url,omitempty"` // Deprecated: superseded by Links (write a "website" or "profile" entry).
	// Role disambiguates an entity's function when its position in the document does not
	// already say it (omitted, the role follows the position: metadata.artists[] is
	// artist, curators[] is curator, publisher is publisher).
	Role        string      `json:"role,omitempty"`
	Location    string      `json:"location,omitempty"`
	Addresses   []string    `json:"addresses,omitempty"`
	Avatar      *Thumbnail  `json:"avatar,omitempty"`
	Biographies []Biography `json:"biographies,omitempty"`
	Links       []Link      `json:"links,omitempty"`
	// Ref is the absolute URI of a signed, updatable Profile of this entity (DP-1 core
	// profile.md, Ref Manifest refVersion 1.5.0). It is not hash-pinned like an item's ref:
	// the profile carries its own signature, so it may change without re-signing the
	// document that names this entity. The other members stay the offline fallback.
	//
	// An entity that carries Ref must carry ID, a UUID, and a consumer must not follow Ref on
	// an entry without one: the profile is bound to the subject's identity, never to its
	// host (profile.md §4.1). The core v1.2.0 Entity schema enforces this, so it holds on every
	// path that validates through it (ref manifests, and the playlists extension's curators
	// and note.author). The channels extension still references the frozen v1.1.0 Entity,
	// which does not declare ref, so a channel entity's Ref decodes here unchecked; use
	// [Entity.ProfileRef] rather than reading Ref directly when deciding whether to fetch.
	Ref string `json:"ref,omitempty"`
}

// ProfileRef returns the profile URI a consumer may follow for this entity, and false when
// there is none to follow: Ref is empty, or ID is not a UUID (profile.md §4.1 forbids
// following a ref on an entry without one, and documents validated against the channels
// extension's v1.1.0 Entity can still carry one). Key is not consulted: a person without a
// verification key still has an identity.
//
// ProfileRef deliberately never surfaces the legacy shape (a Key and a Ref but no ID): the
// v1.2.0 schema refuses it outright on validated paths, and on the unchecked channels path it
// must not be followed. Only a caller that holds such an entity from cached pre-id data may
// pass it to profile.Accept directly, which still matches it by key (acceptLegacyKeyOnly).
func (e Entity) ProfileRef() (string, bool) {
	if e.Ref == "" || !IsUUID(e.ID) {
		return "", false
	}
	return e.Ref, true
}

// IsUUID reports whether s is a UUID in its canonical text form: 8-4-4-4-12 hexadecimal digits
// with hyphens, in either case. No braces, no "urn:uuid:" prefix, no other spelling. It is the
// test for an Entity.ID that is an identity rather than an opaque producer label.
func IsUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case i == 8 || i == 13 || i == 18 || i == 23:
			if c != '-' {
				return false
			}
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f', c >= 'A' && c <= 'F':
		default:
			return false
		}
	}
	return true
}

// Thumbnail is an image reference shared across every DP-1 place that names one (an
// entity's avatar, a link's representative image, a playlist's cover).
type Thumbnail struct {
	URI    string `json:"uri"`
	W      *int   `json:"w,omitempty"`
	H      *int   `json:"h,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
}

// UnmarshalJSON accepts every spelling of w and h the schema's integer accepts (100,
// 100.0, 1e2). Absent, null and unrelated members behave as with the default decoder.
//
// Embedding Thumbnail anonymously in another struct promotes this method and would skip
// the outer struct's own fields; use a named field instead.
func (t *Thumbnail) UnmarshalJSON(data []byte) error {
	data = exactjson.Filter(data, t) // exact member names
	type plain Thumbnail             // strips this method to avoid recursion
	shadow := struct {
		*plain
		W *jsonint.Int `json:"w,omitempty"`
		H *jsonint.Int `json:"h,omitempty"`
	}{plain: (*plain)(t), W: (*jsonint.Int)(t.W), H: (*jsonint.Int)(t.H)}
	if err := json.Unmarshal(data, &shadow); err != nil {
		return err
	}
	t.W, t.H = (*int)(shadow.W), (*int)(shadow.H)
	return nil
}

// Biography is one biographical text with optional attribution. An Entity may carry
// several, in the producer's order of preference; the first is the one to show when only
// one fits.
type Biography struct {
	Text      string `json:"text"`
	Source    string `json:"source,omitempty"`
	SourceURL string `json:"sourceUrl,omitempty"`
}

// UnmarshalJSON matches member names exactly; see package internal/exactjson.
func (b *Biography) UnmarshalJSON(data []byte) error {
	type plain Biography // strips this method to avoid recursion
	return exactjson.Unmarshal(data, (*plain)(b))
}

// Link types accepted by the schema's links[].type enumeration (core ref-manifest
// $defs/Link). A destination the enumeration does not name is written as LinkTypeOther.
const (
	LinkTypeWebsite     = "website"
	LinkTypeTwitter     = "twitter"
	LinkTypeInstagram   = "instagram"
	LinkTypeProfile     = "profile"
	LinkTypePublication = "publication"
	LinkTypeArticle     = "article"
	LinkTypeEvent       = "event"
	LinkTypeNews        = "news"
	LinkTypeOther       = "other"
)

// Link is an external link, from an entity's profile (website, publication) or from a
// playlist (editorial article, event, news). Title/Date/Thumbnail/Authors are dp1#55
// additions on top of the original Type+URL-only shape, for the playlist-level editorial
// use (an article needs a headline and a byline; a profile link usually needs neither).
type Link struct {
	Type string `json:"type"`
	URL  string `json:"url"`
	// Title is a human-readable label for the destination, such as a publication or
	// article title.
	Title string `json:"title,omitempty"`
	// Date is an RFC3339 timestamp the linked content refers to (an article's publish
	// date, an event's start), not when this Link entry itself was written.
	Date      string     `json:"date,omitempty"`
	Thumbnail *Thumbnail `json:"thumbnail,omitempty"`
	// Authors credits who wrote or presented the linked content, the way
	// metadata.artists[] credits a work. A producer holding one joined credit line emits
	// a single entry carrying it, as it would for a collaboration.
	Authors []Entity `json:"authors,omitempty"`
}

// UnmarshalJSON matches member names exactly; see package internal/exactjson.
func (l *Link) UnmarshalJSON(data []byte) error {
	type plain Link // strips this method to avoid recursion
	return exactjson.Unmarshal(data, (*plain)(l))
}

// UnmarshalJSON reads "alias", "key", "id", "slug" and "ref" by their exact JSON names; every other member
// decodes as with the default decoder. A "ref", "slug" or "alias" that is not a JSON string is ignored
// rather than failing the decode (see the comment at the ref branch below).
//
// ID, Key and Ref are what bind an entity to a Profile (profile.md §4.1-§4.3): a consumer
// follows Ref only beside a UUID ID, and accepts the profile only when its entity.id equals
// this ID. Slug is read the same way so a case variant never supplies a page label the schema
// did not check. No Entity schema sets additionalProperties, so a document may also carry an
// "ID", "Key" or "REF" member the schema sees only as unknown. encoding/json would fold such
// a member onto the field (the last case variant in document order wins), so the ID compared
// against a profile could be one the schema never checked, and a Ref could appear where the
// schema's ref-requires-id rule never applied. Taking both from a map, whose keys are literal,
// keeps the decoded binding exactly the one the schema validated. As with the default
// decoder, a member the document does not carry leaves the receiver's field as it was.
//
// Entity is used as a named field everywhere (and refmanifest.Artist is an alias, not an
// embedding); embedding it anonymously in another struct would promote this method and
// skip the outer struct's own fields.
func (e *Entity) UnmarshalJSON(data []byte) error {
	data = exactjson.Filter(data, e) // exact member names
	type plain Entity                // strips this method to avoid recursion
	shadow := struct {
		*plain
		// Sinks: a case-variant key lands here, never in the typed fields; exact keys follow.
		Alias json.RawMessage `json:"alias"`
		Key   json.RawMessage `json:"key"`
		ID    json.RawMessage `json:"id"`
		Slug  json.RawMessage `json:"slug"`
		Ref   json.RawMessage `json:"ref"`
	}{plain: (*plain)(e)}
	if err := json.Unmarshal(data, &shadow); err != nil {
		return err
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(data, &members); err != nil {
		return err
	}
	// An absent member keeps the receiver's value, as encoding/json does and as the other
	// exact-key decoders in this module (PlaylistItem, DisplayPrefs, the provenance types)
	// do: starting from zero would clear Alias, Key, ID, Slug and Ref alone on a partial decode. The sinks
	// above keep a case variant from touching them either way.
	for name, dst := range map[string]*string{"key": &e.Key, "id": &e.ID} {
		if raw, ok := members[name]; ok {
			if err := json.Unmarshal(raw, dst); err != nil {
				return err
			}
		}
	}
	// ref is taken only when it is a JSON string; any other value is treated as absent.
	// Every core v1.2.0 Entity schema already refuses a non-string ref before decode, so
	// this branch is reached only where no schema checked it: the channels extension still
	// references the frozen v1.1.0 Entity, and dp1#68 (channel.md, registry 1.0.12) says a
	// channel entity's ref is "accepted but not checked". Failing the decode there would
	// make a channel that validated and verified unreadable over an optional pointer that
	// could never be followed anyway (ProfileRef needs a string). key keeps strict typing:
	// it was a string field before Ref existed, so a non-string key already failed decode.
	if raw, ok := members["ref"]; ok && isJSONString(raw) {
		if err := json.Unmarshal(raw, &e.Ref); err != nil {
			return err
		}
	}
	// slug follows the same rule as ref, for the same reason: it is new in v1.2.0, so a
	// channel's frozen v1.1.0 Entity never constrained it and a signed channel may carry
	// {"slug":{"en":"alice"}} or a number. The v1.2.0 schemas hold the strict pattern;
	// here a non-string slug is ignored so the decode never fails over optional metadata
	// that the base SDK read without complaint. id and key stay strict: they were typed
	// strings before this change.
	if raw, ok := members["slug"]; ok && isJSONString(raw) {
		if err := json.Unmarshal(raw, &e.Slug); err != nil {
			return err
		}
	}
	// alias, like slug, was an unknown member of any type before it was typed, and core-only
	// playlist parsing validates no Entity: ignore a non-string there instead of failing.
	if raw, ok := members["alias"]; ok && isJSONString(raw) {
		if err := json.Unmarshal(raw, &e.Alias); err != nil {
			return err
		}
	}
	return nil
}

// isJSONString reports whether raw, a member value from a decoded object, is a JSON string.
// json.RawMessage values taken from a map carry no leading whitespace, so the first byte
// decides it.
func isJSONString(raw json.RawMessage) bool {
	return len(raw) > 0 && raw[0] == '"'
}
