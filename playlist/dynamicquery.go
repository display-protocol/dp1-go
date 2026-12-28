package playlist

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/display-protocol/dp1-go/extension/identity"
	"github.com/display-protocol/dp1-go/extension/playlists"
	"github.com/display-protocol/dp1-go/internal/ijson"
	"github.com/display-protocol/dp1-go/internal/validate"
)

// Resolution profile values for DynamicQuery (playlists extension).
const (
	ProfileHTTPSJSONV1 = "https-json-v1"
	ProfileGraphQLV1   = "graphql-v1"
)

// HydrationParams maps template placeholder names (without "{{ }}") to replacement
// strings. Keys must match names inside templates, e.g. "viewer_address" for "{{viewer_address}}".
// A key that is not a name ([A-Za-z_][A-Za-z0-9_]*) resolves nothing.
type HydrationParams map[string]string

var (
	// ErrDynamicQueryUnknownProfile is returned when DynamicQuery.profile is not supported.
	ErrDynamicQueryUnknownProfile = errors.New("dynamicQuery: unknown profile")
	// ErrDynamicQueryHydration is returned when a template placeholder cannot be satisfied from HydrationParams.
	ErrDynamicQueryHydration = errors.New("dynamicQuery: hydration")
	// ErrDynamicQueryRequest is returned when building the outbound HTTP request fails.
	ErrDynamicQueryRequest = errors.New("dynamicQuery: build request")
	// ErrDynamicQueryHTTP is returned for non-success HTTP status or empty body when errors prevent use of data.
	ErrDynamicQueryHTTP = errors.New("dynamicQuery: http")
	// ErrDynamicQueryResponse is returned when the indexer response is not usable (path, shape, GraphQL errors).
	ErrDynamicQueryResponse = errors.New("dynamicQuery: response")
	// ErrDynamicQueryItemInvalid wraps the error reported for a response item that fails
	// itemMap, schema validation or decode. The item is discarded, not returned as the call's
	// error; see [DynamicQueryFetchOptions.OnInvalidItem].
	ErrDynamicQueryItemInvalid = errors.New("dynamicQuery: invalid playlist item")
	// ErrDynamicQueryEndpointPolicy is returned when the outbound URL fails security policy
	// (scheme, userinfo, fragment, or SSRF checks). See [DynamicQueryFetchOptions].
	ErrDynamicQueryEndpointPolicy = errors.New("dynamicQuery: endpoint policy")
)

// DynamicQueryFetchOptions configures dynamicQuery resolution: the outbound HTTP policy and
// the reporting of discarded items. A nil pointer is treated as the zero value (secure
// defaults, discarded items logged).
type DynamicQueryFetchOptions struct {
	// AllowInsecureHTTP, if true, permits http:// URLs and skips SSRF checks against
	// loopback, private, and link-local addresses (for example httptest servers).
	// When false (default), only https:// is allowed and the endpoint host must resolve
	// only to publicly routable addresses.
	AllowInsecureHTTP bool
	// OnInvalidItem is called once for each response item that is discarded, with its index
	// in the array at itemsPath and an error wrapping [ErrDynamicQueryItemInvalid]. It runs
	// synchronously, in response order. When nil, each discarded item is written to the
	// standard logger: a discard is never silent. A caller that wants to reject the whole
	// response records the errors here and does so after the call returns.
	OnInvalidItem func(index int, err error)
}

func (o *DynamicQueryFetchOptions) reportInvalidItem(index int, err error) {
	if o != nil && o.OnInvalidItem != nil {
		o.OnInvalidItem(index, err)
		return
	}
	log.Printf("dp1: discarded dynamicQuery item %d: %v", index, err)
}

