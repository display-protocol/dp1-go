package playlist

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/display-protocol/dp1-go/extension/contentrating"
	"github.com/display-protocol/dp1-go/extension/identity"
	"github.com/display-protocol/dp1-go/extension/playlists"
	"github.com/display-protocol/dp1-go/internal/validate"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

type errReadCloser struct{}

func (errReadCloser) Read(p []byte) (int, error) { return 0, errors.New("read body") }
func (errReadCloser) Close() error               { return nil }

// testDynamicQueryInsecure opts into HTTP and non-public hosts for httptest servers.
var testDynamicQueryInsecure = &DynamicQueryFetchOptions{AllowInsecureHTTP: true}

func TestDynamicQueryContentRatingValidation(t *testing.T) {
	t.Parallel()
	dq := &playlists.DynamicQuery{
		Profile: ProfileHTTPSJSONV1,
		ResponseMapping: playlists.ResponseMapping{
			ItemsPath:  "items",
			ItemSchema: "dp1/1.1",
		},
	}
	items, err := playlistItemsFromDynamicQueryBody([]byte(`{"items":[{"source":"https://a","contentRating":"general","contentReasons":["curator advisory"]}]}`), dq, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ContentRating == nil || string(*items[0].ContentRating) != "general" {
		t.Fatalf("items: %+v", items)
	}
	opts, discarded := recordDiscards()
	items, err = playlistItemsFromDynamicQueryBody([]byte(`{"items":[{"source":"https://a","contentRating":null}]}`), dq, opts)
	if err != nil || len(items) != 0 || len(*discarded) != 1 || !errors.Is((*discarded)[0], ErrDynamicQueryItemInvalid) {
		t.Fatalf("expected one discarded item, got items %+v err %v reported %v", items, err, *discarded)
	}
}

// recordDiscards returns insecure options that collect the reported item errors.
func recordDiscards() (*DynamicQueryFetchOptions, *[]error) {
	var errs []error
	return &DynamicQueryFetchOptions{
		AllowInsecureHTTP: true,
		OnInvalidItem:     func(_ int, err error) { errs = append(errs, err) },
	}, &errs
}

// assertDiscarded checks that the call succeeded, kept only the static items, and reported
// exactly one discarded item wrapping every target.
func assertDiscarded(t *testing.T, out *Playlist, err error, discarded []error, targets ...error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Items) != 1 {
		t.Fatalf("want the static item only, got %+v", out.Items)
	}
	if len(discarded) == 0 {
		t.Fatal("nothing reported")
	}
	for _, target := range append(targets, ErrDynamicQueryItemInvalid) {
		if !errors.Is(discarded[0], target) {
			t.Fatalf("want %v, got %v", target, discarded[0])
		}
	}
}

func assertErrDynamicQueryEndpointPolicy(t *testing.T, err error) {
	t.Helper()
	if err == nil || !errors.Is(err, ErrDynamicQueryEndpointPolicy) {
		t.Fatalf("want ErrDynamicQueryEndpointPolicy, got %v", err)
	}
}

func playlistWithDynamicEndpoint(profile, endpoint string) *Playlist {
	return &Playlist{
		DPVersion: "1.1.0",
		Title:     "t",
		Items:     []PlaylistItem{{Source: "https://s"}},
		DynamicQuery: &playlists.DynamicQuery{
			Profile:  profile,
			Endpoint: endpoint,
			ResponseMapping: playlists.ResponseMapping{
				ItemsPath:  "x",
				ItemSchema: "dp1/1.1",
			},
		},
	}
}

func TestHydrateDynamicQueryString(t *testing.T) {
	t.Parallel()
	got, err := HydrateDynamicQueryString(`owner={{a}}&x={{b}}`, HydrationParams{"a": "1", "b": "2"})
	if err != nil {
		t.Fatal(err)
	}
	if got != `owner=1&x=2` {
		t.Fatal(got)
	}
	empty, err := HydrateDynamicQueryString("", HydrationParams{"a": "1"})
	if err != nil || empty != "" {
		t.Fatalf("%q %v", empty, err)
	}
	_, err = HydrateDynamicQueryString(`{{missing}}`, HydrationParams{})
	if !errors.Is(err, ErrDynamicQueryHydration) {
		t.Fatalf("got %v", err)
	}
}

func TestPlaylistItemsFromDynamicQuery(t *testing.T) {
	t.Parallel()
	_, err := PlaylistItemsFromDynamicQuery(context.Background(), nil, nil, nil, nil)
	if err == nil || !errors.Is(err, ErrDynamicQueryRequest) {
		t.Fatalf("nil dq: got %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method %s", r.Method)
		}
		if r.URL.RawQuery != "chain=ethereum&owner=0xabc" {
			t.Errorf("query %q", r.URL.RawQuery)
		}
		_, _ = io.WriteString(w, `{"artworks":[{"id":"385f79b6-a45f-4c1c-8080-e93a192adccc","title":"T","source":"https://media.example/x"}]}`)
	}))
	t.Cleanup(srv.Close)

	dq := &playlists.DynamicQuery{
		Profile:  ProfileHTTPSJSONV1,
		Endpoint: srv.URL + "/artworks",
		Method:   http.MethodGet,
		Query:    "chain=ethereum&owner={{owner}}",
		ResponseMapping: playlists.ResponseMapping{
			ItemsPath:  "artworks",
			ItemSchema: "dp1/1.1",
		},
	}
	items, err := PlaylistItemsFromDynamicQuery(context.Background(), dq, HydrationParams{"owner": "0xabc"}, srv.Client(), testDynamicQueryInsecure)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Title != "T" || items[0].Source != "https://media.example/x" {
		t.Fatalf("%+v", items)
	}
}

func TestResolveDynamicQuery_nilExtension(t *testing.T) {
	t.Parallel()
	p := &Playlist{
		DPVersion: "1.1.0",
		Title:     "t",
		Items: []PlaylistItem{
			{Source: "https://static.example/a"},
		},
	}
	out, err := p.ResolveDynamicQuery(context.Background(), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Items) != 1 || out.Items[0].Source != "https://static.example/a" {
		t.Fatalf("%+v", out.Items)
	}
	if out == p {
		t.Fatal("expected new playlist value")
	}
}

func TestResolveDynamicQuery_httpsJSONGET(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method %s", r.Method)
		}
		if r.URL.RawQuery != "chain=ethereum&owner=0xabc" {
			t.Errorf("query %q", r.URL.RawQuery)
		}
		_, _ = io.WriteString(w, `{"artworks":[{"id":"385f79b6-a45f-4c1c-8080-e93a192adccc","title":"T","source":"https://media.example/x"}]}`)
	}))
	t.Cleanup(srv.Close)

	p := &Playlist{
		DPVersion: "1.1.0",
		Title:     "t",
		Items:     []PlaylistItem{{Source: "https://first"}},
		DynamicQuery: &playlists.DynamicQuery{
			Profile:  ProfileHTTPSJSONV1,
			Endpoint: srv.URL + "/artworks",
			Method:   http.MethodGet,
			Query:    "chain=ethereum&owner={{owner}}",
			ResponseMapping: playlists.ResponseMapping{
				ItemsPath:  "artworks",
				ItemSchema: "dp1/1.1",
			},
		},
	}
	out, err := p.ResolveDynamicQuery(context.Background(), HydrationParams{"owner": "0xabc"}, srv.Client(), testDynamicQueryInsecure)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Items) != 2 {
		t.Fatalf("got %d items %+v", len(out.Items), out.Items)
	}
	if out.Items[0].Source != "https://first" {
		t.Fatal(out.Items[0].Source)
	}
	if out.Items[1].Title != "T" || out.Items[1].Source != "https://media.example/x" {
		t.Fatalf("%+v", out.Items[1])
	}
}

