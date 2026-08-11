package output

import (
	"strings"
	"time"
)

// EscapeXML ports escape_xml byte for byte. Its source is the one cited port
// in this rewrite that sits outside src/overpass_api/: src/expat/
// escape_xml.cc:24-55.
//
// Two properties of that function are worth naming, because a Go author
// reaching for encoding/xml would get both wrong: it escapes '>' as well as
// '<' (an XML writer need not), and it replaces every control character
// other than newline, tab and carriage return with a literal '?' rather than
// erroring or dropping it. The three it keeps become numeric character
// references with *lower-case* hex digits.
//
// It works one byte at a time, which is what makes the '?' substitution safe
// for UTF-8: every byte of a multi-byte sequence is >= 0x80, so no
// continuation byte is ever mistaken for a control character.
func EscapeXML(s string) string {
	// Fast path: the overwhelming majority of tag keys and values need no
	// escaping at all, and the C++ reserve()-then-append loop has no
	// equivalent cost to save here.
	if !strings.ContainsAny(s, "&\"<>") && !hasControl(s) {
		return s
	}

	const digit = "0123456789abcdef"
	var b strings.Builder
	b.Grow(len(s) * 2)
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '&':
			b.WriteString("&amp;")
		case c == '"':
			b.WriteString("&quot;")
		case c == '<':
			b.WriteString("&lt;")
		case c == '>':
			b.WriteString("&gt;")
		case c < 32:
			if c == '\n' || c == '\t' || c == '\r' {
				b.WriteString("&#x")
				b.WriteByte(digit[c/16])
				b.WriteByte(digit[c%16])
				b.WriteByte(';')
			} else {
				b.WriteByte('?')
			}
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

func hasControl(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 32 {
			return true
		}
	}
	return false
}

// ISOString is the counterpart of iso_string (frontend/basic_formats.cc:26-29),
// which formats through Timestamp::str (core/datatypes.h:681-694).
//
// Divergence, and it is in the argument rather than the result: the C++
// timestamp is a packed bitfield (year<<26 | month<<22 | ...), so its str()
// is a bit-unpacking exercise. This rewrite's skeletons store plain Unix
// seconds (datatypes.NodeSkeleton.Timestamp), so the formatting is an
// ordinary UTC conversion. The output spelling is identical:
// "YYYY-MM-DDTHH:MM:SSZ", zero-padded.
//
// The C++ spells the sentinel "not yet superseded" value (all bits set) as
// "NOW"; there is no attic data here, so 0 — this rewrite's "unset" — is the
// only special value, and it formats as the Unix epoch rather than being
// given a spelling of its own. Callers gate on it before printing anything
// (see XML.printMeta).
func ISOString(unixSeconds int64) string {
	return time.Unix(unixSeconds, 0).UTC().Format("2006-01-02T15:04:05Z")
}
