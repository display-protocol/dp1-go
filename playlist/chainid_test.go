package playlist

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseChainID(t *testing.T) {
	t.Parallel()
	ns, ref, err := ParseChainID("eip155:42161")
	if err != nil || ns != "eip155" || ref != "42161" {
		t.Fatalf("got %q %q %v", ns, ref, err)
	}
	if ns, ref, err = ParseChainID("tezos:NetXdQprcVkpaWU"); err != nil || ns != "tezos" || ref != "NetXdQprcVkpaWU" {
		t.Fatalf("got %q %q %v", ns, ref, err)
	}
	for _, bad := range []string{"", "42161", "eip155:", ":1", "EIP155:1", "eip155:1:0xabc", "ab:1"} {
		if _, _, err := ParseChainID(bad); err == nil {
			t.Errorf("ParseChainID(%q) accepted", bad)
		}
	}
}

// The whole point of v1.2.0: a contract without chainId has no network, and in particular
// not Ethereum mainnet. If Network ever starts defaulting, this fails.
func TestNetwork_unspecifiedIsNeverMainnet(t *testing.T) {
	t.Parallel()
	legacy := &ProvenanceContract{Chain: ChainEVM, Address: "0xAbC", TokenID: "1"}
	if id, ok := legacy.Network(); ok || id != "" {
		t.Fatalf("legacy evm contract reported network %q, ok=%v", id, ok)
	}
	if key, ok := legacy.TokenKey(); ok || key != "" {
		t.Fatalf("legacy evm contract produced a token key %q", key)
	}
	var none *ProvenanceContract
	if _, ok := none.Network(); ok {
		t.Fatal("nil contract reported a network")
	}
	if _, ok := none.TokenKey(); ok {
		t.Fatal("nil contract produced a token key")
	}
}

func TestTokenKey(t *testing.T) {
	t.Parallel()
	arb := &ProvenanceContract{Chain: ChainEVM, ChainID: "eip155:42161", Address: "0xAbCdEf", TokenID: "7"}
	main := &ProvenanceContract{Chain: ChainEVM, ChainID: "eip155:1", Address: "0xabcdef", TokenID: "7"}
	ka, ok := arb.TokenKey()
	if !ok || ka != "eip155:42161:0xabcdef:7" {
		t.Fatalf("got %q %v", ka, ok)
	}
	km, _ := main.TokenKey()
	if ka == km {
		t.Fatal("same address and token id on two networks share a key")
	}
	// Tezos addresses are case-sensitive and must survive as written.
	tz := &ProvenanceContract{Chain: ChainTezos, ChainID: "tezos:NetXdQprcVkpaWU", Address: "KT1RJ6PbjHpwc3M5rw5s2Nbmefwbuwbdxton", TokenID: "152"}
	if k, _ := tz.TokenKey(); k != "tezos:NetXdQprcVkpaWU:KT1RJ6PbjHpwc3M5rw5s2Nbmefwbuwbdxton:152" {
		t.Fatalf("got %q", k)
	}
	for name, c := range map[string]*ProvenanceContract{
		"no address": {Chain: ChainEVM, ChainID: "eip155:1", TokenID: "7"},
		"no tokenId": {Chain: ChainEVM, ChainID: "eip155:1", Address: "0xabc"},
	} {
		if _, ok := c.TokenKey(); ok {
			t.Errorf("%s: produced a key", name)
		}
	}
}