func TestResolveDynamicQuery_httpsJSONGET_noQueryString(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" {
			t.Errorf("expected no query, got %q", r.URL.RawQuery)
		}
		_, _ = io.WriteString(w, `{"items":[{"id":"385f79b6-a45f-4c1c-8080-e93a192adccc","title":"X","source":"https://y"}]}`)
	}))
	t.Cleanup(srv.Close)

	p := &Playlist{
		DPVersion: "1.1.0",
		Title:     "t",
		Items:     []PlaylistItem{{Source: "https://first"}},
		DynamicQuery: &playlists.DynamicQuery{
			Profile:  ProfileHTTPSJSONV1,
			Endpoint: srv.URL,
			Query:    "",
			ResponseMapping: playlists.ResponseMapping{
				ItemsPath:  "items",
				ItemSchema: "dp1/1.1",
			},
		},
	}
	out, err := p.ResolveDynamicQuery(context.Background(), HydrationParams{"unused": "x"}, srv.Client(), testDynamicQueryInsecure)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Items) != 2 || out.Items[1].Title != "X" {
		t.Fatalf("%+v", out.Items)
	}
}

func TestResolveDynamicQuery_graphQL(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method %s", r.Method)
		}
		var body struct {
			Query string `json:"query"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		wantSub := `ownedWorks(address: "0xw")`
		if !strings.Contains(body.Query, wantSub) {
			t.Fatalf("query %q", body.Query)
		}
		_, _ = io.WriteString(w, `{"data":{"ownedWorks":[{"id":"385f79b6-a45f-4c1c-8080-e93a192adccc","title":"G","source":"https://z"}]}}`)
	}))
	t.Cleanup(srv.Close)

	p := &Playlist{
		DPVersion: "1.1.0",
		Title:     "t",
		Items:     []PlaylistItem{{Source: "https://static"}},
		DynamicQuery: &playlists.DynamicQuery{
			Profile:  ProfileGraphQLV1,
			Endpoint: srv.URL,
			Query:    `query { ownedWorks(address: "{{addr}}") { id title source } }`,
			ResponseMapping: playlists.ResponseMapping{
				ItemsPath:  "data.ownedWorks",
				ItemSchema: "dp1/1.1",
			},
		},
	}
	out, err := p.ResolveDynamicQuery(context.Background(), HydrationParams{"addr": "0xw"}, srv.Client(), testDynamicQueryInsecure)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Items) != 2 || out.Items[1].Title != "G" {
		t.Fatalf("%+v", out.Items)
	}
}

func TestResolveDynamicQuery_itemMap(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"rows":[{"artwork_id":"385f79b6-a45f-4c1c-8080-e93a192adccc","name":"N","media_url":"https://u"}]}`)
	}))
	t.Cleanup(srv.Close)

	p := &Playlist{
		DPVersion: "1.1.0",
		Title:     "t",
		Items:     []PlaylistItem{{Source: "https://a"}},
		DynamicQuery: &playlists.DynamicQuery{
			Profile:  ProfileHTTPSJSONV1,
			Endpoint: srv.URL,
			ResponseMapping: playlists.ResponseMapping{
				ItemsPath:  "rows",
				ItemSchema: "dp1/1.1",
				ItemMap: map[string]string{
					"id":     "artwork_id",
					"title":  "name",
					"source": "media_url",
				},
			},
		},
	}
	out, err := p.ResolveDynamicQuery(context.Background(), nil, srv.Client(), testDynamicQueryInsecure)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Items) != 2 || out.Items[1].Title != "N" || out.Items[1].Source != "https://u" {
		t.Fatalf("%+v", out.Items[1])
	}
}

func TestResolveDynamicQuery_keepsValidDisplayAt(t *testing.T) {
	t.Parallel()

	// Accepted items keep schema-valid displayAt; absent field stays nil.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{
  "items":[
    {"source":"https://dyn.example/a","displayAt":"2099-01-01T00:00:00Z"},
    {"source":"https://dyn.example/c"}
  ]
}`)
	}))
	t.Cleanup(srv.Close)

	p := &Playlist{
		DPVersion: "1.1.0",
		Title:     "t",
		Items: []PlaylistItem{{
			Source:    "https://static.example/day",
			DisplayAt: strPtr("2026-07-21T00:00:00Z"),
		}},
		DynamicQuery: &playlists.DynamicQuery{
			Profile:  ProfileHTTPSJSONV1,
			Endpoint: srv.URL,
			ResponseMapping: playlists.ResponseMapping{
				ItemsPath:  "items",
				ItemSchema: "dp1/1.1",
			},
		},
	}
	out, err := p.ResolveDynamicQuery(context.Background(), nil, srv.Client(), testDynamicQueryInsecure)
	if err != nil {
		t.Fatal(err)
	}
	if displayAtString(out.Items[0].DisplayAt) != "2026-07-21T00:00:00Z" {
		t.Fatalf("static displayAt cleared: %q", displayAtString(out.Items[0].DisplayAt))
	}
	if displayAtString(out.Items[1].DisplayAt) != "2099-01-01T00:00:00Z" {
		t.Fatalf("dynamic string displayAt dropped: %q", displayAtString(out.Items[1].DisplayAt))
	}
	if out.Items[2].DisplayAt != nil {
		t.Fatalf("absent displayAt became %q", displayAtString(out.Items[2].DisplayAt))
	}
}

func TestResolveDynamicQuery_invalidDisplayAtFailsValidation(t *testing.T) {
	t.Parallel()

	// Same playlists-extension DisplayAt overlay as static items — reject via validate.*.
	cases := []struct {
		name string
		body string
	}{
		{name: "number", body: `{"items":[{"source":"https://dyn.example/n","displayAt":123}]}`},
		{name: "bool", body: `{"items":[{"source":"https://dyn.example/b","displayAt":true}]}`},
		{name: "object", body: `{"items":[{"source":"https://dyn.example/o","displayAt":{"when":"later"}}]}`},
		{name: "null", body: `{"items":[{"source":"https://dyn.example/null","displayAt":null}]}`},
		{name: "empty", body: `{"items":[{"source":"https://dyn.example/empty","displayAt":""}]}`},
		{name: "not_a_date", body: `{"items":[{"source":"https://dyn.example/bad","displayAt":"not-a-date"}]}`},
		{name: "date_only", body: `{"items":[{"source":"https://dyn.example/d","displayAt":"2026-07-21"}]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, tc.body)
			}))
			t.Cleanup(srv.Close)
			p := &Playlist{
				DPVersion: "1.1.0",
				Title:     "t",
				Items:     []PlaylistItem{{Source: "https://static.example/day"}},
				DynamicQuery: &playlists.DynamicQuery{
					Profile:  ProfileHTTPSJSONV1,
					Endpoint: srv.URL,
					ResponseMapping: playlists.ResponseMapping{
						ItemsPath:  "items",
						ItemSchema: "dp1/1.1",
					},
				},
			}
			opts, discarded := recordDiscards()
			out, err := p.ResolveDynamicQuery(context.Background(), nil, srv.Client(), opts)
			assertDiscarded(t, out, err, *discarded, validate.ErrValidation)
		})
	}
}

