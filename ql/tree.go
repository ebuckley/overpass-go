// This file (tree.go) is Phase 10b: Tree/NodePtr, a generic
// precedence-climbing expression-tree builder ported from
// frontend/tokenizer_utils.cc/.h's Token_Tree/Token_Node_Ptr (lines 200-543
// of the .cc, 55-111 of the .h). It is deliberately not tied to any
// particular statement's semantics -- it is the shared data structure later
// sub-phases (10c's criterion argument lists like "(around:100)"/
// "(id:1,2,3)", and eventually the fuller evaluator expression language)
// build on top of, the same way find_leftmost_token/
// find_leftmost_but_one_token walk it directly for the simpler
// "key:value"/"key:v1,v2" criterion shape rather than through the
// function-call-shaped Assert*/FunctionName accessors below (those assume
// an "input.func(args)"/"func(args)" shape instead).
//
// Data model: an array-based tree (Tree.Nodes []Node), where index 0 is a
// permanent sentinel root node (Token == "", Lhs == Rhs == 0) and real
// content starts at index 1. Lhs/Rhs of 0 always means "no child" -- this
// is exactly the C++ representation (std::vector<Token_Node> plus 0-as-nil
// uint indices), preserved rather than translated into idiomatic Go
// pointers/nil, because later phases need to walk this tree structurally
// (index chains via NodePtr.Lhs()/Rhs()), not just query it through opaque
// methods.
//
// Parse errors are recorded via diagnostics.ErrorOutput.AddStaticError,
// this repo's existing convention for construction-time errors (see e.g.
// statements/around, statements/changed). One divergence from the C++:
// diagnostics.ErrorOutput's error channel is message-only, with no
// line-number parameter (unlike Error_Output::add_parse_error, which takes
// a line). This rewrite has no other statement or package that threads
// source-position information through diagnostics yet, so rather than
// widening shared infrastructure beyond this phase's scope, error messages
// here are recorded with their exact C++ text and the line/col information
// is simply not attached -- every Node still carries its own Line/Col (read
// from the originating Token), so that information isn't lost, just not
// yet plumbed into diagnostics.
package ql

import "github.com/ebuckley/overpass-go/diagnostics"

// Node is one node of a Tree: a token's text together with the line/col of
// its first character (mirroring Token.Line/Token.Col) and the tree indices
// of its left and right children. Lhs == 0 or Rhs == 0 means "no child" --
// index 0 is always the tree's sentinel root, which doubles as the nil
// value for child links everywhere else in the tree (ported verbatim from
// Token_Node's lhs/rhs uint fields, which rely on the same 0-is-root/
// 0-is-nil overload).
type Node struct {
	Token string
	Line  int
	Col   int
	Lhs   uint
	Rhs   uint
}

// Tree is an array-based expression tree built by NewTree or NewSplicedTree.
// Nodes[0] is always the sentinel root (Token == ""); the actual parsed
// content, if any, hangs off Nodes[0].Rhs. Ported from Token_Tree.
type Tree struct {
	Nodes []Node
}

// Root returns a NodePtr to the tree's sentinel root node (index 0). Its
// Rhs() is the actual top of the parsed content, mirroring how C++ call
// sites construct a default Token_Node_Ptr(tree) (pos 0) and immediately
// follow it with .rhs().
func (t *Tree) Root() NodePtr {
	return NodePtr{tree: t, pos: 0}
}

// isOpenBracket reports whether tok is one of the three bracket-opener
// token texts NewTree treats specially.
func isOpenBracket(tok string) bool {
	return tok == "(" || tok == "[" || tok == "{"
}

// isCloseBracket reports whether tok is one of the three bracket-closer
// token texts NewTree treats specially.
func isCloseBracket(tok string) bool {
	return tok == ")" || tok == "]" || tok == "}"
}

// operatorPriority returns the precedence-climbing priority of op, or 0 if
// op isn't a recognized operator (which is exactly what routes identifiers/
// numbers/strings into the leaf/operand branch of NewTree's loop, since
// prio > 0 is false for them). If unary is true, the table is bypassed
// entirely and 13 is returned regardless of op. Ported verbatim from
// operator_priority (tokenizer_utils.cc:200-236).
func operatorPriority(op string, unary bool) int {
	if unary {
		return 13
	}
	switch op {
	case ",":
		return 1
	case "=":
		return 2
	case "?":
		return 3
	case ":":
		return 4
	case "||":
		return 5
	case "&&":
		return 6
	case "==", "!=":
		return 7
	case "<", "<=", ">", ">=":
		return 8
	case "+", "-":
		return 10
	case "*", "/", "%":
		return 11
	case ".", "->":
		return 12
	case "!":
		return 13
	case "::":
		return 15
	default:
		return 0
	}
}