func TestCheckChainIDs(t *testing.T) {
	t.Parallel()
	evm := func(typ ProvenanceType, chainID string) PlaylistItem {
		return PlaylistItem{Source: "https://a", Provenance: &ProvenanceBlock{
			Type:     typ,
			Contract: &ProvenanceContract{Chain: ChainEVM, ChainID: chainID, Address: "0xabc", TokenID: "1"},
		}}
	}
	items := []PlaylistItem{
		evm(ProvenanceOnChain, "eip155:8453"), // 0: conforming
		evm(ProvenanceOnChain, ""),            // 1: finding
		evm(ProvenanceSeriesRegistry, ""),     // 2: finding
		evm(ProvenanceOffChainURI, ""),        // 3: not minted yet, RECOMMENDED only
		{Source: "https://a", Provenance: &ProvenanceBlock{Type: ProvenanceOnChain, Contract: &ProvenanceContract{Chain: ChainTezos}}}, // 4: RECOMMENDED only
		{Source: "https://a"}, // 5: no provenance
		{Source: "https://a", Provenance: &ProvenanceBlock{Type: ProvenanceOffChainURI}}, // 6: no contract
	}
	items[2].ID = "item-2"

	got, err := CheckChainIDs(&Playlist{DPVersion: "1.2.0", Items: items})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Index != 1 || got[1].Index != 2 || got[1].ItemID != "item-2" {
		t.Fatalf("findings: %+v", got)
	}
	if !strings.Contains(got[0].Reason, "chainId") {
		t.Fatalf("reason does not name the field: %q", got[0].Reason)
	}

	// The rule binds from 1.2.0: the same items under an earlier dpVersion are legacy, not wrong.
	for _, v := range []string{"1.1.0", "1.0.0"} {
		if got, err := CheckChainIDs(&Playlist{DPVersion: v, Items: items}); err != nil || got != nil {
			t.Fatalf("dpVersion %s: %+v %v", v, got, err)
		}
	}
	// And keeps binding in later minors.
	if got, _ := CheckChainIDs(&Playlist{DPVersion: "1.3.0", Items: items}); len(got) != 2 {
		t.Fatalf("dpVersion 1.3.0: %+v", got)
	}
	if _, err := CheckChainIDs(&Playlist{DPVersion: "one", Items: items}); err == nil {
		t.Fatal("non-semver dpVersion accepted")
	}
}

// chainId must survive decode and re-encode in both places it can appear. Before v1.2.0 these
// structs had no field for it, so a service that decoded and re-encoded a playlist dropped it.
func TestChainID_roundTrip(t *testing.T) {
	t.Parallel()
	const in = `{"type":"onChain","contract":{"chain":"evm","chainId":"eip155:42161","address":"0xabc","tokenId":"0"},"dependencies":[{"chain":"tezos","chainId":"tezos:NetXdQprcVkpaWU","uri":"https://a"}]}`
	var b ProvenanceBlock
	if err := json.Unmarshal([]byte(in), &b); err != nil {
		t.Fatal(err)
	}
	if b.Contract.ChainID != "eip155:42161" || b.Dependencies[0].ChainID != "tezos:NetXdQprcVkpaWU" {
		t.Fatalf("decoded %+v %+v", b.Contract, b.Dependencies)
	}
	out, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != in {
		t.Fatalf("re-encoded\n got %s\nwant %s", out, in)
	}
}

// encoding/json matches keys case-insensitively, but the schema treats "ChainID" as an unknown
// property. A case variant must neither override the validated member nor stand in for a
// missing one, or a consumer keys the token on a network the document does not name.
func TestProvenance_exactKeys(t *testing.T) {
	t.Parallel()
	var c ProvenanceContract
	if err := json.Unmarshal([]byte(`{"chain":"evm","chainId":"eip155:42161","ChainID":"eip155:1","ADDRESS":"0xdead","address":"0xabc","TokenId":"9","tokenId":"0"}`), &c); err != nil {
		t.Fatal(err)
	}
	if id, _ := c.Network(); id != "eip155:42161" || c.Address != "0xabc" || c.TokenID != "0" {
		t.Fatalf("case variant overrode a member: %+v", c)
	}

	// Only the wrong-case key: the network is unspecified, and the producer rule sees it missing.
	var only ProvenanceContract
	if err := json.Unmarshal([]byte(`{"chain":"evm","ChainID":"eip155:1","address":"0xabc","tokenId":"0"}`), &only); err != nil {
		t.Fatal(err)
	}
	if _, ok := only.Network(); ok {
		t.Fatalf("wrong-case ChainID filled the network: %+v", only)
	}
	p := &Playlist{DPVersion: "1.2.0", Items: []PlaylistItem{{Source: "https://a", Provenance: &ProvenanceBlock{Type: ProvenanceOnChain, Contract: &only}}}}
	if got, _ := CheckChainIDs(p); len(got) != 1 {
		t.Fatalf("CheckChainIDs missed a contract with only ChainID: %+v", got)
	}

	// A wrong-case key of the wrong type is an unknown property; it must not fail the decode.
	var w ProvenanceContract
	if err := json.Unmarshal([]byte(`{"chain":"evm","chainId":"eip155:1","ChainId":5,"SeriesID":"x"}`), &w); err != nil {
		t.Fatalf("unknown wrong-case member failed the decode: %v", err)
	}
	if w.ChainID != "eip155:1" || w.SeriesID != nil {
		t.Fatalf("wrong-case member reached a field: %+v", w)
	}

	var d ProvenanceDep
	if err := json.Unmarshal([]byte(`{"chain":"evm","chainId":"eip155:8453","ChainID":"eip155:1","uri":"https://a"}`), &d); err != nil {
		t.Fatal(err)
	}
	if d.ChainID != "eip155:8453" {
		t.Fatalf("dependency case variant overrode chainId: %+v", d)
	}
	var donly ProvenanceDep
	if err := json.Unmarshal([]byte(`{"chain":"evm","CHAINID":"eip155:1"}`), &donly); err != nil || donly.ChainID != "" {
		t.Fatalf("dependency wrong-case key filled chainId: %+v %v", donly, err)
	}

	// The exact members still decode, seriesId in both its wire forms.
	for in, want := range map[string]string{`{"seriesId":7}`: "7", `{"seriesId":"18446744073709551616"}`: "18446744073709551616"} {
		var s ProvenanceContract
		if err := json.Unmarshal([]byte(in), &s); err != nil || s.SeriesID == nil || string(*s.SeriesID) != want {
			t.Fatalf("%s: %+v %v", in, s.SeriesID, err)
		}
	}
	// A wrong JSON type under an exact key is still an error, as before.
	if err := json.Unmarshal([]byte(`{"chainId":1}`), &c); err == nil {
		t.Fatal("numeric chainId decoded")
	}
}