func TestResolveDynamicQuery_itemMap_itemsPathDotNotation(t *testing.T) {
	t.Parallel()
	// Nested envelope: items live at response.payload.entries; itemMap still maps top-level keys on each row object.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{
  "response": {
    "payload": {
      "meta": { "version": 1 },
      "entries": [
        {
          "artwork_id": "385f79b6-a45f-4c1c-8080-e93a192adccc",
          "name": "Nested",
          "media_url": "https://media.example/nested"
        }
      ]
    }
  }
}`)
	}))
	t.Cleanup(srv.Close)

	p := &Playlist{
		DPVersion: "1.1.0",
		Title:     "t",
		Items:     []PlaylistItem{{Source: "https://static.example/a"}},
		DynamicQuery: &playlists.DynamicQuery{
			Profile:  ProfileHTTPSJSONV1,
			Endpoint: srv.URL,
			ResponseMapping: playlists.ResponseMapping{
				ItemsPath:  "response.payload.entries",
				ItemSchema: "dp1/1.1",
				ItemMap: map[string]string{
					"id":     "artwork_id",
					"title":  "name",
					"source": "media_url",
				},
			},
		},
	}
	out, err := p.ResolveDynamicQuery(context.Background(), nil, srv.Client(), testDynamicQueryInsecure)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Items) != 2 {
		t.Fatalf("want 2 items, got %d %+v", len(out.Items), out.Items)
	}
	it := out.Items[1]
	if it.Title != "Nested" || it.Source != "https://media.example/nested" {
		t.Fatalf("got %+v", it)
	}
	if it.ID != "385f79b6-a45f-4c1c-8080-e93a192adccc" {
		t.Fatalf("id %+v", it.ID)
	}
}

func TestResolveDynamicQuery_graphQL_errors(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"errors":[{"message":"boom"}]}`)
	}))
	t.Cleanup(srv.Close)

	p := &Playlist{
		DPVersion: "1.1.0",
		Title:     "t",
		Items:     []PlaylistItem{{Source: "https://a"}},
		DynamicQuery: &playlists.DynamicQuery{
			Profile:  ProfileGraphQLV1,
			Endpoint: srv.URL,
			Query:    "",
			ResponseMapping: playlists.ResponseMapping{
				ItemsPath:  "data.x",
				ItemSchema: "dp1/1.1",
			},
		},
	}
	_, err := p.ResolveDynamicQuery(context.Background(), nil, srv.Client(), testDynamicQueryInsecure)
	if err == nil || !errors.Is(err, ErrDynamicQueryResponse) {
		t.Fatalf("got %v", err)
	}
}

