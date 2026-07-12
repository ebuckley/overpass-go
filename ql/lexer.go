// Package ql is the shared front-end for Overpass QL text — a new top-level
// package, not under statements/, analogous to how evaluator is a shared
// sub-language subsystem rather than a statement. Phase 10 builds a QL
// text-to-Statement-tree parser in sub-phases (see PLAN.md's Phase 10
// breakdown); this file is 10a, the lexer, and only the lexer. Later
// sub-phases (10b's token-tree expression parser, 10c's statement grammar,
// etc.) build on top of the Token stream produced here but aren't this
// file's concern.
//
// Lexer ports the combined character-level semantics of three composed
// C++ classes in expat/map_ql_input.cc — Comment_Replacer (strips "//" line
// comments and "/* */" block comments, respecting quote state so a comment
// marker inside a string literal is literal text), Whitespace_Compressor
// (collapses whitespace runs between tokens), and Tokenizer (splits the
// comment-stripped, whitespace-compressed character stream into tokens) —
// as a single rune-by-rune state machine rather than three composed
// io.Reader-like streaming layers. This is a deliberate shape change, not
// an oversight: since QL source is always parsed as a whole in-memory
// string in this rewrite (no streaming input), there is no reason to keep
// the C++'s three-stage character-buffering architecture, which exists
// there to let each stage peek/push-back independently over a single-pass
// std::istream. A single pass over the source string, tokenizing directly
// and only skipping whitespace/comments between token boundaries (never
// while scanning a quoted-string token, which is consumed atomically),
// produces the exact same token stream and naturally satisfies the C++'s
// "respect quote state" requirement for free — a comment marker can only
// ever be looked for between tokens, and a string token is scanned to its
// closing quote before that ever happens again.
//
// Exact quirk preserved: an unterminated "/* ... " block comment consumes
// to EOF without error (matches the C++'s `while (in.good() && ...)` loop,
// which has no unterminated-comment error path). An unterminated quoted
// string likewise consumes to EOF and returns whatever was scanned as the
// token text, rather than looping forever (matches the C++ Tokenizer's own
// `buffer.size() == pos` fallback).
//
// Documented simplifications (two obscure C++ line/col bookkeeping quirks,
// neither reproduced — both are diagnostic-only, affecting at most the
// line/col numbers attached to a Token for a future parse-error message,
// never which bytes become which token, so bug-for-bug parity isn't worth
// the complexity):
//
//   - The C++ Comment_Replacer has a double-counting quirk where a "//"
//     line comment that reaches EOF without ever finding a trailing newline
//     still unconditionally bumps the line counter by one, as if a newline
//     had been consumed (see the C++ source's unconditional
//     `++line; col = 1;` after the comment-scanning loop, which runs
//     whether the loop exited via finding '\n' or via EOF). This lexer only
//     advances line/col for characters actually consumed. Has no observable
//     effect in C++ either — it only fires for a comment that is the very
//     last thing in a file with no trailing newline, and by definition no
//     further token follows it for the miscounted column to affect.
//   - The C++ Comment_Replacer also undercounts by one column (and, if the
//     escaped character is itself a literal embedded newline, skips a line
//     increment entirely) for the character immediately following a '\'
//     inside a quoted string: its `buffer_state == escaped` branch returns
//     the escaped character directly without running the usual
//     line/col-bookkeeping block that every other consumed character goes
//     through. This lexer's scanQuoted has no such exception — every
//     consumed rune, escaped or not, updates line/col uniformly — so a
//     Token following a string containing a backslash escape may report a
//     column one or more higher than the real C++ parser would for the
//     same input. Deliberately not reproduced: this is a genuine C++
//     bookkeeping bug, not a documented/intentional quirk, and no golden
//     fixture in this rewrite compares diagnostic column numbers.
//
// Not ported: get_text_token/get_identifier_token/decode_to_utf8 from
// frontend/tokenizer_utils.h — the C++ split is that Tokenizer::get
// produces raw quoted text (quotes and backslash escapes un-decoded) and
// get_text_token decodes it afterward. This lexer preserves that split:
// Token.Text for a string token keeps its surrounding quotes and any
// backslash escape sequences exactly as written in the source, so a later
// phase's port of get_text_token can consume it. Decoding \n, \t, \uXXXX
// escapes is that later phase's job, not this one's.
package ql

