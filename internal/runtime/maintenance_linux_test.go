package runtime

import (
	"bytes"
	"errors"
	"testing"
)

func TestHookInspectionPreservesOrderedRawValues(t *testing.T) {
	input := []byte("\xef\xbb\xbf" + ` { "wide"  : 9007199254740993,
 "update\u0048ook": "https://synthetic.invalid/",
 "nested": { "updateHookToken": "a\u0042" },
 "updateHookToken": "synthetic-token", "last": [ true, 0.0000990 ] } `)
	got, err := inspectHooks(input, true)
	must(t, err)
	wanted := [][]byte{
		[]byte(`"wide"  : 9007199254740993`),
		[]byte(`"nested": { "updateHookToken": "a\u0042" }`),
		[]byte(`"last": [ true, 0.0000990 ]`),
	}
	if !got.active || !got.members || len(got.kept) != len(wanted) {
		t.Fatal("inspect the decoded top-level hook members only")
	}
	for i := range wanted {
		if !bytes.Equal(got.kept[i], wanted[i]) {
			t.Fatal("unrelated member was not preserved byte-for-byte in order")
		}
	}
}

func TestHookInspectionRejectsAliasesAndDuplicates(t *testing.T) {
	for _, input := range []string{
		`{"updateHoo\u212a":"value"}`,
		`{"updateHook":"one","update\u0048ook":"two"}`,
		`{"updateHook":"one","UpdateHook":"two"}`,
		`{"wallpaper":17,"Wallpaper":18}`,
		`{"wallpaper":1,"wallpape\u0072":2}`,
	} {
		if _, err := inspectHooks([]byte(input), false); !errors.Is(err, errHookNames) {
			t.Fatal("ambiguous name was accepted")
		}
	}
	for _, tt := range []struct {
		input           string
		members, active bool
	}{
		{`{}`, false, false},
		{`{"updateHook":"  \n", "updateHookToken":null}`, true, false},
		{`{"updateHookToken":"nonempty"}`, true, true},
		{`{"updateHook":"nonempty"}`, true, true},
		{`{"nested":{"updateHook":"nonempty"}}`, false, false},
	} {
		got, err := inspectHooks([]byte(tt.input), false)
		if err != nil || got.members != tt.members || got.active != tt.active {
			t.Fatal("wrong effective hook or fallback decision")
		}
	}
}
