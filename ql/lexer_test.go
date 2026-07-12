package ql

import (
	"testing"
)

// tokenize drains a Lexer into a slice of Tokens.
func tokenize(src string) []Token {
	l := New(src)
	var out []Token
	for {
		t, ok := l.Next()
		if !ok {
			break
		}
		out = append(out, t)
	}
	return out
}

// texts extracts just the Text field, for tests that don't care about
// line/col.
func texts(toks []Token) []string {
	out := make([]string, len(toks))
	for i, t := range toks {
		out[i] = t.Text
	}
	return out
}

func assertTexts(t *testing.T, src string, want ...string) {
	t.Helper()
	got := texts(tokenize(src))
	if len(got) != len(want) {
		t.Fatalf("tokenize(%q) = %#v, want %#v", src, got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("tokenize(%q) = %#v, want %#v", src, got, want)
		}
	}
}

func TestEmpty(t *testing.T) {
	l := New("")
	if l.Good() {
		t.Fatalf("Good() = true for empty input")
	}
	if _, ok := l.Next(); ok {
		t.Fatalf("Next() succeeded on empty input")
	}
}

func TestIdentifiers(t *testing.T) {
	assertTexts(t, "node", "node")
	assertTexts(t, "_foo Bar1 x_2_y", "_foo", "Bar1", "x_2_y")
	// A leading digit is not part of an identifier -- it starts a number
	// token instead, then the letters continue as a separate identifier.
	assertTexts(t, "1abc", "1", "abc")
}

func TestNumbers(t *testing.T) {
	cases := []struct {
		src  string
		want []string
	}{
		{"123", []string{"123"}},
		{"-5", []string{"-5"}},
		{"3.14", []string{"3.14"}},
		{"-3.14", []string{"-3.14"}},
		{"1e10", []string{"1e10"}},
		{"1e-10", []string{"1e-10"}},
		{"-1.5e-3", []string{"-1.5e-3"}},
		{"-.5", []string{"-.5"}},
		{"5.", []string{"5."}},
		// A '-' not followed by a digit or '.' is not a number: falls
		// through to the "->" probe.
		{"-a", []string{"-", "a"}},
		{"->", []string{"->"}},
		{"- >", []string{"-", ">"}},
		{"-", []string{"-"}},
	}
	for _, c := range cases {
		assertTexts(t, c.src, c.want...)
	}
}

func TestArrowFallthroughFromNumberBranch(t *testing.T) {
	// x->.y : '-' immediately follows 'x' with no space; it is not part
	// of a number (next char is '>' not digit/'.') so falls to the "->"
	// probe, then the rest tokenizes normally.
	assertTexts(t, "x->.y", "x", "->", ".", "y")
}

func TestSingleQuotedStrings(t *testing.T) {
	assertTexts(t, `'hello'`, `'hello'`)
	assertTexts(t, `'it\'s'`, `'it\'s'`)
	assertTexts(t, `'a' 'b'`, `'a'`, `'b'`)
	assertTexts(t, `'line1\nline2'`, `'line1\nline2'`)
}

func TestDoubleQuotedStrings(t *testing.T) {
	assertTexts(t, `"hello"`, `"hello"`)
	assertTexts(t, `"it\"s"`, `"it\"s"`)
	assertTexts(t, `"a" "b"`, `"a"`, `"b"`)
}

func TestUnterminatedString(t *testing.T) {
	// No closing quote: the whole remainder becomes the token, and the
	// lexer does not loop forever.
	toks := tokenize(`'abc`)
	if len(toks) != 1 || toks[0].Text != `'abc` {
		t.Fatalf("tokenize(unterminated single-quote) = %#v", toks)
	}
	toks = tokenize(`"abc`)
	if len(toks) != 1 || toks[0].Text != `"abc` {
		t.Fatalf("tokenize(unterminated double-quote) = %#v", toks)
	}
	// Unterminated with a trailing escape.
	toks = tokenize(`'abc\`)
	if len(toks) != 1 || toks[0].Text != `'abc\` {
		t.Fatalf("tokenize(unterminated with trailing backslash) = %#v", toks)
	}
}

