package syntax

import (
	"context"
	"fmt"

	sitter "github.com/smacker/go-tree-sitter"
	"github.com/smacker/go-tree-sitter/golang"
)

// Parser wraps tree-sitter for Go source files.
type Parser struct {
	inner    *sitter.Parser
	language *sitter.Language
}

// NewParser creates a configured tree-sitter parser for Go.
func NewParser() *Parser {
	p := sitter.NewParser()
	lang := golang.GetLanguage()
	p.SetLanguage(lang)
	return &Parser{
		inner:    p,
		language: lang,
	}
}

// Parse parses Go source and returns the AST root node and source bytes.
func (p *Parser) Parse(ctx context.Context, src []byte) (*sitter.Node, error) {
	tree, err := p.inner.ParseCtx(ctx, nil, src)
	if err != nil {
		return nil, fmt.Errorf("tree-sitter parse: %w", err)
	}
	root := tree.RootNode()
	if root.HasError() {
		// Don't fail on parse errors — return what we have
	}
	return root, nil
}

// QueryMatches runs a tree-sitter S-expression query against a node.
func (p *Parser) QueryMatches(node *sitter.Node, src []byte, queryStr string) ([]*sitter.Node, error) {
	q, err := sitter.NewQuery([]byte(queryStr), p.language)
	if err != nil {
		return nil, fmt.Errorf("compiling query: %w", err)
	}

	qc := sitter.NewQueryCursor()
	qc.Exec(q, node)

	var nodes []*sitter.Node
	for {
		m, ok := qc.NextMatch()
		if !ok {
			break
		}
		for _, cap := range m.Captures {
			nodes = append(nodes, cap.Node)
		}
	}
	return nodes, nil
}

// NodeText returns the source text for a node.
func NodeText(node *sitter.Node, src []byte) string {
	return node.Content(src)
}

// NodeRange returns [startLine, endLine] (1-indexed) for a node.
func NodeRange(node *sitter.Node) [2]int {
	return [2]int{
		int(node.StartPoint().Row) + 1,
		int(node.EndPoint().Row) + 1,
	}
}

// ----- Canned queries -----

const queryFuncDecl = `
(function_declaration
  name: (identifier) @func.name
  parameters: (parameter_list) @func.params
  result: (_)? @func.result
  body: (block) @func.body) @func.decl
`

const queryMethodDecl = `
(method_declaration
  receiver: (parameter_list) @method.recv
  name: (field_identifier) @method.name
  parameters: (parameter_list) @method.params
  result: (_)? @method.result
  body: (block) @method.body) @method.decl
`

const queryTypeStruct = `
(type_declaration
  (type_spec
    name: (type_identifier) @struct.name
    type: (struct_type) @struct.body)) @struct.decl
`

const queryTypeInterface = `
(type_declaration
  (type_spec
    name: (type_identifier) @iface.name
    type: (interface_type) @iface.body)) @iface.decl
`

const queryVarDecl = `
(var_declaration) @var.decl
`

const queryGoStmt = `
(go_statement
  (call_expression) @goroutine.call) @goroutine
`

const queryCallExpr = `
(call_expression
  function: [
    (identifier) @call.func
    (selector_expression
      operand: (_) @call.recv
      field: (field_identifier) @call.method)
  ]) @call.expr
`
