package syntax

import (
	"context"
	"fmt"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"

	"github.com/go-defect-checker/internal/diff"
)

// UnitKind classifies the type of a syntax unit.
type UnitKind string

const (
	UnitKindFunc      UnitKind = "Func"
	UnitKindMethod    UnitKind = "Method"
	UnitKindStruct    UnitKind = "Struct"
	UnitKindInterface UnitKind = "Interface"
	UnitKindVar       UnitKind = "Var"
)

// SigDiff captures parameter/return type changes.
type SigDiff struct {
	OldSignature string
	NewSignature string
}

// ChangeUnit is the core abstraction: one changed semantic unit with old/new context.
type ChangeUnit struct {
	ID            string // pkg.Type.Method full qualified name
	Kind          UnitKind
	ChangeType    diff.ChangeType
	OldCode       string
	NewCode       string
	Callers       []string
	Callees       []string
	RefTypes      []string
	SignatureDiff *SigDiff
	File          string
	LineRange     [2]int // in new version
	PackageName   string
}

// Analyzer extracts ChangeUnits from old/new source pairs.
type Analyzer struct {
	parser *Parser
}

// NewAnalyzer creates a new syntax analyzer.
func NewAnalyzer() *Analyzer {
	return &Analyzer{parser: NewParser()}
}

// fileUnit is a parsed file's top-level declarations.
type fileUnit struct {
	src   []byte
	root  *sitter.Node
	funcs []*sitter.Node
	meths []*sitter.Node
	types []*sitter.Node
	iface []*sitter.Node
	vars  []*sitter.Node
}

func (a *Analyzer) parseFile(ctx context.Context, src []byte) (*fileUnit, error) {
	root, err := a.parser.Parse(ctx, src)
	if err != nil {
		return nil, err
	}
	fu := &fileUnit{src: src, root: root}

	fu.funcs, _ = a.parser.QueryMatches(root, src, `(function_declaration) @fn`)
	fu.meths, _ = a.parser.QueryMatches(root, src, `(method_declaration) @m`)
	fu.types, _ = a.parser.QueryMatches(root, src, `(type_declaration (type_spec type: (struct_type))) @s`)
	fu.iface, _ = a.parser.QueryMatches(root, src, `(type_declaration (type_spec type: (interface_type))) @i`)
	fu.vars, _ = a.parser.QueryMatches(root, src, `(var_declaration) @v`)

	return fu, nil
}

// pkgName extracts the package name from source.
func pkgName(src []byte) string {
	lines := strings.SplitN(string(src), "\n", 10)
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "package ") {
			return strings.Fields(l)[1]
		}
	}
	return "unknown"
}

// nodeName returns the identifier name of a declaration node.
func nodeName(node *sitter.Node, src []byte) string {
	for i := 0; i < int(node.NamedChildCount()); i++ {
		child := node.NamedChild(i)
		t := child.Type()
		if t == "identifier" || t == "field_identifier" || t == "type_identifier" {
			return NodeText(child, src)
		}
	}
	return NodeText(node, src)
}

// receiverName returns the receiver type name for a method_declaration.
func receiverName(node *sitter.Node, src []byte) string {
	for i := 0; i < int(node.NamedChildCount()); i++ {
		child := node.NamedChild(i)
		if child.Type() == "parameter_list" {
			// first param in receiver list
			for j := 0; j < int(child.NamedChildCount()); j++ {
				param := child.NamedChild(j)
				if param.Type() == "parameter_declaration" {
					// type child
					for k := 0; k < int(param.NamedChildCount()); k++ {
						tc := param.NamedChild(k)
						if tc.Type() == "type_identifier" || tc.Type() == "pointer_type" {
							txt := NodeText(tc, src)
							txt = strings.TrimPrefix(txt, "*")
							return txt
						}
					}
				}
			}
			break
		}
	}
	return ""
}