import "unicode/utf8"

// Token is one lexical token together with the 1-indexed line and column
// of its first character, for later parse-error reporting (matching the
// C++ parser's error_output->add_parse_error(..., token.line_col().first)
// call sites — only the line is actually used downstream there, but both
// are tracked since that is the shape those call sites expect).
type Token struct {
	Text string
	Line int
	Col  int
}

// Lexer tokenizes a fixed, whole Overpass QL source string. It plays the
// role of the C++'s Tokenizer_Wrapper: constructing a Lexer eagerly scans
// the first token, Good reports whether a current token is available,
// Peek returns it without consuming, and Next consumes and returns it
// while advancing to the following token (Tokenizer_Wrapper's operator*
// and operator++ folded into one call, which reads more naturally in Go
// than mirroring the two separate operators).
type Lexer struct {
	src  string
	pos  int // byte offset in src of the next unread rune
	line int
	col  int

	cur    Token
	hasCur bool
}

// New constructs a Lexer over src and scans its first token.
func New(src string) *Lexer {
	l := &Lexer{src: src, line: 1, col: 1}
	l.advance()
	return l
}

// Good reports whether a current token is available (equivalently, whether
// Peek/Next would succeed).
func (l *Lexer) Good() bool {
	return l.hasCur
}

// Peek returns the current token without consuming it. ok is false once
// the input is exhausted.
func (l *Lexer) Peek() (Token, bool) {
	return l.cur, l.hasCur
}

// Next returns the current token and advances the lexer to the following
// one. ok is false once the input is exhausted (in which case the
// returned Token is the zero value).
func (l *Lexer) Next() (Token, bool) {
	t, ok := l.cur, l.hasCur
	if ok {
		l.advance()
	}
	return t, ok
}

func (l *Lexer) advance() {
	l.cur, l.hasCur = l.scan()
}

// scan skips inter-token trivia (whitespace and comments) and then reads
// exactly one token starting at l.pos, mirroring Tokenizer<In>::get's
// dispatch (map_ql_input.cc lines ~385-541).
func (l *Lexer) scan() (Token, bool) {
	l.skipTrivia()
	if l.pos >= len(l.src) {
		return Token{}, false
	}

	startPos := l.pos
	startLine, startCol := l.line, l.col
	r, sz := utf8.DecodeRuneInString(l.src[l.pos:])

	switch {
	case r == '_' || isAlpha(r):
		l.scanIdentifier()

	case isDigit(r) || r == '-':
		if !l.scanNumber(r, sz) {
			// Not a number after all (a lone '-' not followed by a digit
			// or '.') -- falls through to the "->" two-char probe.
			text := l.probeOp("->", "")
			return Token{Text: text, Line: startLine, Col: startCol}, true
		}

	case r == '\'':
		l.scanQuoted('\'')

	case r == '"':
		l.scanQuoted('"')

	case r == ':':
		text := l.probeOp("::", "")
		return Token{Text: text, Line: startLine, Col: startCol}, true
	case r == '=':
		text := l.probeOp("==", "")
		return Token{Text: text, Line: startLine, Col: startCol}, true
	case r == '!':
		text := l.probeOp("!=", "")
		return Token{Text: text, Line: startLine, Col: startCol}, true
	case r == '|':
		text := l.probeOp("||", "")
		return Token{Text: text, Line: startLine, Col: startCol}, true
	case r == '&':
		text := l.probeOp("&&", "")
		return Token{Text: text, Line: startLine, Col: startCol}, true
	case r == '<':
		text := l.probeOp("<<", "<=")
		return Token{Text: text, Line: startLine, Col: startCol}, true
	case r == '>':
		text := l.probeOp(">>", ">=")
		return Token{Text: text, Line: startLine, Col: startCol}, true

	default:
		// Everything else: one token per Unicode codepoint, using the C++'s
		// own leading-byte-only length detection (cppUTF8Len), not Go's
		// fully-validating utf8.DecodeRuneInString -- see cppUTF8Len's doc
		// comment for why the distinction is observable, not cosmetic.
		l.advanceCppBytes(cppUTF8Len(l.src[l.pos:]))
	}

	return Token{Text: l.src[startPos:l.pos], Line: startLine, Col: startCol}, true
}