func TestResolveDynamicQuery_invalidPlaylistItem(t *testing.T) {
	t.Parallel()

	t.Run("missing_required_source", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"artworks":[{"id":"385f79b6-a45f-4c1c-8080-e93a192adccc","title":"T"}]}`)
		}))
		t.Cleanup(srv.Close)

		p := &Playlist{
			DPVersion: "1.1.0",
			Title:     "t",
			Items:     []PlaylistItem{{Source: "https://static.example/ok"}},
			DynamicQuery: &playlists.DynamicQuery{
				Profile:  ProfileHTTPSJSONV1,
				Endpoint: srv.URL,
				ResponseMapping: playlists.ResponseMapping{
					ItemsPath:  "artworks",
					ItemSchema: "dp1/1.1",
				},
			},
		}
		opts, discarded := recordDiscards()
		out, err := p.ResolveDynamicQuery(context.Background(), nil, srv.Client(), opts)
		assertDiscarded(t, out, err, *discarded, validate.ErrValidation)
	})

	t.Run("invalid_source_uri", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"artworks":[{"title":"T","source":"not a uri"}]}`)
		}))
		t.Cleanup(srv.Close)

		p := &Playlist{
			DPVersion: "1.1.0",
			Title:     "t",
			Items:     []PlaylistItem{{Source: "https://static.example/ok"}},
			DynamicQuery: &playlists.DynamicQuery{
				Profile:  ProfileHTTPSJSONV1,
				Endpoint: srv.URL,
				ResponseMapping: playlists.ResponseMapping{
					ItemsPath:  "artworks",
					ItemSchema: "dp1/1.1",
				},
			},
		}
		opts, discarded := recordDiscards()
		out, err := p.ResolveDynamicQuery(context.Background(), nil, srv.Client(), opts)
		assertDiscarded(t, out, err, *discarded, validate.ErrValidation)
	})

	t.Run("itemMap_produces_invalid_item", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"artworks":[{"name":"N","media_url":"not a uri"}]}`)
		}))
		t.Cleanup(srv.Close)

		p := &Playlist{
			DPVersion: "1.1.0",
			Title:     "t",
			Items:     []PlaylistItem{{Source: "https://static.example/ok"}},
			DynamicQuery: &playlists.DynamicQuery{
				Profile:  ProfileHTTPSJSONV1,
				Endpoint: srv.URL,
				ResponseMapping: playlists.ResponseMapping{
					ItemsPath:  "artworks",
					ItemSchema: "dp1/1.1",
					ItemMap: map[string]string{
						"title":  "name",
						"source": "media_url",
					},
				},
			},
		}
		opts, discarded := recordDiscards()
		out, err := p.ResolveDynamicQuery(context.Background(), nil, srv.Client(), opts)
		assertDiscarded(t, out, err, *discarded, validate.ErrValidation)
	})
}

func TestResolveDynamicQuery_nilPlaylist(t *testing.T) {
	t.Parallel()
	_, err := (*Playlist)(nil).ResolveDynamicQuery(context.Background(), nil, http.DefaultClient, nil)
	if err == nil || !errors.Is(err, ErrDynamicQueryRequest) {
		t.Fatalf("got %v", err)
	}
}

func TestResolveDynamicQuery_httpDoError(t *testing.T) {
	t.Parallel()
	p := &Playlist{
		DPVersion: "1.1.0",
		Title:     "t",
		Items:     []PlaylistItem{{Source: "https://s"}},
		DynamicQuery: &playlists.DynamicQuery{
			Profile:  ProfileHTTPSJSONV1,
			Endpoint: "http://example.invalid",
			ResponseMapping: playlists.ResponseMapping{
				ItemsPath:  "x",
				ItemSchema: "dp1/1.1",
			},
		},
	}
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("transport boom")
	})}
	_, err := p.ResolveDynamicQuery(context.Background(), nil, client, testDynamicQueryInsecure)
	if !errors.Is(err, ErrDynamicQueryHTTP) {
		t.Fatalf("got %v", err)
	}
}

func TestResolveDynamicQuery_readBodyError(t *testing.T) {
	t.Parallel()
	p := &Playlist{
		DPVersion: "1.1.0",
		Title:     "t",
		Items:     []PlaylistItem{{Source: "https://s"}},
		DynamicQuery: &playlists.DynamicQuery{
			Profile:  ProfileHTTPSJSONV1,
			Endpoint: "http://example.test/ok",
			ResponseMapping: playlists.ResponseMapping{
				ItemsPath:  "x",
				ItemSchema: "dp1/1.1",
			},
		},
	}
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       errReadCloser{},
		}, nil
	})}
	_, err := p.ResolveDynamicQuery(context.Background(), nil, client, testDynamicQueryInsecure)
	if !errors.Is(err, ErrDynamicQueryHTTP) || !strings.Contains(err.Error(), "read body") {
		t.Fatalf("got %v", err)
	}
}

func TestResolveDynamicQuery_httpNotSuccess(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)

	p := &Playlist{
		DPVersion: "1.1.0",
		Title:     "t",
		Items:     []PlaylistItem{{Source: "https://s"}},
		DynamicQuery: &playlists.DynamicQuery{
			Profile:  ProfileHTTPSJSONV1,
			Endpoint: srv.URL,
			ResponseMapping: playlists.ResponseMapping{
				ItemsPath:  "x",
				ItemSchema: "dp1/1.1",
			},
		},
	}
	_, err := p.ResolveDynamicQuery(context.Background(), nil, srv.Client(), testDynamicQueryInsecure)
	if !errors.Is(err, ErrDynamicQueryHTTP) {
		t.Fatalf("got %v", err)
	}
}

func TestResolveDynamicQuery_unknownProfile(t *testing.T) {
	t.Parallel()
	p := &Playlist{
		DPVersion: "1.1.0",
		Title:     "t",
		Items:     []PlaylistItem{{Source: "https://s"}},
		DynamicQuery: &playlists.DynamicQuery{
			Profile:  "unknown-profile",
			Endpoint: "http://example.test",
			ResponseMapping: playlists.ResponseMapping{
				ItemsPath:  "x",
				ItemSchema: "dp1/1.1",
			},
		},
	}
	_, err := p.ResolveDynamicQuery(context.Background(), nil, http.DefaultClient, nil)
	if !errors.Is(err, ErrDynamicQueryUnknownProfile) {
		t.Fatalf("got %v", err)
	}
}

func TestHydrateDynamicQueryString_duplicatePlaceholders(t *testing.T) {
	t.Parallel()
	got, err := HydrateDynamicQueryString(`owner={{a}}&dup={{a}}`, HydrationParams{"a": "1"})
	if err != nil {
		t.Fatal(err)
	}
	if got != `owner=1&dup=1` {
		t.Fatal(got)
	}
}

func TestHydrateDynamicQueryString_nilParamsMissing(t *testing.T) {
	t.Parallel()
	_, err := HydrateDynamicQueryString(`x={{k}}`, nil)
	if !errors.Is(err, ErrDynamicQueryHydration) {
		t.Fatalf("got %v", err)
	}
}

func TestBuildDynamicQueryRequest_nilDynamicQuery(t *testing.T) {
	t.Parallel()
	_, err := buildDynamicQueryRequest(context.Background(), nil, "")
	if !errors.Is(err, ErrDynamicQueryRequest) {
		t.Fatalf("got %v", err)
	}
}

func TestResolveDynamicQuery_endpointPolicy(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		profile  string
		endpoint string
	}{
		{name: "http_requires_https_or_insecure_opt", profile: ProfileHTTPSJSONV1, endpoint: "http://example.com/feed"},
		{name: "https_private_ip_literal", profile: ProfileHTTPSJSONV1, endpoint: "https://192.168.0.1/api"},
		{name: "userinfo_rejected", profile: ProfileHTTPSJSONV1, endpoint: "https://user:pass@example.com/x"},
		{name: "loopback_ipv6_graphql", profile: ProfileGraphQLV1, endpoint: "https://[::1]/graphql"},
		{name: "fragment_rejected", profile: ProfileHTTPSJSONV1, endpoint: "https://example.com/api#frag"},
		{name: "unsupported_scheme_wss", profile: ProfileHTTPSJSONV1, endpoint: "wss://example.com/graphql"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := playlistWithDynamicEndpoint(tc.profile, tc.endpoint)
			_, err := p.ResolveDynamicQuery(context.Background(), nil, http.DefaultClient, nil)
			assertErrDynamicQueryEndpointPolicy(t, err)
		})
	}
}

func TestValidateDynamicQueryRequestURL(t *testing.T) {
	t.Parallel()

	t.Run("nil_opts_same_as_explicit_zero", func(t *testing.T) {
		t.Parallel()
		u, err := url.Parse("http://127.0.0.1/x")
		if err != nil {
			t.Fatal(err)
		}
		errNil := validateDynamicQueryRequestURL(context.Background(), u, nil)
		errZero := validateDynamicQueryRequestURL(context.Background(), u, &DynamicQueryFetchOptions{})
		assertErrDynamicQueryEndpointPolicy(t, errNil)
		assertErrDynamicQueryEndpointPolicy(t, errZero)
	})

	t.Run("nil_request_url", func(t *testing.T) {
		t.Parallel()
		err := validateDynamicQueryRequestURL(context.Background(), nil, nil)
		assertErrDynamicQueryEndpointPolicy(t, err)
	})

	cases := []struct {
		name    string
		rawURL  string
		url     *url.URL // if non-nil, used instead of parsing rawURL
		opts    *DynamicQueryFetchOptions
		wantErr bool
	}{
		{name: "relative_path_only", rawURL: "/only/path", opts: nil, wantErr: true},
		{name: "relative_no_scheme", rawURL: "//example.com/x", opts: nil, wantErr: true},
		{name: "https_empty_authority", rawURL: "https:///nohost", opts: nil, wantErr: true},
		{name: "fragment", rawURL: "https://example.com/path#frag", opts: nil, wantErr: true},
		{name: "ftp_scheme", rawURL: "ftp://example.com/pub", opts: nil, wantErr: true},
		{name: "file_scheme", rawURL: "file:///etc/passwd", opts: nil, wantErr: true},
		{name: "ws_scheme", rawURL: "ws://example.com/", opts: nil, wantErr: true},
		{name: "http_without_opt_in", rawURL: "http://1.1.1.1/x", opts: nil, wantErr: true},
		{name: "http_with_opt_in", rawURL: "http://1.1.1.1/x", opts: testDynamicQueryInsecure, wantErr: false},
		{name: "https_public_ipv4", rawURL: "https://1.1.1.1/x", opts: nil, wantErr: false},
		{name: "https_public_ipv4_with_port", rawURL: "https://1.1.1.1:443/x", opts: nil, wantErr: false},
		{name: "https_loopback_ipv4", rawURL: "https://127.0.0.1/x", opts: nil, wantErr: true},
		{name: "https_loopback_ipv4_with_insecure_opt", rawURL: "https://127.0.0.1/x", opts: testDynamicQueryInsecure, wantErr: false},
		{name: "https_rfc1918_10", rawURL: "https://10.0.0.1/x", opts: nil, wantErr: true},
		{name: "https_rfc1918_172", rawURL: "https://172.20.0.1/x", opts: nil, wantErr: true},
		{name: "https_link_local_169", rawURL: "https://169.254.1.1/x", opts: nil, wantErr: true},
		{name: "https_unspecified", rawURL: "https://0.0.0.0/x", opts: nil, wantErr: true},
		{name: "https_multicast_v4", rawURL: "https://224.0.0.1/x", opts: nil, wantErr: true},
		{name: "https_loopback_ipv6", rawURL: "https://[::1]/x", opts: nil, wantErr: true},
		{name: "https_ipv4_mapped_loopback", rawURL: "https://[::ffff:127.0.0.1]/x", opts: nil, wantErr: true},
		{name: "https_link_local_ipv6", rawURL: "https://[fe80::1]/x", opts: nil, wantErr: true},
		{name: "https_ula_ipv6", rawURL: "https://[fc00::1]/x", opts: nil, wantErr: true},
		{name: "userinfo_user_only", rawURL: "https://user@1.1.1.1/x", opts: nil, wantErr: true},
		{name: "scheme_path_without_host", rawURL: "", url: &url.URL{Scheme: "https", Path: "/x"}, opts: nil, wantErr: true},
		{name: "https_localhost_resolves_loopback", rawURL: "https://localhost/x", opts: nil, wantErr: true},
		{name: "http_localhost_with_insecure_opt", rawURL: "http://localhost/x", opts: testDynamicQueryInsecure, wantErr: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var u *url.URL
			var err error
			if tc.url != nil {
				u = tc.url
			} else {
				u, err = url.Parse(tc.rawURL)
				if err != nil {
					t.Fatal(err)
				}
			}
			err = validateDynamicQueryRequestURL(context.Background(), u, tc.opts)
			if tc.wantErr {
				assertErrDynamicQueryEndpointPolicy(t, err)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestResolveDynamicQuery_invalidJSONBody(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `not json`)
	}))
	t.Cleanup(srv.Close)

	p := &Playlist{
		DPVersion: "1.1.0",
		Title:     "t",
		Items:     []PlaylistItem{{Source: "https://s"}},
		DynamicQuery: &playlists.DynamicQuery{
			Profile:  ProfileHTTPSJSONV1,
			Endpoint: srv.URL,
			ResponseMapping: playlists.ResponseMapping{
				ItemsPath:  "items",
				ItemSchema: "dp1/1.1",
			},
		},
	}
	_, err := p.ResolveDynamicQuery(context.Background(), nil, srv.Client(), testDynamicQueryInsecure)
	if !errors.Is(err, ErrDynamicQueryResponse) {
		t.Fatalf("got %v", err)
	}
}

func TestResolveDynamicQuery_itemsPathNotArray(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"artworks":"not-array"}`)
	}))
	t.Cleanup(srv.Close)

	p := &Playlist{
		DPVersion: "1.1.0",
		Title:     "t",
		Items:     []PlaylistItem{{Source: "https://s"}},
		DynamicQuery: &playlists.DynamicQuery{
			Profile:  ProfileHTTPSJSONV1,
			Endpoint: srv.URL,
			ResponseMapping: playlists.ResponseMapping{
				ItemsPath:  "artworks",
				ItemSchema: "dp1/1.1",
			},
		},
	}
	_, err := p.ResolveDynamicQuery(context.Background(), nil, srv.Client(), testDynamicQueryInsecure)
	if !errors.Is(err, ErrDynamicQueryResponse) {
		t.Fatalf("got %v", err)
	}
}

