package output_test

import (
	"testing"

	"github.com/ebuckley/overpass-go/output"
)

func TestEscapeXML(t *testing.T) {
	for _, tc := range []struct {
		name, in, want string
	}{
		{"nothing to escape", "plain text", "plain text"},
		{"ampersand", "a&b", "a&amp;b"},
		{"quote", `say "hi"`, "say &quot;hi&quot;"},
		{"less than", "a<b", "a&lt;b"},
		// escape_xml escapes '>' too, which a strict XML writer need not.
		{"greater than", "a>b", "a&gt;b"},
		{"all at once", `<a href="x">&`, "&lt;a href=&quot;x&quot;&gt;&amp;"},
		// The apostrophe is deliberately left alone: escape_xml has no
		// branch for it, and attribute values are written in double quotes.
		{"apostrophe is untouched", "it's", "it's"},
		// The three whitespace controls become lower-case hex references.
		{"newline", "a\nb", "a&#x0a;b"},
		{"tab", "a\tb", "a&#x09;b"},
		{"carriage return", "a\rb", "a&#x0d;b"},
		// Every other control character becomes a literal question mark.
		{"other control characters become question marks", "a\x00\x01\x1fb", "a???b"},
		// Byte-at-a-time processing must not mistake a UTF-8 continuation
		// byte for a control character: every one of them is >= 0x80.
		{"utf-8 passes through", "Grüße 日本", "Grüße 日本"},
		{"utf-8 next to an escape", "Grüße & 日本", "Grüße &amp; 日本"},
		{"empty", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := output.EscapeXML(tc.in); got != tc.want {
				t.Errorf("EscapeXML(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// TestEscapeXMLFastPathAgreesWithTheSlowPath guards the one thing this port
// adds to the C++: an early return for input that needs no escaping. It must
// not disagree with the general path on any of the above.
func TestEscapeXMLFastPathAgreesWithTheSlowPath(t *testing.T) {
	for _, s := range []string{"plain", "", "日本", "a\x00b", "a&b", "a\nb", ">"} {
		// Appending a character that always escapes forces the slow path;
		// the prefix must be treated identically either way.
		fast := output.EscapeXML(s)
		slow := output.EscapeXML(s + "&")
		if slow != fast+"&amp;" {
			t.Errorf("for %q: fast %q and slow %q disagree", s, fast, slow)
		}
	}
}

func TestISOString(t *testing.T) {
	for _, tc := range []struct {
		in   int64
		want string
	}{
		{0, "1970-01-01T00:00:00Z"},
		{1500000000, "2017-07-14T02:40:00Z"},
		{1000000000, "2001-09-09T01:46:40Z"},
	} {
		if got := output.ISOString(tc.in); got != tc.want {
			t.Errorf("ISOString(%d) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSortedTags(t *testing.T) {
	got := output.SortedTags(map[string]string{"b": "2", "a": "1", "C": "3"})
	want := []output.Tag{{K: "C", V: "3"}, {K: "a", V: "1"}, {K: "b", V: "2"}}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
	if output.SortedTags(nil) != nil {
		t.Error("an empty tag map should yield no tags at all")
	}
}

// TestSortedTagsIsByteOrder pins that the sort is byte-lexicographic, which
// is what puts "way_key_11" before "way_key_2/4" in every C++ fixture.
func TestSortedTagsIsByteOrder(t *testing.T) {
	got := output.SortedTags(map[string]string{
		"way_unique": "", "way_key_5": "", "way_key_2/4": "", "way_key_11": "",
	})
	want := []string{"way_key_11", "way_key_2/4", "way_key_5", "way_unique"}
	for i, k := range want {
		if got[i].K != k {
			t.Fatalf("position %d: got %q, want %q (full: %v)", i, got[i].K, k, got)
		}
	}
}
