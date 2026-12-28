// Package ijson refuses the input RFC 8785 refuses: JSON that is not I-JSON (RFC 7493).
//
// DP-1 §7.1 signs the JCS form of a document, and RFC 8785 §3.1 requires I-JSON input. Go's
// decoders do not enforce it: a repeated member name resolves to the last one, and a byte that
// is not UTF-8 or an unpaired surrogate escape becomes U+FFFD. Either way two readers can see
// different values under one signature.
package ijson

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"

	gwjcs "github.com/gowebpki/jcs"
)

var (
	// ErrInvalidUTF8 reports input that is not UTF-8.
	ErrInvalidUTF8 = errors.New("dp1: invalid UTF-8 in JSON")
	// ErrDuplicateName reports an object, at any depth, that repeats a member name.
	ErrDuplicateName = errors.New("dp1: duplicate member name in JSON")
	// ErrLoneSurrogate reports a \u escape for half of a surrogate pair.
	ErrLoneSurrogate = errors.New("dp1: lone surrogate in JSON string")
)

// Check returns nil when data is one JSON value in I-JSON form. Text that is not JSON at all
// returns encoding/json's own error.
func Check(data []byte) error {
	if !utf8.Valid(data) {
		return ErrInvalidUTF8
	}
	if !json.Valid(data) {
		var v json.RawMessage
		return json.Unmarshal(data, &v) // for its *json.SyntaxError
	}
	// data is valid JSON from here on, so no bounds or syntax checks are repeated.
	// The names of every open object share one stack, sorted and compared when the object
	// closes: this runs on every verification, so it does not build a map per object.
	var (
		names [][]byte
		open  []container
	)
	expectName := false
	for i := 0; i < len(data); i++ {
		switch data[i] {
		case '"':
			end, escaped, err := scanString(data, i)
			if err != nil {
				return err
			}
			if expectName {
				name := data[i+1 : end]
				// Compare decoded names: "a" and "\u0061" are one member.
				if escaped {
					var decoded string
					if err := json.Unmarshal(data[i:end+1], &decoded); err != nil {
						return err
					}
					name = []byte(decoded)
				}
				names = append(names, name)
				expectName = false
			}
			i = end
		case '{':
			open = append(open, container{object: true, start: len(names)})
			expectName = true
		case '[':
			open = append(open, container{start: len(names)})
			expectName = false
		case '}', ']':
			start := open[len(open)-1].start
			members := names[start:]
			slices.SortFunc(members, bytes.Compare)
			for j := 1; j < len(members); j++ {
				if bytes.Equal(members[j-1], members[j]) {
					return fmt.Errorf("%w: %q", ErrDuplicateName, members[j])
				}
			}
			names = names[:start]
			open = open[:len(open)-1]
			expectName = false
		case ',':
			expectName = open[len(open)-1].object
		}
	}
	return nil
}

// Canonicalize is the RFC 8785 transform of a document that [Check] has accepted, or of a part
// of one. It does not repeat the check; anything else goes through package jcs.
func Canonicalize(checked []byte) ([]byte, error) {
	return gwjcs.Transform(checked)
}

type container struct {
	object bool
	start  int // of its names on the shared stack
}

// scanString returns the index of the quote that closes the string opening at i, and whether
// the string holds an escape.
func scanString(data []byte, i int) (end int, escaped bool, err error) {
	for i++; data[i] != '"'; i++ {
		if data[i] != '\\' {
			continue
		}
		escaped = true
		i++
		if data[i] != 'u' {
			continue
		}
		r := hex4(data[i+1:])
		i += 4
		if !utf16.IsSurrogate(r) {
			continue
		}
		// Only a high half followed at once by a low half names a character.
		if data[i+1] != '\\' || data[i+2] != 'u' || utf16.DecodeRune(r, hex4(data[i+3:])) == utf8.RuneError {
			return 0, false, ErrLoneSurrogate
		}
		i += 6
	}
	return i, escaped, nil
}

func hex4(b []byte) rune {
	n, _ := strconv.ParseUint(string(b[:4]), 16, 16) // json.Valid has checked the digits
	return rune(n)
}