func TestResolveDynamicQuery_itemsPathWrongType(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"a":{"b":1}}`)
	}))
	t.Cleanup(srv.Close)

	p := &Playlist{
		DPVersion: "1.1.0",
		Title:     "t",
		Items:     []PlaylistItem{{Source: "https://s"}},
		DynamicQuery: &playlists.DynamicQuery{
			Profile:  ProfileHTTPSJSONV1,
			Endpoint: srv.URL,
			ResponseMapping: playlists.ResponseMapping{
				ItemsPath:  "a.b",
				ItemSchema: "dp1/1.1",
			},
		},
	}
	_, err := p.ResolveDynamicQuery(context.Background(), nil, srv.Client(), testDynamicQueryInsecure)
	if !errors.Is(err, ErrDynamicQueryResponse) {
		t.Fatalf("got %v", err)
	}
}

func TestResolveDynamicQuery_graphQLEmptyErrorMessage(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"errors":[{"message":""}]}`)
	}))
	t.Cleanup(srv.Close)

	p := &Playlist{
		DPVersion: "1.1.0",
		Title:     "t",
		Items:     []PlaylistItem{{Source: "https://s"}},
		DynamicQuery: &playlists.DynamicQuery{
			Profile:  ProfileGraphQLV1,
			Endpoint: srv.URL,
			Query:    "",
			ResponseMapping: playlists.ResponseMapping{
				ItemsPath:  "data.x",
				ItemSchema: "dp1/1.1",
			},
		},
	}
	_, err := p.ResolveDynamicQuery(context.Background(), nil, srv.Client(), testDynamicQueryInsecure)
	if !errors.Is(err, ErrDynamicQueryResponse) || !strings.Contains(err.Error(), "graphql error") {
		t.Fatalf("got %v", err)
	}
}

func TestResolveDynamicQuery_graphQLInvalidJSON(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{`)
	}))
	t.Cleanup(srv.Close)

	p := &Playlist{
		DPVersion: "1.1.0",
		Title:     "t",
		Items:     []PlaylistItem{{Source: "https://s"}},
		DynamicQuery: &playlists.DynamicQuery{
			Profile:  ProfileGraphQLV1,
			Endpoint: srv.URL,
			Query:    "",
			ResponseMapping: playlists.ResponseMapping{
				ItemsPath:  "data",
				ItemSchema: "dp1/1.1",
			},
		},
	}
	_, err := p.ResolveDynamicQuery(context.Background(), nil, srv.Client(), testDynamicQueryInsecure)
	if !errors.Is(err, ErrDynamicQueryResponse) {
		t.Fatalf("got %v", err)
	}
}

func TestResolveDynamicQuery_itemMapNonObjectElement(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"rows":[1,2]}`)
	}))
	t.Cleanup(srv.Close)

	p := &Playlist{
		DPVersion: "1.1.0",
		Title:     "t",
		Items:     []PlaylistItem{{Source: "https://s"}},
		DynamicQuery: &playlists.DynamicQuery{
			Profile:  ProfileHTTPSJSONV1,
			Endpoint: srv.URL,
			ResponseMapping: playlists.ResponseMapping{
				ItemsPath: "rows",
				ItemMap: map[string]string{
					"source": "url",
				},
				ItemSchema: "dp1/1.1",
			},
		},
	}
	opts, discarded := recordDiscards()
	out, err := p.ResolveDynamicQuery(context.Background(), nil, srv.Client(), opts)
	assertDiscarded(t, out, err, *discarded)
}

func TestResolveDynamicQuery_jsonUnmarshalItemFails(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Valid JSON for schema validation path but struct decode can still fail on unexpected types
		// if we bypass — use extreme value; playlist item expects object. Large number as item fails unmarshal into struct.
		_, _ = io.WriteString(w, `{"items":[null]}`)
	}))
	t.Cleanup(srv.Close)

	p := &Playlist{
		DPVersion: "1.1.0",
		Title:     "t",
		Items:     []PlaylistItem{{Source: "https://s"}},
		DynamicQuery: &playlists.DynamicQuery{
			Profile:  ProfileHTTPSJSONV1,
			Endpoint: srv.URL,
			ResponseMapping: playlists.ResponseMapping{
				ItemsPath:  "items",
				ItemSchema: "dp1/1.1",
			},
		},
	}
	opts, discarded := recordDiscards()
	out, err := p.ResolveDynamicQuery(context.Background(), nil, srv.Client(), opts)
	assertDiscarded(t, out, err, *discarded)
}