// encoding/json merges into the receiver: absent members keep their value and a literal null is
// a no-op. The exact-key decoders must keep that, or a partial update silently drops the
// token's identity.
func TestProvenance_decodeMergesIntoReceiver(t *testing.T) {
	t.Parallel()
	seed := func() ProvenanceContract {
		id := SeriesID("3")
		return ProvenanceContract{Chain: ChainEVM, ChainID: "eip155:8453", Address: "0xabc", TokenID: "7", SeriesID: &id}
	}
	c := seed()
	if err := json.Unmarshal([]byte(`{"uri":"https://new"}`), &c); err != nil {
		t.Fatal(err)
	}
	want := seed()
	want.URI = "https://new"
	if c.Chain != want.Chain || c.ChainID != want.ChainID || c.Address != want.Address || c.TokenID != want.TokenID || c.URI != want.URI || *c.SeriesID != "3" {
		t.Fatalf("partial decode lost members: %+v", c)
	}
	c = seed()
	if err := json.Unmarshal([]byte(`null`), &c); err != nil || c.ChainID != "eip155:8453" || c.TokenID != "7" {
		t.Fatalf("null changed the contract: %+v %v", c, err)
	}
	// A replaced seriesId must not write through the pointer the old value still holds.
	c = seed()
	old := c.SeriesID
	if err := json.Unmarshal([]byte(`{"seriesId":9}`), &c); err != nil || *c.SeriesID != "9" || *old != "3" {
		t.Fatalf("seriesId update: new %v old %v err %v", *c.SeriesID, *old, err)
	}

	d := ProvenanceDep{Chain: ChainEVM, ChainID: "eip155:1", Standard: "erc721"}
	if err := json.Unmarshal([]byte(`{"uri":"https://a"}`), &d); err != nil || d.Chain != ChainEVM || d.ChainID != "eip155:1" || d.Standard != "erc721" || d.URI != "https://a" {
		t.Fatalf("partial dependency decode: %+v %v", d, err)
	}
	if err := json.Unmarshal([]byte(`null`), &d); err != nil || d.ChainID != "eip155:1" {
		t.Fatalf("null changed the dependency: %+v %v", d, err)
	}

	b := ProvenanceBlock{Type: ProvenanceOnChain, Contract: &ProvenanceContract{Chain: ChainEVM, ChainID: "eip155:10", TokenID: "1"}}
	held := b.Contract
	if err := json.Unmarshal([]byte(`{"contract":{"address":"0xabc"}}`), &b); err != nil {
		t.Fatal(err)
	}
	if b.Type != ProvenanceOnChain || b.Contract.ChainID != "eip155:10" || b.Contract.Address != "0xabc" || held.Address != "" {
		t.Fatalf("block merge: %+v contract %+v held %+v", b, b.Contract, held)
	}
	if err := json.Unmarshal([]byte(`null`), &b); err != nil || b.Contract == nil {
		t.Fatalf("null changed the block: %+v %v", b, err)
	}
	if err := json.Unmarshal([]byte(`{"contract":null}`), &b); err != nil || b.Contract != nil {
		t.Fatalf("contract null did not clear: %+v %v", b, err)
	}
	// Dependencies merge element by element, as encoding/json merges into an existing slice.
	b = ProvenanceBlock{Type: ProvenanceOnChain, Dependencies: []ProvenanceDep{{Chain: ChainEVM, ChainID: "eip155:8453", Standard: "erc721"}}}
	heldDeps := b.Dependencies
	if err := json.Unmarshal([]byte(`{"dependencies":[{"uri":"https://new"}]}`), &b); err != nil {
		t.Fatal(err)
	}
	if got := b.Dependencies[0]; len(b.Dependencies) != 1 || got.Chain != ChainEVM || got.ChainID != "eip155:8453" || got.Standard != "erc721" || got.URI != "https://new" {
		t.Fatalf("partial dependency update lost members: %+v", b.Dependencies)
	}
	if heldDeps[0].URI != "" {
		t.Fatalf("decode wrote through the receiver's backing array: %+v", heldDeps)
	}
	if err := json.Unmarshal([]byte(`{"dependencies":[]}`), &b); err != nil || b.Dependencies == nil || len(b.Dependencies) != 0 {
		t.Fatalf("empty array: %#v %v", b.Dependencies, err)
	}
	b.Dependencies = []ProvenanceDep{{Chain: ChainEVM}}
	if err := json.Unmarshal([]byte(`{"dependencies":null}`), &b); err != nil || b.Dependencies != nil {
		t.Fatalf("null did not clear dependencies: %#v %v", b.Dependencies, err)
	}
}

