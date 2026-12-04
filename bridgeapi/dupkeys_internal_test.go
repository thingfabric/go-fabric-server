// SPDX-License-Identifier: Apache-2.0
// Copyright (C) 2026 SukramJ.

package bridgeapi

import (
	"context"
	"encoding/json"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode"

	"thingfabric.dev/go-fabric-server/protocol"
)

// TestDuplicateKeysRefused: a member given twice in a declaration or a
// patch is refused with its path, not taken last-wins (SR-P1-data-90).
func TestDuplicateKeysRefused(t *testing.T) {
	s := New(Options{})
	for in, want := range map[string]string{
		`{"devices":[{"key":"k","type":"OnOffLight","clusters":{"OnOff":{},"OnOff":{}}}]}`:                            `devices[0].clusters`,
		`{"devices":[{"key":"k","key":"j","type":"OnOffLight"}]}`:                                                     `devices[0]`,
		`{"devices":[{"key":"k","type":"OnOffLight","clusters":{"OnOff":{"initial":{"onOff":true,"onOff":false}}}}]}`: `initial`,
		// Names that differ only in case are one member (SR-P4-data-82):
		// encoding/json took the last, so the second document removed
		// every device.
		`{"devices":[{"key":"a","KEY":"b","type":"OnOffLight"}]}`:                    `devices[0]`,
		`{"devices":[{"key":"a","type":"OnOffLight"}],"Devices":[]}`:                 `declare`,
		"{\"devices\":[{\"key\":\"a\",\"type\":\"OnOffLight\",\"\u212aey\":\"b\"}]}": `devices[0]`,
	} {
		_, err := s.decodeDeclaration(context.Background(), json.RawMessage(in))
		if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "twice") {
			t.Errorf("%s: %v", in, err)
		}
	}
	k, err := kitByName("OnOff")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := k.decodePatch(json.RawMessage(`{"onOff":true,"onOff":false}`), "patch"); err == nil || !strings.Contains(err.Error(), "twice") {
		t.Errorf("patch: %v", err)
	}
	// Not a duplicate: the same key in sibling objects.
	if _, err := s.decodeDeclaration(context.Background(), json.RawMessage(`{"devices":[{"key":"a","type":"OnOffLight"},{"key":"b","type":"OnOffLight"}]}`)); err != nil {
		t.Errorf("siblings: %v", err)
	}
}

// TestUniqueKeysEndsOnBrokenJSON: a document broken inside an object
// ends the walk; the decoder stays at its syntax error, and a walk that
// went on read the same byte for ever (the seed
// testdata/fuzz/FuzzDecodeDeclaration/2376ac1953796811).
func TestUniqueKeysEndsOnBrokenJSON(t *testing.T) {
	for _, in := range []string{
		`{"devices":[{"clusters":{"OnOff":{"initial":{"onOff":"typ},"handle_writes":true}}}]}`,
		`{"a":{"b":tru,"c":1}}`, `[1,{"a":}]`, `{"a":1`, `{"a" 1}`,
	} {
		done := make(chan error, 1)
		go func() { done <- uniqueKeys(json.RawMessage(in), "x") }()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("%s: %v (not JSON is the decoder's to report)", in, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: the walk did not end", in)
		}
	}
}

// nested is a JSON document of depth objects, each with one member named
// by keyLen bytes: {"kkk…":{"kkk…":…{}…}}.
func nested(depth, keyLen int) json.RawMessage {
	key := `"` + strings.Repeat("k", keyLen) + `":`
	var b strings.Builder
	for range depth {
		b.WriteString("{" + key)
	}
	b.WriteString("{}")
	b.WriteString(strings.Repeat("}", depth))
	return json.RawMessage(b.String())
}

