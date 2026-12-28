// Package jcs exposes RFC 8785 JSON Canonicalization for DP-1 signing payloads.
package jcs

import (
	"github.com/display-protocol/dp1-go/internal/ijson"
)

// Transform returns the canonical UTF-8 JSON form of the input document.
//
// As RFC 8785 requires, the input must be I-JSON: a member name repeated in any object, a byte
// that is not UTF-8 or an unpaired surrogate escape is an error.
func Transform(json []byte) ([]byte, error) {
	if err := ijson.Check(json); err != nil {
		return nil, err
	}
	return ijson.Canonicalize(json)
}