func TestTwoCharOperatorProbes(t *testing.T) {
	assertTexts(t, "::", "::")
	assertTexts(t, ":", ":")
	assertTexts(t, "==", "==")
	assertTexts(t, "=", "=")
	assertTexts(t, "!=", "!=")
	assertTexts(t, "!", "!")
	assertTexts(t, "||", "||")
	assertTexts(t, "|", "|")
	assertTexts(t, "&&", "&&")
	assertTexts(t, "&", "&")
	assertTexts(t, "<<", "<<")
	assertTexts(t, "<=", "<=")
	assertTexts(t, "<", "<")
	assertTexts(t, ">>", ">>")
	assertTexts(t, ">=", ">=")
	assertTexts(t, ">", ">")

	// A space between the two characters prevents the two-char probe from
	// matching -- they become two separate tokens.
	assertTexts(t, "< =", "<", "=")
	assertTexts(t, "= =", "=", "=")
	assertTexts(t, "- >", "-", ">")
}

func TestSingleCharPunctuation(t *testing.T) {
	assertTexts(t, "(){}[];,.~+*^%",
		"(", ")", "{", "}", "[", "]", ";", ",", ".", "~", "+", "*", "^", "%")
}

func TestUTF8SingleCodepointTokens(t *testing.T) {
	// Non-ASCII bytes are not part of identifiers (isalpha is ASCII-only
	// per the C++ locale-independent behavior this lexer targets); each
	// multi-byte codepoint becomes its own single token.
	toks := tokenize("café")
	want := []string{"caf", "é"}
	got := texts(toks)
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("tokenize(\"café\") = %#v, want %#v", got, want)
	}

	// A 3-byte and 4-byte codepoint each come through as one token.
	assertTexts(t, "€", "€")
	assertTexts(t, "😀", "😀")
}

// TestMalformedUTF8MatchesCppByteCountNotFullValidation pins cppUTF8Len's
// C++ parity: the "everything else" token branch decides how many bytes to
// group into one token purely from the leading byte's high bits and how
// many bytes remain -- it never checks that continuation bytes actually
// look like continuation bytes (0x80-0xBF), unlike a fully-validating UTF-8
// decoder. 0xC0 is an invalid two-byte lead (overlong encoding), but with a
// byte following it, both C++ and this lexer blindly consume it as one
// 2-byte token -- a real divergence from utf8.DecodeRuneInString, which
// would reject 0xC0 alone as invalid (RuneError, size 1) and tokenize 'A'
// separately. Caught by independent review; see cppUTF8Len's doc comment.
func TestMalformedUTF8MatchesCppByteCountNotFullValidation(t *testing.T) {
	toks := tokenize("\xc0\x41\x42")
	got := texts(toks)
	want := []string{"\xc0\x41", "\x42"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("tokenize(malformed UTF-8) = %#v, want %#v", got, want)
	}
}

func TestCommentStripping(t *testing.T) {
	assertTexts(t, "a // comment\nb", "a", "b")
	assertTexts(t, "a /* comment */ b", "a", "b")
	assertTexts(t, "a/*comment*/b", "a", "b")
	// A comment containing what looks like a string quote is still just a
	// comment.
	assertTexts(t, "a /* it's a \"test\" */ b", "a", "b")
	// // with no trailing newline (EOF terminates it).
	assertTexts(t, "a // trailing comment", "a")
}

func TestSlashInsideStringNotAComment(t *testing.T) {
	// A "//" appearing inside a string literal is literal text, not a
	// comment start -- the whole string is still one token.
	assertTexts(t, `'http://example.com'`, `'http://example.com'`)
	assertTexts(t, `"a /* not a comment */ b"`, `"a /* not a comment */ b"`)
}

func TestUnterminatedBlockComment(t *testing.T) {
	// No closing "*/": consumes to EOF, no error, and there is no token
	// after it.
	assertTexts(t, "a /* never closes", "a")
	toks := tokenize("/* never closes")
	if len(toks) != 0 {
		t.Fatalf("tokenize(unterminated-only block comment) = %#v, want none", toks)
	}
}

// TestBlockCommentsDoNotNest pins that "/* */" ends at the first "*/", not
// after balancing nested "/* */" pairs -- matching C-style/C++ block
// comments (and the real Comment_Replacer, which only ever looks for the
// next "*/", never tracking a nesting depth). Regression coverage for a
// property independent review specifically checked but found untested: a
// future refactor could easily "fix" this into (incorrect) nesting.
func TestBlockCommentsDoNotNest(t *testing.T) {
	assertTexts(t, "/* outer /* inner */ after */", "after", "*", "/")
}

func TestWhitespaceCollapsing(t *testing.T) {
	assertTexts(t, "a    b", "a", "b")
	assertTexts(t, "a\t\t b", "a", "b")
	assertTexts(t, "a\n\nb", "a", "b")
	assertTexts(t, "   a   ", "a")
}