func TestResolveDynamicQuery_clonePlaylistBranches(t *testing.T) {
	t.Parallel()
	dur := 1.0
	margin := json.RawMessage(`"5%"`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"items":[{"id":"385f79b6-a45f-4c1c-8080-e93a192adccc","title":"Z","source":"https://z"}]}`)
	}))
	t.Cleanup(srv.Close)

	orig := &Playlist{
		DPVersion: "1.1.0",
		Title:     "orig",
		Defaults: &Defaults{
			Display: &DisplayPrefs{
				Scaling: "fit",
				Margin:  margin,
			},
			License:  "MIT",
			Duration: &dur,
		},
		Items: []PlaylistItem{
			{
				Source:         "https://static",
				DisplayAt:      strPtr("2026-07-21T00:00:00Z"),
				Override:       json.RawMessage(`{"display":{"scaling":"fill"}}`),
				InlineManifest: json.RawMessage(`{"refVersion":"0.1.0","id":"r","created":"2026-07-28T00:00:00Z","locale":"en"}`),
				ContentRating:  ratingPtr(contentrating.RatingMature),
				ContentReasons: &[]string{"nudity"},
			},
		},
		Signatures: []Signature{{Alg: AlgEd25519, Kid: "k", Ts: "t", PayloadHash: "h", Role: RoleCurator, Sig: "s"}},
		Curators:   []identity.Entity{{Name: "n", Key: "did:key:x"}},
		DynamicQuery: &playlists.DynamicQuery{
			Profile:  ProfileHTTPSJSONV1,
			Endpoint: srv.URL,
			Headers:  map[string]string{"X-Test": "1"},
			ResponseMapping: playlists.ResponseMapping{
				ItemsPath:  "items",
				ItemSchema: "dp1/1.1",
				ItemMap:    map[string]string{"title": "title"},
			},
		},
	}
	out, err := orig.ResolveDynamicQuery(context.Background(), nil, srv.Client(), testDynamicQueryInsecure)
	if err != nil {
		t.Fatal(err)
	}
	if out == orig {
		t.Fatal("expected distinct playlist pointer")
	}
	if out.Defaults == orig.Defaults || out.Defaults.Display == orig.Defaults.Display {
		t.Fatal("expected cloned defaults")
	}
	if out.Items[0].DisplayAt == nil || orig.Items[0].DisplayAt == nil {
		t.Fatal("expected displayAt on static item")
	}
	if out.Items[0].DisplayAt == orig.Items[0].DisplayAt {
		t.Fatal("expected cloned item displayAt pointer")
	}
	*out.Items[0].DisplayAt = "2099-01-01T00:00:00Z"
	if *orig.Items[0].DisplayAt != "2026-07-21T00:00:00Z" {
		t.Fatal("mutating cloned displayAt must not change original")
	}
	// Content-rating fields are pointers, so a shallow copy would let a consumer's policy pass
	// rewrite the rating on the playlist it was handed.
	if out.Items[0].ContentRating == nil || out.Items[0].ContentRating == orig.Items[0].ContentRating {
		t.Fatal("expected cloned item contentRating pointer")
	}
	*out.Items[0].ContentRating = contentrating.RatingGeneral
	if *orig.Items[0].ContentRating != contentrating.RatingMature {
		t.Fatal("mutating cloned contentRating must not change original")
	}
	if out.Items[0].ContentReasons == nil || out.Items[0].ContentReasons == orig.Items[0].ContentReasons {
		t.Fatal("expected cloned item contentReasons pointer")
	}
	(*out.Items[0].ContentReasons)[0] = "flashing imagery"
	if (*orig.Items[0].ContentReasons)[0] != "nudity" {
		t.Fatal("mutating cloned contentReasons must not change original")
	}
	if len(out.Signatures) != len(orig.Signatures) || &out.Signatures[0] == &orig.Signatures[0] {
		t.Fatal("expected cloned signatures slice")
	}
	if len(out.Curators) != len(orig.Curators) || &out.Curators[0] == &orig.Curators[0] {
		t.Fatal("expected cloned curators")
	}
	if out.DynamicQuery == orig.DynamicQuery || out.DynamicQuery.Headers["X-Test"] != "1" {
		t.Fatal("expected cloned dynamicQuery")
	}
	// Both raw-JSON fields must have distinct backing arrays: they carry spare capacity, so an
	// append through the clone would otherwise land in the receiver's buffer.
	if len(orig.Items[0].Override) > 0 {
		if &out.Items[0].Override[0] == &orig.Items[0].Override[0] {
			t.Fatal("expected cloned item override buffer")
		}
	}
	if len(orig.Items[0].InlineManifest) > 0 {
		if &out.Items[0].InlineManifest[0] == &orig.Items[0].InlineManifest[0] {
			t.Fatal("expected cloned item inlineManifest buffer")
		}
	}
	if len(out.Items) != 2 {
		t.Fatalf("items %+v", out.Items)
	}
}

// TestResolveDynamicQuery_cloneIndependenceForEntityFields covers the fields dp1#55 added
// to the cloned types: Playlist.Links, and the nested Addresses/Avatar/Biographies/Links
// an Entity (a curator, or a link's author) now carries. ResolveDynamicQuery documents
// that the receiver is not modified; before these were cloned, the returned playlist
// shared their backing arrays with it, so a caller resolving one cached playlist per
// request could corrupt the other's data with an ordinary append — silently, no error.
//
// Every assertion compares element addresses rather than values: equal values are what a
// correct clone and an aliasing one both produce, so only identity distinguishes them.
func TestResolveDynamicQuery_cloneIndependenceForEntityFields(t *testing.T) {
	t.Parallel()
	w, h := 64, 64
	orig := &Playlist{
		DPVersion: "1.1.0",
		Title:     "t",
		Items:     []PlaylistItem{{Source: "https://static"}},
		Curators: []identity.Entity{{
			Name:        "C",
			Addresses:   []string{"0xabc"},
			Avatar:      &identity.Thumbnail{URI: "https://a.example/c.jpg", W: &w, H: &h},
			Biographies: []identity.Biography{{Text: "bio"}},
			Links:       []identity.Link{{Type: identity.LinkTypeWebsite, URL: "https://c.example"}},
		}},
		Links: []identity.Link{{
			Type:      identity.LinkTypeArticle,
			URL:       "https://press.example/piece",
			Thumbnail: &identity.Thumbnail{URI: "https://press.example/cover.jpg", W: &w},
			Authors:   []identity.Entity{{Name: "A Critic", Addresses: []string{"0xdef"}}},
		}},
	}
	out, err := orig.ResolveDynamicQuery(context.Background(), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	if &out.Links[0] == &orig.Links[0] {
		t.Fatal("expected cloned links slice")
	}
	if out.Links[0].Thumbnail == orig.Links[0].Thumbnail {
		t.Fatal("expected cloned link thumbnail pointer")
	}
	if out.Links[0].Thumbnail.W == orig.Links[0].Thumbnail.W {
		t.Fatal("expected cloned link thumbnail width pointer")
	}
	// A link's authors are entities in their own right, so the recursion must reach them.
	if &out.Links[0].Authors[0] == &orig.Links[0].Authors[0] {
		t.Fatal("expected cloned link authors slice")
	}
	if &out.Links[0].Authors[0].Addresses[0] == &orig.Links[0].Authors[0].Addresses[0] {
		t.Fatal("expected cloned link author addresses")
	}

	oc, cc := &orig.Curators[0], &out.Curators[0]
	if oc == cc {
		t.Fatal("expected cloned curators slice")
	}
	if &cc.Addresses[0] == &oc.Addresses[0] {
		t.Fatal("expected cloned curator addresses")
	}
	if cc.Avatar == oc.Avatar || cc.Avatar.W == oc.Avatar.W || cc.Avatar.H == oc.Avatar.H {
		t.Fatal("expected cloned curator avatar and its dimension pointers")
	}
	if &cc.Biographies[0] == &oc.Biographies[0] {
		t.Fatal("expected cloned curator biographies")
	}
	if &cc.Links[0] == &oc.Links[0] {
		t.Fatal("expected cloned curator links")
	}

	// The failure the addresses above stand in for: an append through one document
	// writing into the other's array.
	cc.Addresses = append(cc.Addresses, "0x999")
	oc.Addresses = append(oc.Addresses, "0x111")
	if cc.Addresses[1] != "0x999" {
		t.Fatalf("clone and receiver share a backing array: %+v", cc.Addresses)
	}

	// A nil slice must stay nil: clonePlaylist's output is re-marshaled and re-signed,
	// and nil versus present-empty is a difference the JCS payload carries.
	bare := &Playlist{DPVersion: "1.1.0", Title: "t", Items: []PlaylistItem{{Source: "https://s"}}}
	bareOut, err := bare.ResolveDynamicQuery(context.Background(), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if bareOut.Links != nil || bareOut.Curators != nil {
		t.Fatalf("absent links/curators must stay nil: %+v %+v", bareOut.Links, bareOut.Curators)
	}
}

// A present-empty contentReasons must survive resolve + re-serialize as `[]`, not `null`.
// clonePlaylist runs on every ResolveDynamicQuery call including the no-dynamicQuery path, so a
// clone that collapsed present-empty to nil would turn a valid rated playlist into one the
// extension schema rejects, and would change the signed JCS payload on the way through.
func TestResolveDynamicQuery_clonePreservesPresentEmptyContentReasons(t *testing.T) {
	t.Parallel()
	orig := &Playlist{
		DPVersion: "1.1.0",
		Title:     "t",
		Items: []PlaylistItem{{
			Source:         "https://static",
			ContentRating:  ratingPtr(contentrating.RatingGeneral),
			ContentReasons: &[]string{},
		}},
	}
	out, err := orig.ResolveDynamicQuery(context.Background(), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if out.Items[0].ContentReasons == nil {
		t.Fatal("expected contentReasons to stay present")
	}
	if *out.Items[0].ContentReasons == nil {
		t.Fatal("expected a non-nil empty slice, not a pointer to nil")
	}
	if len(*out.Items[0].ContentReasons) != 0 {
		t.Fatalf("reasons: %+v", *out.Items[0].ContentReasons)
	}
	encoded, err := json.Marshal(out.Items[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"contentReasons":[]`) {
		t.Fatalf("want contentReasons:[] in %s", encoded)
	}
	if err := validate.PlaylistItemWithPlaylistsAndContentRatingExtensions(encoded); err != nil {
		t.Fatalf("re-serialized item must stay schema-valid: %v", err)
	}
}