// NewTree builds a Tree from lex by operator-precedence (precedence
// climbing) parsing, stopping (without consuming) at a ";" or "->" token or
// at end of input. Ported from Token_Tree::Token_Tree(Tokenizer_Wrapper&,
// Error_Output*, bool) (tokenizer_utils.cc:239-323).
//
// If parenthesisExpected is true and an unmatched closing bracket is
// encountered (no corresponding opener anywhere on the current stack),
// parsing stops immediately and the tree built so far is returned, without
// consuming that token and without recording an error -- the caller (a
// later phase) is expected to itself consume/validate that closer. If
// parenthesisExpected is false, the same situation instead records an
// "Unmatched X" error and continues parsing, consuming the token.
//
// Quirk preserved exactly: a closing bracket is matched against the
// nearest opener of *any* of the three bracket kinds on the stack -- the
// specific closer type (")" vs "]" vs "}") is never checked against the
// specific opener type. "(a]" therefore closes cleanly with no error, the
// same as "(a)" would.
func NewTree(lex *Lexer, errs *diagnostics.ErrorOutput, parenthesisExpected bool) *Tree {
	t := &Tree{Nodes: []Node{{}}} // index 0: sentinel root
	stack := []uint{0}

	for {
		tok, ok := lex.Peek()
		if !ok || tok.Text == ";" || tok.Text == "->" {
			break
		}

		switch {
		case isOpenBracket(tok.Text):
			top := stack[len(stack)-1]
			idx := uint(len(t.Nodes))
			t.Nodes = append(t.Nodes, Node{Token: tok.Text, Line: tok.Line, Col: tok.Col, Lhs: t.Nodes[top].Rhs})
			t.Nodes[top].Rhs = idx
			stack = append(stack, idx)

		case isCloseBracket(tok.Text):
			stackPos := len(stack) - 1
			for stackPos >= 0 && !isOpenBracket(t.Nodes[stack[stackPos]].Token) {
				stackPos--
			}
			if stackPos < 0 {
				if parenthesisExpected {
					return t
				}
				errs.AddStaticError("Unmatched " + tok.Text)
			} else {
				stack = stack[:stackPos]
			}

		default:
			top := stack[len(stack)-1]
			prio := operatorPriority(tok.Text, false)
			// splitLeadingMinus (named unary_minus, misleadingly, in the
			// C++): the lexer always folds a leading '-' into a number
			// token when followed by a digit/'.', regardless of context
			// (Phase 10a's scanNumber). If we're in a position where a
			// left operand already exists, that folded token must
			// actually mean binary '-' applied to the remaining digits,
			// not a negative literal -- so split it back into a binary
			// '-' node plus a leaf for the digits after the leading '-'.
			splitLeadingMinus := false
			if len(tok.Text) >= 2 && tok.Text[0] == '-' && t.Nodes[top].Rhs != 0 {
				prio = 10
				splitLeadingMinus = true
			}

			if prio > 0 {
				stackPos := len(stack) - 1
				for stackPos > 0 {
					if operatorPriority(t.Nodes[stack[stackPos]].Token, false) < prio {
						break
					}
					stackPos--
				}
				stack = stack[:stackPos+1]
				top = stack[len(stack)-1]

				nodeText := tok.Text
				if splitLeadingMinus {
					nodeText = "-"
				}
				idx := uint(len(t.Nodes))
				t.Nodes = append(t.Nodes, Node{Token: nodeText, Line: tok.Line, Col: tok.Col, Lhs: t.Nodes[top].Rhs})
				t.Nodes[top].Rhs = idx
				stack = append(stack, idx)

				if splitLeadingMinus {
					remIdx := uint(len(t.Nodes))
					t.Nodes = append(t.Nodes, Node{Token: tok.Text[1:], Line: tok.Line, Col: tok.Col})
					t.Nodes[idx].Rhs = remIdx
				}
			} else if t.Nodes[top].Rhs == 0 {
				idx := uint(len(t.Nodes))
				t.Nodes = append(t.Nodes, Node{Token: tok.Text, Line: tok.Line, Col: tok.Col})
				t.Nodes[top].Rhs = idx
			} else {
				// Exact C++ text, including its missing space before
				// "found" -- tokenizer_utils.cc:310-311.
				errs.AddStaticError(`Operator expected, but "` + tok.Text + `"found.`)
			}
		}

		lex.Next() // consume
	}

	stackPos := len(stack) - 1
	for stackPos >= 0 && !isOpenBracket(t.Nodes[stack[stackPos]].Token) {
		stackPos--
	}
	if stackPos > 0 {
		errs.AddStaticError("Left " + t.Nodes[stack[stackPos]].Token + " not closed.")
	}

	return t
}