func TestLineColTracking(t *testing.T) {
	toks := tokenize("ab cd")
	if toks[0].Line != 1 || toks[0].Col != 1 {
		t.Fatalf("first token line/col = %d/%d, want 1/1", toks[0].Line, toks[0].Col)
	}
	if toks[1].Line != 1 || toks[1].Col != 4 {
		t.Fatalf("second token line/col = %d/%d, want 1/4", toks[1].Line, toks[1].Col)
	}

	toks = tokenize("ab\ncd")
	if toks[0].Line != 1 || toks[0].Col != 1 {
		t.Fatalf("first token line/col = %d/%d, want 1/1", toks[0].Line, toks[0].Col)
	}
	if toks[1].Line != 2 || toks[1].Col != 1 {
		t.Fatalf("second token line/col = %d/%d, want 2/1", toks[1].Line, toks[1].Col)
	}

	// Line/col tracking after a stripped comment: the comment's newline
	// still counts as crossing a line.
	toks = tokenize("ab // comment\ncd")
	if toks[1].Line != 2 || toks[1].Col != 1 {
		t.Fatalf("token after line-comment line/col = %d/%d, want 2/1", toks[1].Line, toks[1].Col)
	}

	toks = tokenize("ab /* c1\nc2 */ cd")
	if toks[1].Line != 2 {
		t.Fatalf("token after multi-line block comment line = %d, want 2", toks[1].Line)
	}

	// Line/col tracking inside a multi-line string: the token after it
	// should reflect however many newlines the string itself contained.
	toks = tokenize("'a\nb' cd")
	if toks[0].Line != 1 || toks[0].Col != 1 {
		t.Fatalf("string token line/col = %d/%d, want 1/1", toks[0].Line, toks[0].Col)
	}
	if toks[1].Line != 2 {
		t.Fatalf("token after multi-line string line = %d, want 2", toks[1].Line)
	}
}

func TestPeekDoesNotConsume(t *testing.T) {
	l := New("a b")
	t1, ok := l.Peek()
	if !ok || t1.Text != "a" {
		t.Fatalf("Peek() = %#v, %v", t1, ok)
	}
	t2, ok := l.Peek()
	if !ok || t2.Text != "a" {
		t.Fatalf("second Peek() = %#v, %v, want unchanged", t2, ok)
	}
	n1, ok := l.Next()
	if !ok || n1.Text != "a" {
		t.Fatalf("Next() = %#v, %v", n1, ok)
	}
	n2, ok := l.Next()
	if !ok || n2.Text != "b" {
		t.Fatalf("Next() = %#v, %v", n2, ok)
	}
	if l.Good() {
		t.Fatalf("Good() = true after exhausting input")
	}
}

func TestRealQuerySnippet(t *testing.T) {
	src := `node[amenity=cafe](50.7,7.1,50.8,7.2);out body;`
	want := []string{
		"node", "[", "amenity", "=", "cafe", "]",
		"(", "50.7", ",", "7.1", ",", "50.8", ",", "7.2", ")", ";",
		"out", "body", ";",
	}
	assertTexts(t, src, want...)
}

func TestMultiLineQuerySnippetWithComment(t *testing.T) {
	src := "[out:json][timeout:25];\n// fetch cafes\nnode[amenity=cafe];\nout;"
	toks := tokenize(src)
	want := []string{
		"[", "out", ":", "json", "]", "[", "timeout", ":", "25", "]", ";",
		"node", "[", "amenity", "=", "cafe", "]", ";",
		"out", ";",
	}
	got := texts(toks)
	if len(got) != len(want) {
		t.Fatalf("tokenize(multiline) = %#v, want %#v", got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Fatalf("token %d = %q, want %q (full: %#v)", i, got[i], want[i], got)
		}
	}

	// The header is on line 1; the comment is on line 2 and is fully
	// stripped; "node" begins the query on line 3.
	if toks[0].Line != 1 {
		t.Fatalf("first token line = %d, want 1", toks[0].Line)
	}
	nodeIdx := 11 // index of "node" in want
	if toks[nodeIdx].Text != "node" {
		t.Fatalf("expected token %d to be \"node\", got %q", nodeIdx, toks[nodeIdx].Text)
	}
	if toks[nodeIdx].Line != 3 {
		t.Fatalf("\"node\" token line = %d, want 3", toks[nodeIdx].Line)
	}
}