// extractCallees extracts function/method calls within a node.
func (a *Analyzer) extractCallees(node *sitter.Node, src []byte) []string {
	nodes, _ := a.parser.QueryMatches(node, src, queryCallExpr)
	seen := map[string]bool{}
	var result []string
	for _, n := range nodes {
		txt := NodeText(n, src)
		// Trim to just the call target (before '(')
		if idx := strings.Index(txt, "("); idx > 0 {
			txt = txt[:idx]
		}
		if !seen[txt] {
			seen[txt] = true
			result = append(result, txt)
		}
	}
	return result
}

// AnalyzeChanges builds ChangeUnits from file-level changes.
func (a *Analyzer) AnalyzeChanges(ctx context.Context, fc diff.FileChange, oldSrc, newSrc []byte) ([]ChangeUnit, error) {
	var units []ChangeUnit

	switch fc.ChangeType {
	case diff.ChangeTypeAdd:
		// All declarations in new file are "added"
		fu, err := a.parseFile(ctx, newSrc)
		if err != nil {
			return nil, fmt.Errorf("parsing new file %s: %w", fc.NewPath, err)
		}
		pkg := pkgName(newSrc)
		units = append(units, a.extractAdded(fu, newSrc, fc.NewPath, pkg)...)

	case diff.ChangeTypeDelete:
		// All declarations in old file are "deleted"
		fu, err := a.parseFile(ctx, oldSrc)
		if err != nil {
			return nil, fmt.Errorf("parsing old file %s: %w", fc.OldPath, err)
		}
		pkg := pkgName(oldSrc)
		units = append(units, a.extractDeleted(fu, oldSrc, fc.OldPath, pkg)...)

	default:
		// Rename/Modify/Copy: diff old vs new
		oldFu, err := a.parseFile(ctx, oldSrc)
		if err != nil {
			return nil, fmt.Errorf("parsing old file: %w", err)
		}
		newFu, err := a.parseFile(ctx, newSrc)
		if err != nil {
			return nil, fmt.Errorf("parsing new file: %w", err)
		}
		units = a.diffFiles(ctx, fc, oldFu, oldSrc, newFu, newSrc)
	}

	return units, nil
}

func (a *Analyzer) extractAdded(fu *fileUnit, src []byte, filePath, pkg string) []ChangeUnit {
	var units []ChangeUnit
	for _, node := range fu.funcs {
		name := nodeName(node, src)
		cu := ChangeUnit{
			ID:          fmt.Sprintf("%s.%s", pkg, name),
			Kind:        UnitKindFunc,
			ChangeType:  diff.ChangeTypeAdd,
			NewCode:     NodeText(node, src),
			File:        filePath,
			LineRange:   NodeRange(node),
			PackageName: pkg,
			Callees:     a.extractCallees(node, src),
		}
		units = append(units, cu)
	}
	for _, node := range fu.meths {
		recv := receiverName(node, src)
		name := ""
		for i := 0; i < int(node.NamedChildCount()); i++ {
			child := node.NamedChild(i)
			if child.Type() == "field_identifier" {
				name = NodeText(child, src)
				break
			}
		}
		cu := ChangeUnit{
			ID:          fmt.Sprintf("%s.%s.%s", pkg, recv, name),
			Kind:        UnitKindMethod,
			ChangeType:  diff.ChangeTypeAdd,
			NewCode:     NodeText(node, src),
			File:        filePath,
			LineRange:   NodeRange(node),
			PackageName: pkg,
			Callees:     a.extractCallees(node, src),
		}
		units = append(units, cu)
	}
	for _, node := range fu.types {
		name := nodeName(node, src)
		cu := ChangeUnit{
			ID:          fmt.Sprintf("%s.%s", pkg, name),
			Kind:        UnitKindStruct,
			ChangeType:  diff.ChangeTypeAdd,
			NewCode:     NodeText(node, src),
			File:        filePath,
			LineRange:   NodeRange(node),
			PackageName: pkg,
		}
		units = append(units, cu)
	}
	for _, node := range fu.iface {
		name := nodeName(node, src)
		cu := ChangeUnit{
			ID:          fmt.Sprintf("%s.%s", pkg, name),
			Kind:        UnitKindInterface,
			ChangeType:  diff.ChangeTypeAdd,
			NewCode:     NodeText(node, src),
			File:        filePath,
			LineRange:   NodeRange(node),
			PackageName: pkg,
		}
		units = append(units, cu)
	}
	return units
}