// The enclosing objects are read by exact key too: a case-variant "Contract" or "Provenance"
// must not replace the member the schema validated before the leaf decoder ever runs.
func TestProvenance_exactKeysInEnclosingObjects(t *testing.T) {
	t.Parallel()
	var b ProvenanceBlock
	if err := json.Unmarshal([]byte(`{"type":"onChain","contract":{"chain":"evm","chainId":"eip155:42161"},"Contract":{"chain":"evm","chainId":"eip155:1"},"Dependencies":[{"chain":"evm","chainId":"eip155:1"}],"TYPE":"offChainURI"}`), &b); err != nil {
		t.Fatal(err)
	}
	if id, _ := b.Contract.Network(); id != "eip155:42161" || b.Dependencies != nil || b.Type != ProvenanceOnChain {
		t.Fatalf("case variant replaced a provenance member: %+v %+v", b, b.Contract)
	}
	var it PlaylistItem
	if err := json.Unmarshal([]byte(`{"source":"https://a","provenance":{"type":"onChain","contract":{"chain":"evm","chainId":"eip155:42161"}},"Provenance":{"type":"onChain","contract":{"chain":"evm","chainId":"eip155:1"}}}`), &it); err != nil {
		t.Fatal(err)
	}
	if id, _ := it.Provenance.Contract.Network(); id != "eip155:42161" {
		t.Fatalf("case-variant Provenance replaced the item's provenance: %s", id)
	}
	var only PlaylistItem
	if err := json.Unmarshal([]byte(`{"source":"https://a","Provenance":{"type":"onChain","contract":{"chain":"evm"}}}`), &only); err != nil || only.Provenance != nil {
		t.Fatalf("case-variant Provenance alone filled the field: %+v %v", only.Provenance, err)
	}
}

// The exact-key decoders still fail on a wrong JSON type under an exact key, as encoding/json
// would, and leave the receiver untouched when they do.
func TestProvenance_decodeErrors(t *testing.T) {
	t.Parallel()
	for name, in := range map[string]string{
		"block not object":         `[]`,
		"type wrong type":          `{"type":1}`,
		"contract wrong type":      `{"contract":"x"}`,
		"contract member":          `{"contract":{"address":1}}`,
		"dependencies wrong type":  `{"dependencies":{}}`,
		"dependency member":        `{"dependencies":[{"uri":1}]}`,
		"dependency not object":    `{"dependencies":[1]}`,
		"contract seriesId":        `{"contract":{"seriesId":"1x"}}`,
		"contract seriesId object": `{"contract":{"seriesId":{}}}`,
	} {
		b := ProvenanceBlock{Type: ProvenanceOnChain, Contract: &ProvenanceContract{ChainID: "eip155:1"}}
		if err := json.Unmarshal([]byte(in), &b); err == nil {
			t.Errorf("%s: decoded", name)
		}
		if b.Type != ProvenanceOnChain || b.Contract == nil || b.Contract.ChainID != "eip155:1" {
			t.Errorf("%s: receiver changed on error: %+v", name, b)
		}
	}
	var c ProvenanceContract
	if err := c.UnmarshalJSON([]byte(`[]`)); err == nil {
		t.Error("contract from an array decoded")
	}
	var d ProvenanceDep
	if err := d.UnmarshalJSON([]byte(`"x"`)); err == nil {
		t.Error("dependency from a string decoded")
	}
}
