package dp1

import "testing"

// decodePlaylist runs after schema validation, which rejects these shapes, so the entrypoints
// never reach its error returns. They still have to fail rather than decode a wrong value.
func TestDecodePlaylist_exactKeyErrors(t *testing.T) {
	t.Parallel()
	for name, in := range map[string]string{
		"not json":        `{`,
		"dpVersion type":  `{"dpVersion":1,"items":[]}`,
		"items type":      `{"dpVersion":"1.2.0","items":{}}`,
		"item provenance": `{"dpVersion":"1.2.0","items":[{"provenance":{"contract":{"chainId":1}}}]}`,
	} {
		if _, err := decodePlaylist([]byte(in)); err == nil {
			t.Errorf("%s: decoded", name)
		}
	}
	p, err := decodePlaylist([]byte(`{"title":"x"}`))
	if err != nil || p.DPVersion != "" || p.Items != nil {
		t.Fatalf("absent members: %+v %v", p, err)
	}
}