func (a *Analyzer) extractDeleted(fu *fileUnit, src []byte, filePath, pkg string) []ChangeUnit {
	var units []ChangeUnit
	for _, node := range fu.funcs {
		name := nodeName(node, src)
		cu := ChangeUnit{
			ID:          fmt.Sprintf("%s.%s", pkg, name),
			Kind:        UnitKindFunc,
			ChangeType:  diff.ChangeTypeDelete,
			OldCode:     NodeText(node, src),
			File:        filePath,
			LineRange:   NodeRange(node),
			PackageName: pkg,
		}
		units = append(units, cu)
	}
	// Similar for methods/types/interfaces (abbreviated for clarity)
	return units
}

func (a *Analyzer) diffFiles(ctx context.Context, fc diff.FileChange, oldFu *fileUnit, oldSrc []byte, newFu *fileUnit, newSrc []byte) []ChangeUnit {
	filePath := fc.NewPath
	if filePath == "" {
		filePath = fc.OldPath
	}
	pkg := pkgName(newSrc)

	// Build name->node maps for old and new
	oldFuncs := nodeMap(oldFu.funcs, oldSrc)
	newFuncs := nodeMap(newFu.funcs, newSrc)
	oldMeths := methMap(oldFu.meths, oldSrc)
	newMeths := methMap(newFu.meths, newSrc)
	oldTypes := nodeMap(oldFu.types, oldSrc)
	newTypes := nodeMap(newFu.types, newSrc)
	oldIface := nodeMap(oldFu.iface, oldSrc)
	newIface := nodeMap(newFu.iface, newSrc)

	// Build set of changed line ranges from hunks
	changedNewLines := map[int]bool{}
	for _, h := range fc.Hunks {
		for i := h.NewStart; i < h.NewStart+h.NewCount; i++ {
			changedNewLines[i] = true
		}
	}

	var units []ChangeUnit

	// Functions
	for name, newNode := range newFuncs {
		newCode := NodeText(newNode, newSrc)
		lr := NodeRange(newNode)
		if oldNode, exists := oldFuncs[name]; exists {
			oldCode := NodeText(oldNode, oldSrc)
			if oldCode == newCode {
				continue // no change
			}
			if !overlapsChangedLines(lr, changedNewLines) {
				continue
			}
			cu := ChangeUnit{
				ID:          fmt.Sprintf("%s.%s", pkg, name),
				Kind:        UnitKindFunc,
				ChangeType:  diff.ChangeTypeModify,
				OldCode:     oldCode,
				NewCode:     newCode,
				File:        filePath,
				LineRange:   lr,
				PackageName: pkg,
				Callees:     a.extractCallees(newNode, newSrc),
			}
			units = append(units, cu)
		} else {
			cu := ChangeUnit{
				ID:          fmt.Sprintf("%s.%s", pkg, name),
				Kind:        UnitKindFunc,
				ChangeType:  diff.ChangeTypeAdd,
				NewCode:     newCode,
				File:        filePath,
				LineRange:   lr,
				PackageName: pkg,
				Callees:     a.extractCallees(newNode, newSrc),
			}
			units = append(units, cu)
		}
	}
	for name, oldNode := range oldFuncs {
		if _, exists := newFuncs[name]; !exists {
			cu := ChangeUnit{
				ID:          fmt.Sprintf("%s.%s", pkg, name),
				Kind:        UnitKindFunc,
				ChangeType:  diff.ChangeTypeDelete,
				OldCode:     NodeText(oldNode, oldSrc),
				File:        filePath,
				PackageName: pkg,
			}
			units = append(units, cu)
		}
	}

	// Methods
	for key, newNode := range newMeths {
		newCode := NodeText(newNode, newSrc)
		lr := NodeRange(newNode)
		if oldNode, exists := oldMeths[key]; exists {
			oldCode := NodeText(oldNode, oldSrc)
			if oldCode == newCode {
				continue
			}
			if !overlapsChangedLines(lr, changedNewLines) {
				continue
			}
			parts := strings.SplitN(key, ".", 2)
			id := fmt.Sprintf("%s.%s", pkg, key)
			_ = parts
			cu := ChangeUnit{
				ID:          id,
				Kind:        UnitKindMethod,
				ChangeType:  diff.ChangeTypeModify,
				OldCode:     oldCode,
				NewCode:     newCode,
				File:        filePath,
				LineRange:   lr,
				PackageName: pkg,
				Callees:     a.extractCallees(newNode, newSrc),
			}
			units = append(units, cu)
		} else {
			cu := ChangeUnit{
				ID:          fmt.Sprintf("%s.%s", pkg, key),
				Kind:        UnitKindMethod,
				ChangeType:  diff.ChangeTypeAdd,
				NewCode:     newCode,
				File:        filePath,
				LineRange:   lr,
				PackageName: pkg,
				Callees:     a.extractCallees(newNode, newSrc),
			}
			units = append(units, cu)
		}
	}

	// Structs
	for name, newNode := range newTypes {
		newCode := NodeText(newNode, newSrc)
		lr := NodeRange(newNode)
		if oldNode, exists := oldTypes[name]; exists {
			oldCode := NodeText(oldNode, oldSrc)
			if oldCode == newCode || !overlapsChangedLines(lr, changedNewLines) {
				continue
			}
			cu := ChangeUnit{
				ID:          fmt.Sprintf("%s.%s", pkg, name),
				Kind:        UnitKindStruct,
				ChangeType:  diff.ChangeTypeModify,
				OldCode:     oldCode,
				NewCode:     newCode,
				File:        filePath,
				LineRange:   lr,
				PackageName: pkg,
			}
			units = append(units, cu)
		} else {
			cu := ChangeUnit{
				ID:          fmt.Sprintf("%s.%s", pkg, name),
				Kind:        UnitKindStruct,
				ChangeType:  diff.ChangeTypeAdd,
				NewCode:     newCode,
				File:        filePath,
				LineRange:   lr,
				PackageName: pkg,
			}
			units = append(units, cu)
		}
	}

	// Interfaces
	for name, newNode := range newIface {
		newCode := NodeText(newNode, newSrc)
		lr := NodeRange(newNode)
		if oldNode, exists := oldIface[name]; exists {
			oldCode := NodeText(oldNode, oldSrc)
			if oldCode == newCode || !overlapsChangedLines(lr, changedNewLines) {
				continue
			}
			cu := ChangeUnit{
				ID:          fmt.Sprintf("%s.%s", pkg, name),
				Kind:        UnitKindInterface,
				ChangeType:  diff.ChangeTypeModify,
				OldCode:     oldCode,
				NewCode:     newCode,
				File:        filePath,
				LineRange:   lr,
				PackageName: pkg,
			}
			units = append(units, cu)
		} else {
			cu := ChangeUnit{
				ID:          fmt.Sprintf("%s.%s", pkg, name),
				Kind:        UnitKindInterface,
				ChangeType:  diff.ChangeTypeAdd,
				NewCode:     newCode,
				File:        filePath,
				LineRange:   lr,
				PackageName: pkg,
			}
			units = append(units, cu)
		}
	}

	_ = ctx
	return units
}

func nodeMap(nodes []*sitter.Node, src []byte) map[string]*sitter.Node {
	m := map[string]*sitter.Node{}
	for _, n := range nodes {
		name := nodeName(n, src)
		m[name] = n
	}
	return m
}

func methMap(nodes []*sitter.Node, src []byte) map[string]*sitter.Node {
	m := map[string]*sitter.Node{}
	for _, n := range nodes {
		recv := receiverName(n, src)
		name := ""
		for i := 0; i < int(n.NamedChildCount()); i++ {
			child := n.NamedChild(i)
			if child.Type() == "field_identifier" {
				name = NodeText(child, src)
				break
			}
		}
		key := fmt.Sprintf("%s.%s", recv, name)
		m[key] = n
	}
	return m
}

func overlapsChangedLines(lr [2]int, changed map[int]bool) bool {
	for l := lr[0]; l <= lr[1]; l++ {
		if changed[l] {
			return true
		}
	}
	return false
}