// NewSplicedTree builds a fresh Tree containing a copy of the subtree
// rooted at root, except that the single node exclude (matched by identity
// -- same underlying tree and index) is cut out and its own Rhs subtree (if
// any) is spliced directly into its place. Ported from
// Token_Tree::Token_Tree(const Token_Node_Ptr&, const Token_Node_Ptr&) plus
// its private helper add_tree_node (tokenizer_utils.cc:326-347).
func NewSplicedTree(root, exclude NodePtr) *Tree {
	t := &Tree{Nodes: []Node{{}}} // index 0: sentinel root
	result := t.addTreeNode(root, exclude)
	t.Nodes[0].Rhs = result
	return t
}

// addTreeNode recursively copies root's subtree into t, cutting exclude out
// (see NewSplicedTree) and returns the new tree's index for the copied (or
// spliced) node, or 0 if there is none.
func (t *Tree) addTreeNode(root, exclude NodePtr) uint {
	if root == exclude {
		if root.Get().Rhs == 0 {
			return 0
		}
		return t.addTreeNode(root.Rhs(), exclude)
	}

	src := root.Get()
	newNode := Node{Token: src.Token, Line: src.Line, Col: src.Col}
	if src.Lhs != 0 {
		newNode.Lhs = t.addTreeNode(root.Lhs(), exclude)
	}
	if src.Rhs != 0 {
		newNode.Rhs = t.addTreeNode(root.Rhs(), exclude)
	}
	t.Nodes = append(t.Nodes, newNode)
	return uint(len(t.Nodes) - 1)
}

// NodePtr is a (tree, index) pair pointing at one node of a Tree, mirroring
// Token_Node_Ptr. The zero value is not a valid NodePtr (its tree is nil);
// use Tree.Root or NewNodePtr to construct one. NodePtr is comparable with
// Go's native == (both fields -- a *Tree and a uint -- are comparable),
// which is exactly Token_Node_Ptr::operator==, so no separate Equal method
// is provided.
type NodePtr struct {
	tree *Tree
	pos  uint
}

// NewNodePtr constructs a NodePtr into tree at the given node index.
func NewNodePtr(tree *Tree, pos uint) NodePtr {
	return NodePtr{tree: tree, pos: pos}
}

// valid reports whether p actually addresses a node (mirrors the C++'s own
// repeated `tree && pos < tree->tree.size()` guards).
func (p NodePtr) valid() bool {
	return p.tree != nil && p.pos < uint(len(p.tree.Nodes))
}

// Get dereferences p, returning the Node it points at. Like the C++'s
// operator*/operator->, this does no bounds checking beyond what a plain
// slice index does -- callers holding a NodePtr derived from Tree.Root,
// Lhs, or Rhs always have a valid one, since Lhs()==0/Rhs()==0 point back
// at the ever-present sentinel root rather than off the end of the slice.
func (p NodePtr) Get() Node {
	return p.tree.Nodes[p.pos]
}

// Lhs returns a NodePtr to p's left child, navigating via p's current
// node's Lhs field (0 if there is no left child, which resolves to the
// tree's sentinel root -- see Get's comment).
func (p NodePtr) Lhs() NodePtr {
	return NodePtr{tree: p.tree, pos: p.Get().Lhs}
}

// Rhs returns a NodePtr to p's right child, navigating via p's current
// node's Rhs field (0 if there is no right child; see Lhs's comment).
func (p NodePtr) Rhs() NodePtr {
	return NodePtr{tree: p.tree, pos: p.Get().Rhs}
}

// FunctionName returns a pointer to the function-name token text for a node
// shaped like a function call: either p itself is a "(" node (a bare
// "func(...)" call, whose Lhs is the name), or p's Rhs is a "(" node (the
// "input.func(...)" shape, where p itself is the ".") whose Lhs is the
// name. Returns nil if p is invalid. Ported from
// Token_Node_Ptr::function_name (tokenizer_utils.cc:350-364) -- preserved
// exactly, including that any node which isn't literally "(" unconditionally
// falls through to the Rhs().Lhs() case (not just "." nodes); callers are
// expected to have called AssertIsFunction first, which is what actually
// rules out the other shapes.
func (p NodePtr) FunctionName() *string {
	if !p.valid() {
		return nil
	}
	if p.Get().Token == "(" {
		if p.Get().Lhs != 0 {
			s := p.Lhs().Get().Token
			return &s
		}
	}
	s := p.Rhs().Lhs().Get().Token
	return &s
}

