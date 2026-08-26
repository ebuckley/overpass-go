// Package xmlquery is the XML query front-end: the second of the two ways to
// write an Overpass query, beside package ql.
//
// It is the port of dispatch/scripting_core.cc:108-140 (start, end and the
// statement stack they push and pop) and of the XML half of
// frontend/user_interface.cc:36-105 (autocomplete, which supplies the root
// tag a fragment does not have). Both are small, because all the work is
// somewhere else already: an XML query is nothing but the statement tree
// written out, so the parser is the XML tokenizer plus statement.Create and
// AddStatement.
//
// # Why this exists at all
//
// A statement's *type name* is an ordinary attribute value in XML and is an
// identifier in QL, and the QL tokenizer ends an identifier at a hyphen
// (map_ql_input.cc:391-396; get_identifier_token, tokenizer_utils.cc:72-93,
// refuses a quoted one). So `make type="min-value"` has no QL spelling. The
// C++'s own per-statement unit tests build their trees in C++ and name each
// case after what it tests, so 118 cases of the make and convert drivers were
// unreachable from this repository until this package existed. Phase 13a
// found that; Phase 17 (this package) removes it. See engine/unittests_*.go.
//
// # The document root
//
// `autocomplete` wraps a fragment that does not mention `<osm-script` in one,
// and prepends an XML declaration to a fragment that does. Both are ported
// exactly, including the extra line the declaration adds, because that line
// shifts every line number the parser reports and a ported error message must
// name the same line the C++ names.
//
// # The differences from the C++, all of them
//
//   - **A parse error is a static error.** The C++ has three construction-time
//     channels (encoding errors, parse errors, static errors) and stops
//     execution if any of them is not empty; diagnostics.ErrorOutput has one,
//     and package ql already folds its own parse errors into it. The message
//     of a malformed document is therefore Go's encoding/xml text, not
//     expat's XML_ErrorString.
//   - **Text that is not XML at all is refused, not run as QL.** The C++'s
//     parse_and_validate (scripting_core.cc:148-153) reads the first
//     non-whitespace character and sends the whole text to the map-QL parser
//     when it is not "<". Here the two front doors are separate calls
//     (engine.RunXML and engine.RunQL), so this one records a static error
//     instead of quietly parsing something else.
//   - **The text around a child is carried but almost never read.** Both the
//     C++ and this package hand a child's leading text to its parent's
//     add_statement/AddStatement. In the C++ nearly every parent then calls
//     assure_no_text on it; in this rewrite no statement's AddStatement looks
//     at the argument, because until now nothing could put text there — QL
//     always passes "". statement.Base.AddFinalText does check, so
//     `<print>x</print>` is a static error here as it is there, but
//     `<union>x<item/></union>` is one only there. That gap is in the
//     statements, not in this package, and this package is what exposes it.
//   - **The whole statement stack is not executed, only its front.** The C++
//     executes every statement left on the stack (osm3s_query.cc:253-255).
//     After autocomplete there is exactly one, unless the query supplies its
//     own declaration and then several root elements — which is not a
//     well-formed document, and which the stack rule ported below turns into
//     the C++'s own "cannot be subelement" static error anyway.
package xmlquery

import (
	"encoding/xml"
	"io"
	"strconv"
	"strings"

	"overpass-go/diagnostics"
	"overpass-go/statement"
)