func TestResolveDynamicQuery_httpsJSONPost(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method %s", r.Method)
		}
		b, _ := io.ReadAll(r.Body)
		if string(b) != `{"filter":"a"}` {
			t.Errorf("body %q", b)
		}
		_, _ = io.WriteString(w, `{"items":[{"id":"385f79b6-a45f-4c1c-8080-e93a192adccc","title":"P","source":"https://p"}]}`)
	}))
	t.Cleanup(srv.Close)

	p := &Playlist{
		DPVersion: "1.1.0",
		Title:     "t",
		Items:     []PlaylistItem{{Source: "https://first"}},
		DynamicQuery: &playlists.DynamicQuery{
			Profile:  ProfileHTTPSJSONV1,
			Endpoint: srv.URL,
			Method:   http.MethodPost,
			Query:    `{"filter":"{{f}}"}`,
			ResponseMapping: playlists.ResponseMapping{
				ItemsPath:  "items",
				ItemSchema: "dp1/1.1",
			},
		},
	}
	out, err := p.ResolveDynamicQuery(context.Background(), HydrationParams{"f": "a"}, srv.Client(), testDynamicQueryInsecure)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Items) != 2 || out.Items[1].Title != "P" {
		t.Fatalf("%+v", out.Items)
	}
}

// §4.5.1 names inlineManifest among the fields the item overlay checks on dynamicQuery
// acceptance, so a manifest arriving from an indexer is validated and decoded exactly like one
// written into the static items list.
func TestResolveDynamicQuery_inlineManifest(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{
  "items":[
    {"source":"https://dyn.example/a","inlineManifest":{
      "refVersion":"0.1.0","id":"ref-dyn","created":"2026-07-28T00:00:00Z","locale":"en",
      "metadata":{"title":"Dyn","thumbnails":{"default":{"uri":"https://dyn.example/t.png"}}}}},
    {"source":"https://dyn.example/b"}
  ]
}`)
	}))
	t.Cleanup(srv.Close)

	p := &Playlist{
		DPVersion: "1.1.0",
		Title:     "t",
		Items:     []PlaylistItem{{Source: "https://static.example/a"}},
		DynamicQuery: &playlists.DynamicQuery{
			Profile:  ProfileHTTPSJSONV1,
			Endpoint: srv.URL,
			ResponseMapping: playlists.ResponseMapping{
				ItemsPath:  "items",
				ItemSchema: "dp1/1.1",
			},
		},
	}
	out, err := p.ResolveDynamicQuery(context.Background(), nil, srv.Client(), testDynamicQueryInsecure)
	if err != nil {
		t.Fatal(err)
	}
	im, err := out.Items[1].ParseInlineManifest()
	if err != nil {
		t.Fatal(err)
	}
	if im == nil || im.ID != "ref-dyn" || im.Metadata.Title != "Dyn" {
		t.Fatalf("dynamic inlineManifest dropped: %+v", im)
	}
	if th := im.Metadata.Thumbnails["default"]; th.W != nil || th.H != nil {
		t.Fatalf("absent thumbnail dimensions became %v/%v", th.W, th.H)
	}
	if out.Items[2].InlineManifest != nil {
		t.Fatalf("item without inlineManifest got %+v", out.Items[2].InlineManifest)
	}
}

func TestResolveDynamicQuery_malformedInlineManifestFailsValidation(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		body string
	}{
		{name: "missing_locale", body: `{"items":[{"source":"https://dyn.example/a",
			"inlineManifest":{"refVersion":"0.1.0","id":"r","created":"2026-07-28T00:00:00Z"}}]}`},
		{name: "zero_width_thumbnail", body: `{"items":[{"source":"https://dyn.example/a",
			"inlineManifest":{"refVersion":"0.1.0","id":"r","created":"2026-07-28T00:00:00Z","locale":"en",
			"metadata":{"thumbnails":{"default":{"uri":"https://dyn.example/t.png","w":0}}}}}]}`},
		{name: "not_an_object", body: `{"items":[{"source":"https://dyn.example/a",
			"inlineManifest":"https://dyn.example/manifest.json"}]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, tc.body)
			}))
			t.Cleanup(srv.Close)
			p := &Playlist{
				DPVersion: "1.1.0",
				Title:     "t",
				Items:     []PlaylistItem{{Source: "https://static.example/a"}},
				DynamicQuery: &playlists.DynamicQuery{
					Profile:  ProfileHTTPSJSONV1,
					Endpoint: srv.URL,
					ResponseMapping: playlists.ResponseMapping{
						ItemsPath:  "items",
						ItemSchema: "dp1/1.1",
					},
				},
			}
			opts, discarded := recordDiscards()
			out, err := p.ResolveDynamicQuery(context.Background(), nil, srv.Client(), opts)
			assertDiscarded(t, out, err, *discarded, validate.ErrValidation)
		})
	}
}