// AssertIsFunction reports whether p is shaped like a function-call node --
// a bare "(" node with a non-compound Lhs (the function name), or a "."
// node whose Rhs is such a "(" node -- recording a parse error via errs and
// returning false for every way it fails to be. Ported from
// Token_Node_Ptr::assert_is_function (tokenizer_utils.cc:367-439); message
// text preserved verbatim.
func (p NodePtr) AssertIsFunction(errs *diagnostics.ErrorOutput) bool {
	if p.valid() {
		switch p.Get().Token {
		case "(":
			if p.Get().Lhs == 0 {
				errs.AddStaticError("Function expected, but no function name found")
				return false
			}
			l := p.Lhs()
			if l.Get().Lhs != 0 || l.Get().Rhs != 0 {
				errs.AddStaticError("Function name expected, compound expression found")
				return false
			}
			return true

		case ".":
			if p.Get().Rhs == 0 {
				errs.AddStaticError(`Function expected, but token right of "." is void`)
				return false
			}
			r := p.Rhs()
			if r.Get().Token != "(" {
				errs.AddStaticError(`Function left parenthesis expected, but "` + r.Get().Token + `" found.`)
				return false
			}
			if r.Get().Lhs == 0 {
				errs.AddStaticError("Function expected, but no function name found")
				return false
			}
			l := r.Lhs()
			if l.Get().Lhs != 0 || l.Get().Rhs != 0 {
				errs.AddStaticError("Function name expected, compound expression found")
				return false
			}
			return true
		}
	}

	if p.valid() {
		errs.AddStaticError(`Function expected, but "` + p.Get().Token + `" found.`)
	} else {
		errs.AddStaticError("Function expected, but void token found.")
	}
	return false
}

// AssertHasInputSet reports whether p has (if expected is true) or
// correctly lacks (if expected is false) an explicit input-set prefix --
// the "input." part of "input.func(...)". Assumes p has already passed
// AssertIsFunction (its doc comment: "we assume this is a function
// already, to avoid double-checking"). Ported from
// Token_Node_Ptr::assert_has_input_set (tokenizer_utils.cc:442-491);
// preserves the C++'s lack of a final else-error branch -- a p that is
// neither "(" nor "." (which AssertIsFunction should already have ruled
// out for any caller following the intended protocol) silently returns
// false with no error recorded.
func (p NodePtr) AssertHasInputSet(errs *diagnostics.ErrorOutput, expected bool) bool {
	switch p.Get().Token {
	case "(":
		if expected {
			errs.AddStaticError("Input set expected, but only function name found")
			return false
		}
		return true

	case ".":
		if p.Get().Lhs == 0 {
			errs.AddStaticError(`Input set expected, but token left of "." is void`)
			return false
		}
		if expected {
			l := p.Lhs()
			if l.Get().Lhs != 0 || l.Get().Rhs != 0 {
				errs.AddStaticError("Input set expected, compound expression found")
				return false
			}
			return true
		}
		if name := p.FunctionName(); name != nil {
			errs.AddStaticError(*name + "(...) cannot have an input set")
		} else {
			errs.AddStaticError("Void function cannot have an input set")
		}
		return false
	}

	return false
}

// AssertHasArguments reports whether p has (if expected is true) or
// correctly lacks (if expected is false) one or more arguments. Assumes p
// has already passed AssertIsFunction. Ported from
// Token_Node_Ptr::assert_has_arguments (tokenizer_utils.cc:494-526): for a
// "."-shaped node, the argument list lives one level down, off the "("
// node's own Rhs (p.Rhs().Rhs()), not directly off p.Rhs.
func (p NodePtr) AssertHasArguments(errs *diagnostics.ErrorOutput, expected bool) bool {
	var hasArguments bool
	if p.Get().Token != "." {
		hasArguments = p.Get().Rhs != 0
	} else {
		hasArguments = p.Rhs().Get().Rhs != 0
	}

	if hasArguments {
		if expected {
			return true
		}
		if name := p.FunctionName(); name != nil {
			errs.AddStaticError(*name + "(...) does not accept any arguments")
		} else {
			errs.AddStaticError("Void function does not accept any arguments")
		}
		return false
	}

	if !expected {
		return true
	}
	if name := p.FunctionName(); name != nil {
		errs.AddStaticError(*name + "(...) must have one or more arguments")
	} else {
		errs.AddStaticError("Void function must have one or more arguments")
	}
	return false
}

// FindLeftmostToken walks p.Lhs() chains down to the leftmost node with no
// further left child, and returns it. Ported from find_leftmost_token
// (tokenizer_utils.cc:529-535).
func FindLeftmostToken(p NodePtr) NodePtr {
	for p.Get().Lhs != 0 {
		p = p.Lhs()
	}
	return p
}

// FindLeftmostButOne walks p.Lhs() chains down to the leftmost node that
// still has a left child (i.e. stops one step short of what
// FindLeftmostToken would return). Ported from
// find_leftmost_but_one_token (tokenizer_utils.cc:538-544).
func FindLeftmostButOne(p NodePtr) NodePtr {
	for p.Get().Lhs != 0 && p.Lhs().Get().Lhs != 0 {
		p = p.Lhs()
	}
	return p
}
