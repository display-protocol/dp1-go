package playlist

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/Masterminds/semver/v3"
)

// This file holds the helpers DP-1 v1.2.0 §6 "Network" calls for. They exist so that no
// consumer of this SDK has to decide for itself what a contract without a chainId means:
// before v1.2.0 every implementation filled that gap the same wrong way, by reading the
// family "evm" as Ethereum mainnet (dp1#69). Nothing here defaults a network.

// caip2 is the CAIP-2 chain id grammar, the same pattern the schema's $defs/ChainId carries.
var caip2 = regexp.MustCompile(`^[-a-z0-9]{3,8}:[-_a-zA-Z0-9]{1,32}$`)

// ParseChainID splits a CAIP-2 chain id ("eip155:42161") into its namespace ("eip155") and
// reference ("42161"). It checks the CAIP-2 grammar only. Agreement between the namespace and
// a contract's chain family is a schema rule, enforced when the document is validated.
func ParseChainID(s string) (namespace, reference string, err error) {
	if !caip2.MatchString(s) {
		return "", "", fmt.Errorf("dp1: %q is not a CAIP-2 chain id", s)
	}
	namespace, reference, _ = strings.Cut(s, ":")
	return namespace, reference, nil
}

// Network returns the CAIP-2 id of the network the contract is on, and whether the document
// states one. When ok is false the network is unspecified (DP-1 §6): the caller must not
// treat the contract as being on Ethereum mainnet. It may try "eip155:1" as a legacy
// heuristic, must treat the result as unverified, and must not record "eip155:1" as the
// item's network in an identity, a cache key or a document it writes.
//
// A nil receiver reports unspecified, so the result of a missing contract reads the same way.
func (c *ProvenanceContract) Network() (chainID string, ok bool) {
	if c == nil || c.ChainID == "" {
		return "", false
	}
	return c.ChainID, true
}

// TokenKey returns the identity of the token the contract block names, as
// "<chainId>:<address>:<tokenId>", and false when any of the three is missing. A token is
// identified by all three (DP-1 §6): the same address can hold a different contract on
// another network, so there is deliberately no key for a contract without a chainId.
//
// EVM addresses are lowercased, because they compare case-insensitively; other families'
// addresses are case-sensitive and kept as written.
func (c *ProvenanceContract) TokenKey() (string, bool) {
	chainID, ok := c.Network()
	if !ok || c.Address == "" || c.TokenID == "" {
		return "", false
	}
	addr := c.Address
	if c.Chain == ChainEVM {
		addr = strings.ToLower(addr)
	}
	return chainID + ":" + addr + ":" + c.TokenID, true
}

// ChainIDFinding is one item that breaks the v1.2.0 producer rule; see [CheckChainIDs].
type ChainIDFinding struct {
	// Index is the item's position in Playlist.Items.
	Index int
	// ItemID is the item's id, empty when it has none.
	ItemID string
	// Reason says what is missing, for a human.
	Reason string
}

// chainIDRequiredFrom is the first dpVersion whose documents must name their EVM networks.
var chainIDRequiredFrom = semver.MustParse("1.2.0")

// CheckChainIDs reports the items that break the DP-1 §6 producer rule: a document declaring
// dpVersion 1.2.0 or later must carry chainId on every contract whose chain is "evm" and whose
// provenance type is onChain or seriesRegistry.
//
// The JSON Schema cannot check this, because a PlaylistItem is also validated on its own (a
// dynamicQuery response), where no dpVersion is in view; so ParseAndValidatePlaylist accepts a
// document this function flags. A producer calls it before signing. A service that wants to
// refuse non-conforming documents calls it after validation.
//
// Pass a playlist from one of the dp1.ParseAndValidatePlaylist* entrypoints. They read
// dpVersion, items and every provenance member by exact JSON key, so the result reflects the
// validated document. A plain json.Unmarshal into Playlist reads the top-level dpVersion and
// items case-insensitively (see Playlist.Visibility for why Playlist has no UnmarshalJSON), so
// an unknown "DPVersion" member could change the outcome.
//
// It returns nil for a document declaring an earlier dpVersion, where the rule does not bind,
// and an error only when dpVersion is not a semantic version.
func CheckChainIDs(p *Playlist) ([]ChainIDFinding, error) {
	v, err := semver.NewVersion(p.DPVersion)
	if err != nil {
		return nil, fmt.Errorf("dp1: dpVersion %q: %w", p.DPVersion, err)
	}
	if v.LessThan(chainIDRequiredFrom) {
		return nil, nil
	}
	var out []ChainIDFinding
	for i, it := range p.Items {
		pr := it.Provenance
		if pr == nil || pr.Contract == nil || pr.Contract.Chain != ChainEVM {
			continue
		}
		if pr.Type != ProvenanceOnChain && pr.Type != ProvenanceSeriesRegistry {
			continue
		}
		if _, ok := pr.Contract.Network(); !ok {
			out = append(out, ChainIDFinding{
				Index:  i,
				ItemID: it.ID,
				Reason: `provenance.contract has chain "evm" and no chainId; dpVersion ` + p.DPVersion + " requires one",
			})
		}
	}
	return out, nil
}