// templateRE finds every {{...}} template, whatever is between the braces; placeholderNameRE says
// which contents name a parameter. They are two steps on purpose: with one pattern, a template it
// did not recognize ({{ limit }}, {{viewer-address}}) was not a template at all and went to the
// indexer as written, although §4.4 requires skipping a query whose template cannot be resolved.
// The match is shortest-first, so the last brace of a JSON body ({"limit":{{limit}}}) stays
// literal, and nested braces ({{{{limit}}}}) yield a name that is refused. A "{{" with no "}}"
// after it is not a template.
var (
	templateRE        = regexp.MustCompile(`(?s)\{\{(.*?)\}\}`)
	placeholderNameRE = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]*$`)
)

// ResolveDynamicQuery resolves the playlists extension dynamicQuery on p, when present.
// It calls [PlaylistItemsFromDynamicQuery] with p.DynamicQuery and appends the returned items
// after any existing static items. The receiver is not modified; a new [Playlist] value is returned.
//
// If p.DynamicQuery is nil, returns a clone of p with no network I/O. If p is nil, returns an
// error wrapping [ErrDynamicQueryRequest].
//
// Hydration rules, HTTP behavior, item discarding and errors are the same as
// [PlaylistItemsFromDynamicQuery] with dq set to p.DynamicQuery. When every response item is
// discarded the static items are still returned, without error.
//
// On any error (an unresolved template, the request, the response) the dynamic part is skipped and
// the returned playlist is nil. p is left as it was, so the caller shows p.Items: that is the
// "skip query; show static content" of playlists extension §4.4.
//
// opts may be nil for default endpoint policy ([DynamicQueryFetchOptions] zero value).
func (p *Playlist) ResolveDynamicQuery(ctx context.Context, params HydrationParams, client *http.Client, opts *DynamicQueryFetchOptions) (*Playlist, error) {
	if p == nil {
		return nil, fmt.Errorf("%w: nil playlist", ErrDynamicQueryRequest)
	}
	out := clonePlaylist(p)
	if p.DynamicQuery == nil {
		return out, nil
	}

	dynamicItems, err := PlaylistItemsFromDynamicQuery(ctx, p.DynamicQuery, params, client, opts)
	if err != nil {
		return nil, err
	}

	merged := make([]PlaylistItem, 0, len(out.Items)+len(dynamicItems))
	merged = append(merged, out.Items...)
	merged = append(merged, dynamicItems...)
	out.Items = merged
	return out, nil
}

// PlaylistItemsFromDynamicQuery fetches and decodes dynamic playlist items from an indexer
// according to dq (the playlists extension dynamicQuery). It replaces {{name}} placeholders
// in dq.Query with params (see [HydrateDynamicQueryString]), issues one HTTP request to dq.Endpoint, walks dq.ResponseMapping
// (itemsPath, itemMap) to obtain objects, validates each with
// [validate.PlaylistItemWithPlaylistsAndContentRatingExtensions] (core item plus playlists and content-rating overlays),
// and returns the decoded [PlaylistItem] slice. [Playlist.ResolveDynamicQuery] uses this when
// p.DynamicQuery is non-nil.
//
// An item that fails itemMap, validation or decode is discarded and reported through
// [DynamicQueryFetchOptions.OnInvalidItem]; the valid items are returned in response order
// (playlists extension §4.6.2, "discard invalid items, show valid items only"). The result may
// be empty with a nil error. A response that cannot be read as an item list (bad JSON,
// itemsPath, GraphQL errors) is still an error.
//
// dq must be non-nil. ctx is attached to the outgoing request and DNS resolution for SSRF
// checks. client may be nil to use [http.DefaultClient]. opts may be nil for default
// endpoint policy ([DynamicQueryFetchOptions] zero value).
//
// When dq.Query is empty, no template hydration runs; the endpoint is still called (GraphQL
// POST sends an empty query string; https-json GET uses the bare endpoint URL; https-json POST
// may send an empty body).
//
// When dq.Query is non-empty, every {{...}} template in it must resolve from params; otherwise
// hydration fails with [ErrDynamicQueryHydration] and no request is made. Extra keys in params
// are ignored.
func PlaylistItemsFromDynamicQuery(ctx context.Context, dq *playlists.DynamicQuery, params HydrationParams, client *http.Client, opts *DynamicQueryFetchOptions) ([]PlaylistItem, error) {
	if dq == nil {
		return nil, fmt.Errorf("%w: nil dynamicQuery", ErrDynamicQueryRequest)
	}
	body, err := fetchDynamicQueryResponseBody(ctx, dq, params, client, opts)
	if err != nil {
		return nil, err
	}
	return playlistItemsFromDynamicQueryBody(body, dq, opts)
}

func fetchDynamicQueryResponseBody(ctx context.Context, dq *playlists.DynamicQuery, params HydrationParams, client *http.Client, opts *DynamicQueryFetchOptions) ([]byte, error) {
	if client == nil {
		client = http.DefaultClient
	}
	hq, err := hydrateDynamicQueryString(dq.Query, params)
	if err != nil {
		return nil, err
	}
	req, err := buildDynamicQueryRequest(ctx, dq, hq)
	if err != nil {
		return nil, err
	}
	if err := validateDynamicQueryRequestURL(ctx, req.URL, opts); err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDynamicQueryHTTP, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("%w: read body: %w", ErrDynamicQueryHTTP, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%w: status %s", ErrDynamicQueryHTTP, resp.Status)
	}
	return body, nil
}

func playlistItemsFromDynamicQueryBody(body []byte, dq *playlists.DynamicQuery, opts *DynamicQueryFetchOptions) ([]PlaylistItem, error) {
	if dq == nil {
		return nil, fmt.Errorf("%w: nil dynamicQuery", ErrDynamicQueryRequest)
	}
	switch dq.Profile {
	case ProfileHTTPSJSONV1, ProfileGraphQLV1:
	default:
		return nil, fmt.Errorf("%w: %q", ErrDynamicQueryUnknownProfile, dq.Profile)
	}

	rawItems, err := extractDynamicItems(body, dq.Profile, dq.ResponseMapping)
	if err != nil {
		return nil, err
	}

	out := make([]PlaylistItem, 0, len(rawItems))
	for i, raw := range rawItems {
		it, err := dynamicItem(raw, dq.ResponseMapping.ItemMap)
		if err != nil {
			opts.reportInvalidItem(i, err)
			continue
		}
		out = append(out, it)
	}
	return out, nil
}

// dynamicItem maps, validates and decodes one response element.
func dynamicItem(raw json.RawMessage, itemMap map[string]string) (PlaylistItem, error) {
	var it PlaylistItem
	itemJSON, err := applyItemMap(raw, itemMap)
	if err != nil {
		return it, fmt.Errorf("%w: itemMap: %w", ErrDynamicQueryItemInvalid, err)
	}
	if err := validate.PlaylistItemWithPlaylistsAndContentRatingExtensions(itemJSON); err != nil {
		return it, fmt.Errorf("%w: %w", ErrDynamicQueryItemInvalid, err)
	}
	if err := json.Unmarshal(itemJSON, &it); err != nil {
		return it, fmt.Errorf("%w: %w", ErrDynamicQueryItemInvalid, err)
	}
	return it, nil
}

// HydrateDynamicQueryString replaces every {{...}} template in query using params. A template
// resolves only when its content is exactly a name ([A-Za-z_][A-Za-z0-9_]*, no spaces) that params
// holds; if any does not, the result is ("", [ErrDynamicQueryHydration]) and nothing should be sent.
// Values are inserted as given and not scanned again. If query is empty, returns ("", nil) and does
// not inspect params.
func HydrateDynamicQueryString(query string, params HydrationParams) (string, error) {
	return hydrateDynamicQueryString(query, params)
}

func hydrateDynamicQueryString(query string, params HydrationParams) (string, error) {
	if query == "" {
		return "", nil
	}
	seen := map[string]struct{}{}
	var unresolved []string
	var b strings.Builder
	last := 0
	for _, loc := range templateRE.FindAllStringSubmatchIndex(query, -1) {
		name := query[loc[2]:loc[3]]
		v, ok := params[name]
		if !ok || !placeholderNameRE.MatchString(name) {
			if _, dup := seen[name]; !dup {
				seen[name] = struct{}{}
				unresolved = append(unresolved, fmt.Sprintf("%q", query[loc[0]:loc[1]]))
			}
			continue
		}
		b.WriteString(query[last:loc[0]])
		b.WriteString(v)
		last = loc[1]
	}
	if len(unresolved) > 0 {
		return "", fmt.Errorf("%w: unresolved templates: %s", ErrDynamicQueryHydration, strings.Join(unresolved, ", "))
	}
	b.WriteString(query[last:])
	return b.String(), nil
}

func defaultHTTPMethod(profile, explicit string) string {
	if explicit != "" {
		return explicit
	}
	switch profile {
	case ProfileGraphQLV1:
		return http.MethodPost
	case ProfileHTTPSJSONV1:
		return http.MethodGet
	default:
		return http.MethodGet
	}
}

func validateDynamicQueryRequestURL(ctx context.Context, u *url.URL, opts *DynamicQueryFetchOptions) error {
	if u == nil {
		return fmt.Errorf("%w: nil URL", ErrDynamicQueryEndpointPolicy)
	}
	if !u.IsAbs() || u.Host == "" {
		return fmt.Errorf("%w: URL must be absolute with a host", ErrDynamicQueryEndpointPolicy)
	}
	if u.User != nil {
		return fmt.Errorf("%w: URL must not include user info", ErrDynamicQueryEndpointPolicy)
	}
	if u.Fragment != "" {
		return fmt.Errorf("%w: URL must not include a fragment", ErrDynamicQueryEndpointPolicy)
	}

	allowInsecure := opts != nil && opts.AllowInsecureHTTP
	switch u.Scheme {
	case "https":
		// ok
	case "http":
		if !allowInsecure {
			return fmt.Errorf("%w: only https is allowed (set AllowInsecureHTTP for http)", ErrDynamicQueryEndpointPolicy)
		}
	default:
		return fmt.Errorf("%w: unsupported scheme %q", ErrDynamicQueryEndpointPolicy, u.Scheme)
	}
	if allowInsecure {
		return nil
	}

	host := u.Hostname()
	if host == "" {
		return fmt.Errorf("%w: missing host", ErrDynamicQueryEndpointPolicy)
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		if !endpointIPAllowedProduction(ip) {
			return fmt.Errorf("%w: non-public endpoint address", ErrDynamicQueryEndpointPolicy)
		}
		return nil
	}
	return validateDNSHostProduction(ctx, host)
}

func endpointIPAllowedProduction(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	if addr.IsLoopback() || addr.IsPrivate() || addr.IsUnspecified() || addr.IsMulticast() || addr.IsLinkLocalUnicast() {
		return false
	}
	return true
}

func validateDNSHostProduction(ctx context.Context, host string) error {
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return fmt.Errorf("%w: resolve host: %w", ErrDynamicQueryEndpointPolicy, err)
	}
	if len(addrs) == 0 {
		return fmt.Errorf("%w: host has no addresses", ErrDynamicQueryEndpointPolicy)
	}
	for _, ia := range addrs {
		ipAddr, err := netip.ParseAddr(ia.IP.String())
		if err != nil {
			return fmt.Errorf("%w: invalid resolved IP", ErrDynamicQueryEndpointPolicy)
		}
		if !endpointIPAllowedProduction(ipAddr) {
			return fmt.Errorf("%w: host resolves to non-public address", ErrDynamicQueryEndpointPolicy)
		}
	}
	return nil
}

func buildDynamicQueryRequest(ctx context.Context, dq *playlists.DynamicQuery, hydratedQuery string) (*http.Request, error) {
	if dq == nil {
		return nil, fmt.Errorf("%w: nil dynamicQuery", ErrDynamicQueryRequest)
	}
	switch dq.Profile {
	case ProfileHTTPSJSONV1, ProfileGraphQLV1:
	default:
		return nil, fmt.Errorf("%w: %q", ErrDynamicQueryUnknownProfile, dq.Profile)
	}

	method := defaultHTTPMethod(dq.Profile, dq.Method)
	headers := http.Header{}
	for k, v := range dq.Headers {
		headers.Set(k, v)
	}

	switch dq.Profile {
	case ProfileGraphQLV1:
		if method != http.MethodPost {
			return nil, fmt.Errorf("%w: graphql-v1 expects POST", ErrDynamicQueryRequest)
		}
		if headers.Get("Content-Type") == "" {
			headers.Set("Content-Type", "application/json")
		}
		bodyObj := map[string]string{"query": hydratedQuery}
		raw, err := json.Marshal(bodyObj)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrDynamicQueryRequest, err)
		}
		req, err := http.NewRequestWithContext(ctx, method, dq.Endpoint, bytes.NewReader(raw))
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrDynamicQueryRequest, err)
		}
		req.Header = headers
		return req, nil

	case ProfileHTTPSJSONV1:
		switch method {
		case http.MethodGet:
			u, err := url.Parse(dq.Endpoint)
			if err != nil {
				return nil, fmt.Errorf("%w: endpoint URL: %w", ErrDynamicQueryRequest, err)
			}
			if hydratedQuery != "" {
				extra, qerr := url.ParseQuery(hydratedQuery)
				if qerr != nil {
					return nil, fmt.Errorf("%w: query string: %w", ErrDynamicQueryRequest, qerr)
				}
				q2 := u.Query()
				for k, vs := range extra {
					for _, v := range vs {
						q2.Add(k, v)
					}
				}
				u.RawQuery = q2.Encode()
			}
			req, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
			if err != nil {
				return nil, fmt.Errorf("%w: %w", ErrDynamicQueryRequest, err)
			}
			req.Header = headers
			return req, nil

		case http.MethodPost:
			var body io.Reader
			if hydratedQuery != "" {
				body = strings.NewReader(hydratedQuery)
			}
			req, err := http.NewRequestWithContext(ctx, method, dq.Endpoint, body)
			if err != nil {
				return nil, fmt.Errorf("%w: %w", ErrDynamicQueryRequest, err)
			}
			if hydratedQuery != "" && headers.Get("Content-Type") == "" {
				headers.Set("Content-Type", "application/json")
			}
			req.Header = headers
			return req, nil

		default:
			return nil, fmt.Errorf("%w: unsupported method %s for https-json-v1", ErrDynamicQueryRequest, method)
		}

	default:
		return nil, fmt.Errorf("%w: %q", ErrDynamicQueryUnknownProfile, dq.Profile)
	}
}

func graphqlPayload(body []byte) (data json.RawMessage, err error) {
	var env struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, fmt.Errorf("%w: json: %w", ErrDynamicQueryResponse, err)
	}
	if len(env.Errors) > 0 {
		msg := env.Errors[0].Message
		if msg == "" {
			msg = "graphql error"
		}
		return nil, fmt.Errorf("%w: graphql: %s", ErrDynamicQueryResponse, msg)
	}
	return env.Data, nil
}

func extractDynamicItems(body []byte, profile string, rm playlists.ResponseMapping) ([]json.RawMessage, error) {
	// The syntax check is separate from the number decode below. Unmarshal into a RawMessage
	// rejects malformed and trailing data, which a Decoder alone would let through, without
	// converting any number.
	if !utf8.Valid(body) {
		return nil, fmt.Errorf("%w: json: %w", ErrDynamicQueryResponse, ijson.ErrInvalidUTF8)
	}
	var whole json.RawMessage
	if err := json.Unmarshal(body, &whole); err != nil {
		return nil, fmt.Errorf("%w: json: %w", ErrDynamicQueryResponse, err)
	}
	// UseNumber keeps every literal as written. Decoding into float64 here would let one
	// item's overflowing number (1e309) fail the whole response before the per-item boundary
	// could discard that item, and would round integers above 2^53 on the re-marshal below.
	dec := json.NewDecoder(bytes.NewReader(whole))
	dec.UseNumber()
	var root any
	if err := dec.Decode(&root); err != nil {
		return nil, fmt.Errorf("%w: json: %w", ErrDynamicQueryResponse, err)
	}

	if profile == ProfileGraphQLV1 {
		// Reject GraphQL error responses; walk itemsPath on the full envelope
		// (e.g. itemsPath "data.userWorks").
		if _, err := graphqlPayload(body); err != nil {
			return nil, err
		}
	}

	at, err := jsonAtDotPath(root, rm.ItemsPath)
	if err != nil {
		return nil, fmt.Errorf("%w: itemsPath %q: %w", ErrDynamicQueryResponse, rm.ItemsPath, err)
	}
	arr, ok := at.([]any)
	if !ok {
		return nil, fmt.Errorf("%w: itemsPath %q is not an array", ErrDynamicQueryResponse, rm.ItemsPath)
	}
	out := make([]json.RawMessage, 0, len(arr))
	for i, el := range arr {
		b, err := json.Marshal(el)
		if err != nil {
			return nil, fmt.Errorf("%w: item %d: %w", ErrDynamicQueryResponse, i, err)
		}
		out = append(out, b)
	}
	return out, nil
}

func jsonAtDotPath(root any, path string) (any, error) {
	parts := strings.Split(path, ".")
	cur := root
	for _, p := range parts {
		if p == "" {
			continue
		}
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("expected object at segment %q", p)
		}
		v, ok := m[p]
		if !ok {
			return nil, fmt.Errorf("missing key %q", p)
		}
		cur = v
	}
	return cur, nil
}

// applyItemMap maps indexer field names to DP-1 item fields: each key is the DP-1
// property name, each value is the source property name in the indexer JSON. Every source is
// read from the element as received, so a map may swap or chain names.
func applyItemMap(raw json.RawMessage, itemMap map[string]string) (json.RawMessage, error) {
	if len(itemMap) == 0 {
		return raw, nil
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, err
	}
	out := maps.Clone(obj)
	// Two passes: all source names are removed before any target is written, so that no
	// mapping removes what another one wrote, whatever order the map yields.
	for _, idxKey := range itemMap {
		delete(out, idxKey)
	}
	for dpKey, idxKey := range itemMap {
		if v, ok := obj[idxKey]; ok {
			out[dpKey] = v
		}
	}
	return json.Marshal(out)
}

func clonePlaylist(p *Playlist) *Playlist {
	c := *p
	if len(p.Items) > 0 {
		c.Items = append([]PlaylistItem(nil), p.Items...)
	}
	if len(p.Signatures) > 0 {
		c.Signatures = append([]Signature(nil), p.Signatures...)
	}
	c.Curators = cloneEntities(p.Curators)
	c.Links = cloneLinks(p.Links)
	if p.Defaults != nil {
		d := *p.Defaults
		if p.Defaults.Display != nil {
			dp := *p.Defaults.Display
			d.Display = &dp
		}
		c.Defaults = &d
	}
	if p.DynamicQuery != nil {
		dq := *p.DynamicQuery
		if len(p.DynamicQuery.Headers) > 0 {
			dq.Headers = maps.Clone(p.DynamicQuery.Headers)
		}
		if len(p.DynamicQuery.ResponseMapping.ItemMap) > 0 {
			dq.ResponseMapping.ItemMap = maps.Clone(p.DynamicQuery.ResponseMapping.ItemMap)
		}
		c.DynamicQuery = &dq
	}
	for i := range c.Items {
		// The raw-JSON fields are copied because a decoded RawMessage usually has spare
		// capacity, so an append through the clone would write into the receiver's array.
		if len(c.Items[i].Override) > 0 {
			c.Items[i].Override = append(json.RawMessage(nil), c.Items[i].Override...)
		}
		if len(c.Items[i].InlineManifest) > 0 {
			c.Items[i].InlineManifest = append(json.RawMessage(nil), c.Items[i].InlineManifest...)
		}
		if len(c.Items[i].Renditions) > 0 {
			c.Items[i].Renditions = append(json.RawMessage(nil), c.Items[i].Renditions...)
		}
		if c.Items[i].DisplayAt != nil {
			s := *c.Items[i].DisplayAt
			c.Items[i].DisplayAt = &s
		}
		if c.Items[i].ContentRating != nil {
			r := *c.Items[i].ContentRating
			c.Items[i].ContentRating = &r
		}
		if c.Items[i].ContentReasons != nil {
			// make+copy, not append([]string(nil), ...): appending nothing to a nil slice yields
			// nil, so a present-empty contentReasons would survive the clone as a non-nil pointer
			// to a nil slice and re-marshal as "contentReasons": null — which the extension schema
			// rejects, and which changes the signed JCS payload. The pointer-to-slice field exists
			// precisely to keep absent and present-empty distinct, so the clone must keep them so.
			src := *c.Items[i].ContentReasons
			reasons := make([]string, len(src))
			copy(reasons, src)
			c.Items[i].ContentReasons = &reasons
		}
	}
	return &c
}

// cloneEntity deep-copies an Entity's reference-typed fields so a cloned playlist shares
// no backing array with its receiver.
//
// Until dp1#55 an Entity held nothing but plain strings, so clonePlaylist's one-line
// `append([]identity.Entity(nil), ...)` over Curators was already a complete copy. The
// Addresses/Avatar/Biographies/Links the same change added turned that line into a
// shallow copy without touching it — the kind of gap that opens in a clone function from
// a distance, because nothing in the type that grew points back here. Any field added to
// Entity, Link or Thumbnail from now on must be considered here too.
func cloneEntity(e identity.Entity) identity.Entity {
	c := e
	if e.Addresses != nil {
		c.Addresses = append([]string(nil), e.Addresses...)
	}
	c.Avatar = cloneThumbnail(e.Avatar)
	if e.Biographies != nil {
		// Biography is strings only, so the element copy append makes is deep enough.
		c.Biographies = append([]identity.Biography(nil), e.Biographies...)
	}
	c.Links = cloneLinks(e.Links)
	return c
}

// cloneEntities and cloneLinks recurse into each other: an entity's link credits authors,
// who are themselves entities with links of their own. A decoded document is finite, so
// the recursion terminates with it.
//
// Both keep a nil slice nil rather than returning an empty one — clonePlaylist's result is
// re-marshaled and re-signed by callers, and nil versus present-empty is a difference the
// JCS payload would carry.
func cloneEntities(src []identity.Entity) []identity.Entity {
	if src == nil {
		return nil
	}
	out := make([]identity.Entity, len(src))
	for i, e := range src {
		out[i] = cloneEntity(e)
	}
	return out
}

func cloneLinks(src []identity.Link) []identity.Link {
	if src == nil {
		return nil
	}
	out := make([]identity.Link, len(src))
	for i, l := range src {
		c := l
		c.Thumbnail = cloneThumbnail(l.Thumbnail)
		c.Authors = cloneEntities(l.Authors)
		out[i] = c
	}
	return out
}

// cloneThumbnail copies the W/H pointers too: they exist to tell "absent" from a value,
// so a clone that shares them lets a caller rewrite a dimension on the receiver.
func cloneThumbnail(t *identity.Thumbnail) *identity.Thumbnail {
	if t == nil {
		return nil
	}
	c := *t
	if t.W != nil {
		w := *t.W
		c.W = &w
	}
	if t.H != nil {
		h := *t.H
		c.H = &h
	}
	return &c
}