// The dynamic-query path validates each mapped item and then decodes it, so it inherits the same
// exact-key requirement: a case-variant member must not become the rating the consumer acts on.
// An indexer response is the least trusted input in the SDK, which is where this matters most.
func TestDynamicQueryContentRatingIgnoresCaseVariantMembers(t *testing.T) {
	t.Parallel()
	dq := &playlists.DynamicQuery{
		Profile: ProfileHTTPSJSONV1,
		ResponseMapping: playlists.ResponseMapping{
			ItemsPath:  "items",
			ItemSchema: "dp1/1.1",
		},
	}
	for _, tc := range []struct {
		name string
		item string
		want string // "" means the rating must be absent
	}{
		{"exact wins", `{"source":"https://a","contentRating":"mature","ContentRating":"general"}`, "mature"},
		{"capitalized alone", `{"source":"https://a","ContentRating":"general"}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			items, err := playlistItemsFromDynamicQueryBody([]byte(`{"items":[`+tc.item+`]}`), dq, nil)
			if err != nil {
				t.Fatal(err)
			}
			got := items[0].ContentRating
			if tc.want == "" {
				if got != nil {
					t.Fatalf("want no rating, got %q", *got)
				}
				return
			}
			if got == nil || string(*got) != tc.want {
				t.Fatalf("want %q, got %v", tc.want, got)
			}
		})
	}
}

// Playlists extension §4.6.2: one bad item costs only itself. Covers all three discard
// sites' shared path, response order, the reported index and the all-invalid case.
func TestDynamicQueryDiscardsInvalidItems(t *testing.T) {
	t.Parallel()
	dq := &playlists.DynamicQuery{
		Profile: ProfileHTTPSJSONV1,
		ResponseMapping: playlists.ResponseMapping{
			ItemsPath:  "items",
			ItemSchema: "dp1/1.1",
			ItemMap:    map[string]string{"source": "url"},
		},
	}
	var indexes []int
	opts := &DynamicQueryFetchOptions{OnInvalidItem: func(i int, err error) {
		if !errors.Is(err, ErrDynamicQueryItemInvalid) {
			t.Errorf("item %d: %v", i, err)
		}
		indexes = append(indexes, i)
	}}
	body := `{"items":[{"url":"https://a"},7,null,{"url":"not a uri"},{"url":"https://b"}]}`
	items, err := playlistItemsFromDynamicQueryBody([]byte(body), dq, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].Source != "https://a" || items[1].Source != "https://b" {
		t.Fatalf("items: %+v", items)
	}
	if fmt.Sprint(indexes) != "[1 2 3]" {
		t.Fatalf("reported %v", indexes)
	}
	// nil options log instead; an all-invalid response is an empty list, not an error.
	items, err = playlistItemsFromDynamicQueryBody([]byte(`{"items":[7]}`), dq, nil)
	if err != nil || len(items) != 0 {
		t.Fatalf("items %+v err %v", items, err)
	}
}

// A number float64 cannot hold is one item's problem, not the response's, whether it sits
// in a mapped member, a nested one, or outside the items altogether. Trailing data after
// the response is still bad JSON, and numbers reach the item as written.
func TestDynamicQueryNumberLiterals(t *testing.T) {
	t.Parallel()
	dq := &playlists.DynamicQuery{
		Profile: ProfileHTTPSJSONV1,
		ResponseMapping: playlists.ResponseMapping{
			ItemsPath:  "items",
			ItemSchema: "dp1/1.1",
		},
	}
	var indexes []int
	opts := &DynamicQueryFetchOptions{OnInvalidItem: func(i int, _ error) { indexes = append(indexes, i) }}
	body := `{"total":1e309,"items":[{"source":"https://a"},{"source":1e309},` +
		`{"source":"https://x","duration":1e309},{"source":"https://b","override":{"n":9007199254740993}}]}`
	items, err := playlistItemsFromDynamicQueryBody([]byte(body), dq, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].Source != "https://a" || items[1].Source != "https://b" {
		t.Fatalf("items: %+v", items)
	}
	if fmt.Sprint(indexes) != "[1 2]" {
		t.Fatalf("reported %v", indexes)
	}
	if got := string(items[1].Override); got != `{"n":9007199254740993}` {
		t.Fatalf("override rounded: %s", got)
	}

	for _, trailing := range []string{`{}`, `]`, `x`, `,`} {
		_, err := playlistItemsFromDynamicQueryBody([]byte(`{"items":[]}`+trailing), dq, nil)
		if !errors.Is(err, ErrDynamicQueryResponse) {
			t.Errorf("trailing %q: %v", trailing, err)
		}
	}
}

// Playlists extension §4.4: every {{...}} template is replaced before the request, and a query
// holding one that cannot be resolved is skipped. A template the SDK does not recognize is
// unresolved, not literal text.
func TestHydrateDynamicQueryString_templates(t *testing.T) {
	t.Parallel()
	params := HydrationParams{"limit": "20", "viewer_address": "tz1abc"}
	tests := []struct {
		name  string
		query string
		want  string // empty: the query must be refused
	}{
		{name: "spaces inside braces", query: "limit={{ limit }}"},
		{name: "hyphenated name", query: "owner={{viewer-address}}"},
		{name: "nested braces", query: "limit={{{{limit}}}}"},
		{name: "extra opening brace", query: "limit={{{limit}}"},
		{name: "empty template", query: "limit={{}}"},
		{name: "newline inside braces", query: "limit={{limit\n}}"},
		{name: "one good one bad", query: "limit={{limit}}&owner={{viewer-address}}"},
		{name: "unknown name", query: "chain={{chain}}"},
		{name: "adjacent templates", query: "{{limit}}{{limit}}", want: "2020"},
		{name: "template closing a JSON body", query: `{"filter":{"limit":{{limit}}}}`, want: `{"filter":{"limit":20}}`},
		{name: "nested JSON without templates", query: `{"a":{"b":1}}`, want: `{"a":{"b":1}}`},
		{name: "unclosed braces are not a template", query: "q={{limit", want: "q={{limit"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := HydrateDynamicQueryString(tt.query, params)
			if tt.want == "" {
				if !errors.Is(err, ErrDynamicQueryHydration) || got != "" {
					t.Fatalf("got %q, %v; want ErrDynamicQueryHydration", got, err)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("got %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestResolveDynamicQuery_unresolvedTemplateSendsNothing(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	t.Cleanup(srv.Close)
	p := &Playlist{
		Items: []PlaylistItem{{Source: "https://s"}},
		DynamicQuery: &playlists.DynamicQuery{
			Profile:         ProfileGraphQLV1,
			Endpoint:        srv.URL,
			Query:           "query { works(limit: {{ limit }}) { source } }",
			ResponseMapping: playlists.ResponseMapping{ItemsPath: "data.works", ItemSchema: "dp1/1.1"},
		},
	}
	_, err := p.ResolveDynamicQuery(context.Background(), HydrationParams{"limit": "20"}, srv.Client(),
		&DynamicQueryFetchOptions{AllowInsecureHTTP: true})
	if !errors.Is(err, ErrDynamicQueryHydration) {
		t.Fatalf("got %v", err)
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("endpoint was called %d times", n)
	}
	// The caller still has the static content to show.
	if len(p.Items) != 1 || p.Items[0].Source != "https://s" {
		t.Fatalf("static items changed: %+v", p.Items)
	}
}