// ParseScript parses a complete Overpass XML query and returns its root
// statement, or nil if the document produced none.
//
// The caller checks gs.Errors.HasStaticError() once afterwards and executes
// the returned root only if there is none — the contract every statement
// constructor in this rewrite already follows (§1.1). This is the XML twin of
// ql.ParseScript.
func ParseScript(src string, gs *statement.GlobalSettings) statement.Statement {
	doc, ok := autocomplete(src, gs.Errors)
	if !ok {
		return nil
	}

	// stack is the C++'s statement_stack_, texts is its text_stack: one
	// entry per open element, holding the character data that came before
	// that element's start tag. An unknown element name leaves a nil on the
	// stack, exactly as create_statement leaves a null pointer, so that the
	// document's shape survives the error.
	var stack []statement.Statement
	var texts []string
	var text strings.Builder

	dec := xml.NewDecoder(strings.NewReader(doc))
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			// Script_Parser::parse throws Parse_Error with expat's message,
			// and parse_and_validate catches it and adds it as a parse error
			// (scripting_core.cc:193-198). Everything parsed so far is kept,
			// as it is there.
			line, _ := dec.InputPos()
			gs.Errors.AddStaticError(parseErrorText(err, line))
			break
		}

		switch t := tok.(type) {
		case xml.StartElement:
			line, _ := dec.InputPos()
			attrs := make(map[string]string, len(t.Attr))
			for _, a := range t.Attr {
				attrs[a.Name.Local] = a.Value
			}
			stack = append(stack, statement.Create(t.Name.Local, line, attrs, gs))
			texts = append(texts, text.String())
			text.Reset()

		case xml.EndElement:
			if len(stack) > 1 {
				child := stack[len(stack)-1]
				if child != nil {
					child.AddFinalText(text.String())
					text.Reset()
				}
				stack = stack[:len(stack)-1]
				if parent := stack[len(stack)-1]; parent != nil && child != nil {
					parent.AddStatement(child, texts[len(texts)-1])
				}
				texts = texts[:len(texts)-1]
			} else if len(stack) == 1 && stack[0] != nil {
				stack[0].AddFinalText(text.String())
				text.Reset()
			}

		case xml.CharData:
			text.Write(t)
		}
	}

	if len(stack) == 0 {
		return nil
	}
	return stack[0]
}

// parseErrorText is the "line N: parse error: ..." shape Console_Output gives
// a Parse_Error (console_output.cc:33-38), with the line the parser had
// reached. The C++ message inside it is expat's; this one is Go's, since no
// two XML parsers word a malformed document the same way.
func parseErrorText(err error, line int) string {
	return "line " + strconv.Itoa(line) + ": parse error: " + err.Error()
}

// autocomplete ports the XML branch of user_interface.cc:36-105: it supplies
// the parts of a well-formed document that a query fragment leaves out. It
// answers with the document to parse and whether parsing should happen at all.
//
// The rule is the C++'s, character for character: skip leading whitespace;
// empty or whitespace-only input is an error; input whose first character is
// not "<" is not XML; input that already starts with "<?" is taken as it is;
// input that mentions "<osm-script" anywhere gets only a declaration line;
// anything else gets a declaration line and an `<osm-script>` root. The
// substring test is deliberately that crude in the C++ — a query with the
// word in a tag value takes the other branch — and is kept.
//
// The C++ writes the two remarks as encoding remarks and the two failures as
// encoding errors. This rewrite has neither channel, so a remark becomes a
// static remark and an error becomes a static error, which is what stops
// execution here (§1.8.1) as display_encoding_errors does there.
func autocomplete(input string, errs *diagnostics.ErrorOutput) (string, bool) {
	pos, lineNumber := 0, 1
	for pos < len(input) && isSpace(input[pos]) {
		if input[pos] == '\n' {
			lineNumber++
		}
		pos++
	}

	if pos == len(input) {
		if pos == 0 {
			errs.AddStaticError("Your input is empty.")
		} else {
			errs.AddStaticError("Your input contains only whitespace.")
		}
		return "", false
	}

	if input[pos] != '<' {
		// The C++ hands this to the map-QL parser instead; see the package
		// doc comment for why this front door refuses it.
		errs.AddStaticError("Your input does not start with a tag. Only an XML query can be parsed here.")
		return "", false
	}
	if strings.HasPrefix(input[pos:], "<?") {
		return input, true
	}

	if !strings.Contains(input, "<osm-script") {
		errs.AddStaticRemark("Your input starts with a tag but not the root tag. Thus, a line with the\n" +
			"datatype declaration and a line with the root tag 'osm-script' is\n" +
			"added. This shifts line numbering by " + strconv.Itoa(lineNumber-3) + " line(s).")
		return "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<osm-script>\n" +
			input[pos:] + "\n</osm-script>\n", true
	}

	errs.AddStaticRemark("Your input contains an 'osm-script' tag. Thus, a line with the\n" +
		"datatype declaration is added. This shifts line numbering by " +
		strconv.Itoa(lineNumber-2) + " line(s).")
	return "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n" + input[pos:], true
}

// isSpace is C's isspace over one byte, which is what the C++ loop uses.
func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\v' || c == '\f' || c == '\r'
}
