package playlist

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/display-protocol/dp1-go/extension/playlists"
	"github.com/display-protocol/dp1-go/internal/ijson"
)

// Go randomizes map order, so each case runs often enough to meet every order.
func TestApplyItemMap_overlappingNames(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, in, want string
		itemMap        map[string]string
	}{
		{"swap", `{"title":"s","source":"t"}`, `{"title":"t","source":"s"}`,
			map[string]string{"title": "source", "source": "title"}},
		{"cycle", `{"a":1,"b":2,"c":3}`, `{"a":2,"b":3,"c":1}`,
			map[string]string{"a": "b", "b": "c", "c": "a"}},
		{"chain", `{"name":"n","title":"old"}`, `{"title":"n","slug":"old"}`,
			map[string]string{"title": "name", "slug": "title"}},
		{"one source twice", `{"name":"n"}`, `{"title":"n","slug":"n"}`,
			map[string]string{"title": "name", "slug": "name"}},
		{"identity", `{"title":"n"}`, `{"title":"n"}`, map[string]string{"title": "title"}},
		{"missing source", `{"title":"n"}`, `{"title":"n"}`, map[string]string{"title": "name"}},
	} {
		for range 200 {
			got, err := applyItemMap(json.RawMessage(tc.in), tc.itemMap)
			if err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			var g, w map[string]any
			if err := json.Unmarshal(got, &g); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(tc.want), &w); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(g, w) {
				t.Fatalf("%s: got %s, want %s", tc.name, got, tc.want)
			}
		}
	}
}

func TestExtractDynamicItems_invalidUTF8(t *testing.T) {
	t.Parallel()
	_, err := extractDynamicItems([]byte("{\"items\":[{\"title\":\"\xff\"}]}"), ProfileHTTPSJSONV1,
		playlists.ResponseMapping{ItemsPath: "items"})
	if !errors.Is(err, ErrDynamicQueryResponse) || !errors.Is(err, ijson.ErrInvalidUTF8) {
		t.Fatalf("got %v", err)
	}
}