// allocated is the bytes f allocates.
func allocated(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// TestUniqueKeysLinear (SR-P2-bound-43): the duplicate-member walk costs
// the same for a document of the same size whether it nests 2 levels or
// as deep as it may. The walk it replaced built every level's path as it
// went and held them all at once (L·D²/2 bytes: 16x this document at the
// cap, 1 472x a 200 KiB frame of depth 3 000).
func TestUniqueKeysLinear(t *testing.T) {
	cost := func(depth, keyLen int) (uint64, int) {
		raw := nested(depth, keyLen)
		var err error
		alloc := allocated(func() { err = uniqueKeys(raw, "declare") })
		if err != nil {
			t.Fatalf("depth %d: %v", depth, err)
		}
		return alloc, len(raw)
	}
	shallow, n1 := cost(2, 1<<20)
	deep, n2 := cost(MaxNesting-1, (2<<20)/(MaxNesting-1)) // the cap, {} inside
	t.Logf("2 levels: %d bytes for %d; %d levels: %d bytes for %d", shallow, n1, MaxNesting, deep, n2)
	if float64(deep)/float64(n2) > 3*float64(shallow)/float64(n1) {
		t.Fatalf("at %d levels the walk allocated %.1fx its document, at 2 levels %.1fx: it grows with the depth", MaxNesting, float64(deep)/float64(n2), float64(shallow)/float64(n1))
	}
	// A duplicate deep down names its path, each member name cut.
	dup := `{"a":{"` + strings.Repeat("n", 1<<10) + `":{"x":1,"x":2}}}`
	err := uniqueKeys(json.RawMessage(dup), "declare")
	if err == nil || !strings.Contains(err.Error(), `member "x" is given twice`) || len(err.Error()) > 256 {
		t.Fatalf("a duplicate under a long member name: %.300v", err)
	}
}

// TestNestingCapped (SR-P2-bound-43, decision 32): a declaration or a
// patch nested deeper than MaxNesting is refused, naming the cap, within a
// bounded allocation — also a whole request frame of depth 9 990, which
// DecodeRequest still accepts (encoding/json's own limit is 10 000).
func TestNestingCapped(t *testing.T) {
	if err := uniqueKeys(nested(MaxNesting-1, 1), "declare"); err != nil {
		t.Fatalf("depth %d: %v", MaxNesting, err)
	}
	if err := uniqueKeys(json.RawMessage(`[`+string(nested(MaxNesting-2, 1))+`]`), "declare"); err != nil {
		t.Fatalf("depth %d through an array: %v", MaxNesting, err)
	}
	for _, raw := range []json.RawMessage{nested(MaxNesting, 1), json.RawMessage(strings.Repeat("[", MaxNesting+1) + strings.Repeat("]", MaxNesting+1))} {
		if err := uniqueKeys(raw, "declare"); err == nil || !strings.Contains(err.Error(), "nested deeper than 32 levels") {
			t.Errorf("depth %d: %v", MaxNesting+1, err)
		}
	}
	frame := []byte(`{"message_id":"1","command":"declare","args":{"devices":[],"x":` + string(nested(9990, 64)) + `}}`)
	req, perr := protocol.DecodeRequest(frame)
	if perr != nil {
		t.Fatalf("DecodeRequest: %v", perr)
	}
	var err error
	alloc := allocated(func() { _, err = New(Options{}).decodeDeclaration(context.Background(), req.Args) })
	if err == nil || !strings.Contains(err.Error(), "nested deeper") {
		t.Fatalf("a declaration of depth 9 991: %v", err)
	}
	if alloc > uint64(len(frame)) {
		t.Fatalf("refusing a frame of %d bytes allocated %d bytes", len(frame), alloc)
	}
	k, kerr := kitByName("OnOff")
	if kerr != nil {
		t.Fatal(kerr)
	}
	if _, err := k.decodePatch(nested(MaxNesting, 1), "patch"); err == nil || !strings.Contains(err.Error(), "nested deeper") {
		t.Errorf("a patch of depth %d: %v", MaxNesting+1, err)
	}
}

// TestFoldKeyAgreesWithEqualFold is SR-P4-data-196: two names fold to
// the same key exactly when strings.EqualFold, the rule encoding/json
// matches a member by, says they are equal — over every rune against its
// simple-fold orbit and its lower and upper case, and the one pair that
// diverged (İ, U+0130, is no case of I).
func TestFoldKeyAgreesWithEqualFold(t *testing.T) {
	if foldKey("İ") == foldKey("I") || foldKey("İ") == foldKey("i") {
		t.Errorf("İ folds with I: %q %q", foldKey("İ"), foldKey("I"))
	}
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if r >= 0xD800 && r <= 0xDFFF {
			continue
		}
		a := string(r)
		for _, o := range []rune{unicode.SimpleFold(r), unicode.ToLower(r), unicode.ToUpper(r), unicode.ToTitle(r)} {
			if o == r {
				continue
			}
			b := string(o)
			if (foldKey(a) == foldKey(b)) != strings.EqualFold(a, b) {
				t.Errorf("%U %U: foldKey equal %v, EqualFold %v", r, o, foldKey(a) == foldKey(b), strings.EqualFold(a, b))
			}
			// The ASCII path and the other one agree on mixed names.
			if (foldKey("k"+a) == foldKey("K"+b)) != strings.EqualFold("k"+a, "K"+b) {
				t.Errorf("k%U K%U: foldKey and EqualFold differ", r, o)
			}
		}
	}
}

// FuzzFoldKey: foldKey's equality is strings.EqualFold's.
func FuzzFoldKey(f *testing.F) {
	for _, s := range [][2]string{{"key", "KEY"}, {"Key", "key"}, {"İ", "I"}, {"ſ", "S"}, {"a\xff", "A\xfe"}, {"", ""}} {
		f.Add(s[0], s[1])
	}
	f.Fuzz(func(t *testing.T, a, b string) {
		if (foldKey(a) == foldKey(b)) != strings.EqualFold(a, b) {
			t.Fatalf("%q %q: foldKey %q %q, EqualFold %v", a, b, foldKey(a), foldKey(b), strings.EqualFold(a, b))
		}
	})
}