// scanIdentifier consumes [A-Za-z_][A-Za-z0-9_]*. The leading rune has
// already been peeked (not consumed) by scan.
func (l *Lexer) scanIdentifier() {
	l.advanceRune()
	for {
		r, sz := l.peekRune()
		if sz == 0 || !(r == '_' || isAlpha(r) || isDigit(r)) {
			return
		}
		l.advanceRune()
	}
}

// scanNumber consumes a number token if the character at l.pos (already
// decoded as lead/leadSz but not yet consumed) starts one: a digit, or a
// '-' immediately followed by a digit or '.'. It reports whether a number
// was actually scanned; if not (a bare '-' not followed by a digit/'.'),
// it consumes nothing and the caller falls through to the "->" probe.
func (l *Lexer) scanNumber(lead rune, leadSz int) bool {
	isNum := isDigit(lead)
	if !isNum {
		r2, sz2 := l.peekRuneAt(l.pos + leadSz)
		isNum = sz2 > 0 && (isDigit(r2) || r2 == '.')
	}
	if !isNum {
		return false
	}

	l.advanceRune() // leading digit or '-'
	l.scanDigits()

	if r, sz := l.peekRune(); sz > 0 && r == '.' {
		l.advanceRune()
		l.scanDigits()
	}

	if r, sz := l.peekRune(); sz > 0 && r == 'e' {
		l.advanceRune()
		if r2, sz2 := l.peekRune(); sz2 > 0 && r2 == '-' {
			l.advanceRune()
		}
		l.scanDigits()
	}

	return true
}

// scanDigits consumes a (possibly empty) run of ASCII digits.
func (l *Lexer) scanDigits() {
	for {
		r, sz := l.peekRune()
		if sz == 0 || !isDigit(r) {
			return
		}
		l.advanceRune()
	}
}

// scanQuoted consumes a single- or double-quoted string token, including
// the surrounding quotes, treating '\' as escaping the following
// character (so an escaped quote doesn't end the string). If the input
// ends before a closing quote is found, whatever was scanned becomes the
// (unterminated) token text -- this can't loop forever since each
// iteration consumes at least one rune or returns.
func (l *Lexer) scanQuoted(quote rune) {
	l.advanceRune() // opening quote
	for {
		r, sz := l.peekRune()
		if sz == 0 {
			return // unterminated: EOF reached, take whatever's left
		}
		if r == quote {
			l.advanceRune() // closing quote
			return
		}
		if r == '\\' {
			l.advanceRune()
			if _, sz2 := l.peekRune(); sz2 > 0 {
				l.advanceRune() // the escaped character
			}
			continue
		}
		l.advanceRune()
	}
}

// probeOp implements Tokenizer<In>::probe: try probe1, else probe2 (if
// given), else fall back to a single-character token. Operators are all
// single-byte ASCII, so a raw byte-prefix comparison is sufficient and
// avoids re-decoding runes already known to be ASCII.
func (l *Lexer) probeOp(probe1, probe2 string) string {
	rest := l.src[l.pos:]
	if len(rest) >= 2 && rest[:2] == probe1 {
		l.advanceRune()
		l.advanceRune()
		return probe1
	}
	if probe2 != "" && len(rest) >= 2 && rest[:2] == probe2 {
		l.advanceRune()
		l.advanceRune()
		return probe2
	}
	l.advanceRune()
	return rest[:1]
}

// skipTrivia skips whitespace and comments between tokens. It is only
// ever called at a token boundary (from scan, before decoding the next
// token's leading rune) and never while a quoted-string token is being
// scanned, which is what makes a "//" or "/*" inside a string literal
// naturally not a comment start -- string tokens are consumed atomically
// by scanQuoted before skipTrivia is looked at again.
func (l *Lexer) skipTrivia() {
	for {
		r, sz := l.peekRune()
		if sz == 0 {
			return
		}
		if isSpace(r) {
			l.advanceRune()
			continue
		}
		if r == '/' {
			r2, sz2 := l.peekRuneAt(l.pos + sz)
			if sz2 > 0 && r2 == '/' {
				l.skipLineComment()
				continue
			}
			if sz2 > 0 && r2 == '*' {
				l.skipBlockComment()
				continue
			}
		}
		return
	}
}

// skipLineComment consumes a "//" line comment through and including its
// terminating newline, or through EOF if none is found.
func (l *Lexer) skipLineComment() {
	l.advanceRune() // '/'
	l.advanceRune() // '/'
	for {
		r, sz := l.peekRune()
		if sz == 0 {
			return
		}
		if r == '\n' {
			l.advanceRune()
			return
		}
		l.advanceRune()
	}
}

// skipBlockComment consumes a "/* ... */" block comment. An unterminated
// block comment consumes to EOF without error.
func (l *Lexer) skipBlockComment() {
	l.advanceRune() // '/'
	l.advanceRune() // '*'
	for {
		r, sz := l.peekRune()
		if sz == 0 {
			return // unterminated: consumed to EOF
		}
		if r == '*' {
			r2, sz2 := l.peekRuneAt(l.pos + sz)
			if sz2 > 0 && r2 == '/' {
				l.advanceRune() // '*'
				l.advanceRune() // '/'
				return
			}
		}
		l.advanceRune()
	}
}

// peekRune returns the rune at l.pos without consuming it, and its size in
// bytes. sz is 0 at EOF.
func (l *Lexer) peekRune() (rune, int) {
	return l.peekRuneAt(l.pos)
}

// peekRuneAt returns the rune at byte offset pos without consuming it.
// sz is 0 if pos is at or past EOF.
func (l *Lexer) peekRuneAt(pos int) (rune, int) {
	if pos >= len(l.src) {
		return 0, 0
	}
	r, sz := utf8.DecodeRuneInString(l.src[pos:])
	return r, sz
}

// advanceRune consumes and returns the rune at l.pos, updating line/col
// bookkeeping (1-indexed; a newline increments line and resets col to 1,
// matching the C++'s line_col() bookkeeping). It is a no-op at EOF.
func (l *Lexer) advanceRune() rune {
	r, sz := utf8.DecodeRuneInString(l.src[l.pos:])
	if sz == 0 {
		return 0
	}
	l.pos += sz
	if r == '\n' {
		l.line++
		l.col = 1
	} else {
		l.col++
	}
	return r
}

// cppUTF8Len reports how many bytes the "everything else" default token
// branch of Tokenizer<In>::get (map_ql_input.cc lines ~508-537) would
// consume for the byte at src[0], based purely on the leading byte's high
// bits and how many bytes remain in src -- not full UTF-8 validation.
// Continuation bytes are never checked, so a malformed leading byte
// followed by enough arbitrary following bytes is still blindly grouped
// into one multi-byte token, same as C++. This differs from
// utf8.DecodeRuneInString, which validates continuation bytes and rejects
// overlong/invalid sequences a byte at a time -- on malformed (not merely
// truncated) UTF-8 input, the two disagree on where token boundaries fall,
// which is an observable difference in the token stream, not just a
// diagnostic-column nicety, so it's reproduced exactly here rather than
// left as a "Go's stdlib is close enough" simplification.
func cppUTF8Len(src string) int {
	b := src[0]
	switch {
	case b&0x80 == 0:
		return 1
	case b&0xe0 == 0xc0:
		if len(src) >= 2 {
			return 2
		}
		return 1
	case b&0xf0 == 0xe0:
		if len(src) >= 3 {
			return 3
		}
		return 1
	case b&0xf8 == 0xf0:
		if len(src) >= 4 {
			return 4
		}
		return 1
	default:
		return 1
	}
}

// advanceCppBytes consumes exactly n raw bytes (not runes) from l.pos,
// updating line/col per byte exactly as Comment_Replacer::get does for
// every character it reads, including continuation bytes -- matching the
// C++ this deliberately does not decode n as a single rune first.
func (l *Lexer) advanceCppBytes(n int) string {
	start := l.pos
	for i := 0; i < n && l.pos < len(l.src); i++ {
		c := l.src[l.pos]
		l.pos++
		if c == '\n' {
			l.line++
			l.col = 1
		} else {
			l.col++
		}
	}
	return l.src[start:l.pos]
}

func isAlpha(r rune) bool {
	return (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z')
}

func isDigit(r rune) bool {
	return r >= '0' && r <= '9'
}

func isSpace(r rune) bool {
	switch r {
	case ' ', '\t', '\n', '\r', '\v', '\f':
		return true
	}
	return false
}
