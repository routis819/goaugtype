package analyzer

import (
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/analysis"
)

const (
	Directive              = "goaugtype"
	DirectiveCommentPrefix = "//" + Directive + ":sum"
)

var Analyzer = &analysis.Analyzer{
	Name:      "goaugtype",
	Doc:       "reports non-exhaustive type switches and invalid assignments on sum types",
	Run:       run,
	FactTypes: []analysis.Fact{new(SumTypeFact)},
}

func printErrs(errs []augtError, pass *analysis.Pass) {
	for _, e := range errs {
		pass.Reportf(e.pos, "%v", e.err)
	}
}

func run(pass *analysis.Pass) (any, error) {
	// A file without comments can still use sums declared elsewhere.
	// Skip only when the whole package has neither comments nor facts.
	hasComments := slices.ContainsFunc(pass.Files, func(f *ast.File) bool { return len(f.Comments) > 0 })
	if !hasComments && len(pass.AllObjectFacts()) == 0 {
		return nil, nil
	}
	col, reg := collectInfo(pass)
	printErrs(col.errs, pass)
	errs := check(pass.TypesInfo, col, reg)
	printErrs(errs, pass)

	return nil, nil
}

type augtError struct {
	err error
	pos token.Pos
}

type goAugADTDecl struct {
	sumtype   string
	permitted []string
	// pos is the position of the directive comment.
	// It is required to evaluate imported types correctly within the file scope.
	pos token.Pos
}

// parseAdtDeclCmt parses the comment group and returns the permitted types and the position of the directive.
func parseAdtDeclCmt(cmtgrps []*ast.CommentGroup) ([]string, token.Pos, error) {
	adtDeclLine := ""
	var pos token.Pos
SEARCHING:
	for _, cmtgrp := range cmtgrps {
		for _, cmt := range cmtgrp.List {
			if after, ok := strings.CutPrefix(cmt.Text, DirectiveCommentPrefix); ok {
				if after == "" || after[0] == ' ' || after[0] == '\t' {
					pos = cmt.Pos()
					adtDeclLine = after
					break SEARCHING
				}
			}
		}
	}
	if pos == token.NoPos {
		return nil, token.NoPos, nil
	}
	if strings.TrimSpace(adtDeclLine) == "" {
		return nil, pos, errors.New("invalid goaugtype directive: empty type list")
	}
	items := strings.Split(adtDeclLine, "|")
	for i := range items {
		items[i] = strings.TrimSpace(items[i])
		if items[i] == "" {
			return nil, pos, errors.New("invalid goaugtype directive: empty union term")
		}
	}

	return items, pos, nil
}

func analysisTypeSpecWithCmt(cmtmap ast.CommentMap, tspc *ast.TypeSpec) ([]goAugADTDecl, token.Pos, error) {
	cmt, ok := cmtmap[tspc]
	if !ok {
		return nil, token.NoPos, nil
	}
	permitted, pos, err := parseAdtDeclCmt(cmt)
	if err != nil {
		return nil, pos, err
	}
	if permitted == nil || tspc.Name == nil {
		return nil, token.NoPos, nil
	}

	return []goAugADTDecl{{sumtype: tspc.Name.Name, permitted: permitted, pos: pos}}, pos, nil
}

func analysisTypeDeclWithCmt(cmtmap ast.CommentMap, v *ast.GenDecl) ([]goAugADTDecl, token.Pos, error) {
	cmt, ok := cmtmap[v]
	if !ok {
		return nil, token.NoPos, nil
	}
	permitted, pos, err := parseAdtDeclCmt(cmt)
	if err != nil {
		return nil, pos, err
	}
	if permitted == nil {
		return nil, token.NoPos, nil
	}
	if len(v.Specs) != 1 {
		return nil, pos, errors.New("invalid goaugtype directive on grouped type declaration: attach directive to individual type spec")
	}
	tspc, ok := v.Specs[0].(*ast.TypeSpec)
	if !ok || tspc.Name == nil {
		return nil, token.NoPos, nil
	}

	return []goAugADTDecl{{sumtype: tspc.Name.Name, permitted: permitted, pos: pos}}, pos, nil
}

type source struct {
	cmtmap ast.CommentMap
}

type collected struct {
	adtDecls []goAugADTDecl

	declAssigns     []*ast.ValueSpec
	assignStmts     []*ast.AssignStmt
	typeSwitchStmts []*ast.TypeSwitchStmt
	callExprs       []*ast.CallExpr
	funcDecls       []*ast.FuncDecl
	funcLits        []*ast.FuncLit
	compositeLits   []*ast.CompositeLit
	sendStmts       []*ast.SendStmt
	typeAssertExprs []*ast.TypeAssertExpr

	errs []augtError
}

type inspector struct {
	src source
	col collected
}

func (ispt *inspector) inspect(n ast.Node) bool {
	switch v := n.(type) {
	case *ast.CallExpr:
		ispt.col.callExprs = append(ispt.col.callExprs, v)
	case *ast.AssignStmt:
		ispt.col.assignStmts = append(ispt.col.assignStmts, v)
	case *ast.FuncDecl:
		ispt.col.funcDecls = append(ispt.col.funcDecls, v)
	case *ast.FuncLit:
		ispt.col.funcLits = append(ispt.col.funcLits, v)
	case *ast.CompositeLit:
		ispt.col.compositeLits = append(ispt.col.compositeLits, v)
	case *ast.SendStmt:
		ispt.col.sendStmts = append(ispt.col.sendStmts, v)
	case *ast.GenDecl:
		switch v.Tok {
		case token.TYPE:
			d, pos, err := analysisTypeDeclWithCmt(ispt.src.cmtmap, v)
			if err != nil {
				if !pos.IsValid() {
					pos = v.Pos()
				}
				ispt.col.errs = append(ispt.col.errs, augtError{err: err, pos: pos})
				break
			}
			ispt.col.adtDecls = append(ispt.col.adtDecls, d...)
		case token.VAR:
			for _, spc := range v.Specs {
				if vspc, ok := spc.(*ast.ValueSpec); ok && len(vspc.Values) > 0 {
					ispt.col.declAssigns = append(ispt.col.declAssigns, vspc)
				}
			}
		}
	case *ast.TypeSpec:
		d, pos, err := analysisTypeSpecWithCmt(ispt.src.cmtmap, v)
		if err != nil {
			if !pos.IsValid() {
				pos = v.Pos()
			}
			ispt.col.errs = append(ispt.col.errs, augtError{err: err, pos: pos})
			break
		}
		ispt.col.adtDecls = append(ispt.col.adtDecls, d...)
	case *ast.TypeSwitchStmt:
		ispt.col.typeSwitchStmts = append(ispt.col.typeSwitchStmts, v)
	case *ast.TypeAssertExpr:
		if v.Type != nil {
			ispt.col.typeAssertExprs = append(ispt.col.typeAssertExprs, v)
		}
	default:
		break
	}

	return true
}

// [goaugtype] A type parameter matches its type argument at run time.
// Its underlying interface only describes the constraint.
func matchInterface(t types.Type) *types.Interface {
	if _, ok := types.Unalias(t).(*types.TypeParam); ok {
		return nil
	}
	iface, _ := t.Underlying().(*types.Interface)
	return iface
}

// coveringInterface returns the first interface case covering all dynamic types of t.
func coveringInterface(ifaces []types.Type, t types.Type) types.Type {
	for _, prev := range ifaces {
		if iface, ok := prev.Underlying().(*types.Interface); ok && types.Implements(t, iface) {
			return prev
		}
	}
	return nil
}

func checkTypeSwitch(tinfo *types.Info, col collected, reg *Registry) []augtError {
	var errs []augtError

	for _, stmt := range col.typeSwitchStmts {
		var targetExpr ast.Expr

		// 1. Identify the target expression of the switch
		switch t := stmt.Assign.(type) {
		case *ast.AssignStmt: // switch v := x.(type)
			if len(t.Rhs) > 0 {
				if ta, ok := t.Rhs[0].(*ast.TypeAssertExpr); ok {
					targetExpr = ta.X
				}
			}
		case *ast.ExprStmt: // switch x.(type)
			if ta, ok := t.X.(*ast.TypeAssertExpr); ok {
				targetExpr = ta.X
			}
		}

		if targetExpr == nil {
			continue
		}

		// 2. Resolve type of the target expression
		targetType := tinfo.TypeOf(targetExpr)
		if targetType == nil {
			continue
		}
		sumt := reg.Lookup(targetType)
		if sumt == nil {
			continue
		}

		// 3. Track accepted case types for both shadowing and exhaustiveness.
		var seenConcrete []types.Type
		var seenIfaces []types.Type
		nilHandled := false
		var defaultClause *ast.CaseClause

		// 4. Iterate through all cases
		for _, bdstmt := range stmt.Body.List {
			clause, ok := bdstmt.(*ast.CaseClause)
			if !ok {
				continue
			}

			// default clause
			if len(clause.List) == 0 {
				defaultClause = clause
				continue
			}

			// Check each type in the case list (case A, B:)
			for _, expr := range clause.List {
				tv, ok := tinfo.Types[expr]
				if !ok {
					continue
				}

				if tv.IsNil() || (tv.Type != nil && types.Identical(tv.Type, types.Typ[types.UntypedNil])) {
					if nilHandled {
						errs = append(errs, augtError{
							err: fmt.Errorf("duplicate or shadowed type switch case: nil"),
							pos: expr.Pos(),
						})
					}
					nilHandled = true
					continue
				}

				if tv.Type != nil {
					if !sumt.IsPermittedCaseType(reg, tv.Type) {
						errs = append(errs, augtError{
							err: fmt.Errorf("invalid type switch case: %s", getCanonicalName(tv.Type)),
							pos: expr.Pos(),
						})
						continue
					}

					// Check shadowing against previously seen cases
					if containsType(seenConcrete, tv.Type) || containsType(seenIfaces, tv.Type) {
						errs = append(errs, augtError{
							err: fmt.Errorf("shadowed type switch case: %s", getCanonicalName(tv.Type)),
							pos: expr.Pos(),
						})
						continue
					}

					if coveredBy := coveringInterface(seenIfaces, tv.Type); coveredBy != nil {
						errs = append(errs, augtError{
							err: fmt.Errorf("shadowed type switch case: %s is already covered by %s", getCanonicalName(tv.Type), getCanonicalName(coveredBy)),
							pos: expr.Pos(),
						})
						continue
					}

					if matchInterface(tv.Type) != nil {
						seenIfaces = append(seenIfaces, tv.Type)
					} else {
						seenConcrete = append(seenConcrete, tv.Type)
					}
				}
			}
		}

		// 5. Check for exhaustiveness
		var missing []string
		for _, ct := range sumt.ConcreteTerms {
			if !containsType(seenConcrete, ct) {
				missing = append(missing, getCanonicalName(ct))
			}
		}
		for _, it := range sumt.IfaceTerms {
			if coveringInterface(seenIfaces, it) == nil {
				missing = append(missing, getCanonicalName(it))
			}
		}

		if !nilHandled {
			missing = append(missing, "nil")
		}

		if len(missing) > 0 {
			errs = append(
				errs,
				augtError{
					err: fmt.Errorf("non-exhaustive type switch. missing cases: %v", strings.Join(missing, ", ")),
					pos: stmt.Pos(),
				})
		} else if defaultClause != nil {
			errs = append(
				errs,
				augtError{
					err: fmt.Errorf("redundant default case in exhaustive type switch"),
					pos: defaultClause.Pos(),
				})
		}
	}

	return errs
}

func checkTypeConversion(tinfo *types.Info, col collected, reg *Registry) []augtError {
	var errs []augtError
	for _, call := range col.callExprs {
		funTV, ok := tinfo.Types[call.Fun]
		if !ok || !funTV.IsType() || len(call.Args) != 1 {
			continue
		}
		sumt := reg.Lookup(funTV.Type)
		if sumt == nil {
			continue
		}
		if !sumt.IsPermittedValue(tinfo, reg, call.Args[0]) {
			errs = append(errs, augtError{
				err: errors.New("invalid type conversion: type is not permitted"),
				pos: call.Pos(),
			})
		}
	}
	return errs
}

// canAssertFromSum reports whether a value of s can match a non-sum target.
func canAssertFromSum(s *SumTypeSet, target types.Type) bool {
	iface := matchInterface(target)
	if iface == nil {
		return s.Includes(target)
	}

	// [goaugtype] With static=false, concrete terms must implement iface,
	// while open interfaces only need to agree on shared methods.
	for _, term := range s.tset.terms {
		if missing, _ := types.MissingMethod(term.typ, iface, false); missing == nil {
			return true
		}
	}
	return false
}

func checkTypeAssert(tinfo *types.Info, col collected, reg *Registry) []augtError {
	var errs []augtError
	for _, ta := range col.typeAssertExprs {
		srcType := tinfo.TypeOf(ta.X)
		if srcType == nil {
			continue
		}
		assertedType := tinfo.TypeOf(ta.Type)
		if assertedType == nil {
			continue
		}

		if targetSum := reg.Lookup(assertedType); targetSum != nil {
			if !targetSum.IsPermittedValue(tinfo, reg, ta.X) {
				errs = append(errs, augtError{
					err: errors.New("invalid type assertion to sum type: type is not permitted"),
					pos: ta.Pos(),
				})
			}
			continue
		}

		if srcSum := reg.Lookup(srcType); srcSum != nil {
			if !canAssertFromSum(srcSum, assertedType) {
				errs = append(errs, augtError{
					err: errors.New("invalid type assertion from sum type: type is not permitted"),
					pos: ta.Pos(),
				})
			}
		}
	}
	return errs
}

func check(tinfo *types.Info, col collected, reg *Registry) []augtError {
	var errs []augtError

	asserr := checkAssign(tinfo, col, reg)
	errs = append(errs, asserr...)

	tserr := checkTypeSwitch(tinfo, col, reg)
	errs = append(errs, tserr...)

	tcerr := checkTypeConversion(tinfo, col, reg)
	errs = append(errs, tcerr...)

	reterr := checkReturn(tinfo, col, reg)
	errs = append(errs, reterr...)

	callerr := checkCallArgs(tinfo, col, reg)
	errs = append(errs, callerr...)

	literr := checkCompositeLit(tinfo, col, reg)
	errs = append(errs, literr...)

	senderr := checkSend(tinfo, col, reg)
	errs = append(errs, senderr...)

	taerr := checkTypeAssert(tinfo, col, reg)
	errs = append(errs, taerr...)

	return errs
}

func collectInfo(pass *analysis.Pass) (collected, *Registry) {
	col := collected{}
	for _, astf := range pass.Files {
		cmtmap := ast.NewCommentMap(pass.Fset, astf, astf.Comments)
		ispt := inspector{
			src: source{cmtmap: cmtmap},
			col: collected{},
		}
		ast.Inspect(astf, ispt.inspect)
		col.adtDecls = append(col.adtDecls, ispt.col.adtDecls...)
		col.declAssigns = append(col.declAssigns, ispt.col.declAssigns...)
		col.assignStmts = append(col.assignStmts, ispt.col.assignStmts...)
		col.typeSwitchStmts = append(col.typeSwitchStmts, ispt.col.typeSwitchStmts...)
		col.callExprs = append(col.callExprs, ispt.col.callExprs...)
		col.funcDecls = append(col.funcDecls, ispt.col.funcDecls...)
		col.funcLits = append(col.funcLits, ispt.col.funcLits...)
		col.compositeLits = append(col.compositeLits, ispt.col.compositeLits...)
		col.sendStmts = append(col.sendStmts, ispt.col.sendStmts...)
		col.typeAssertExprs = append(col.typeAssertExprs, ispt.col.typeAssertExprs...)
		col.errs = append(col.errs, ispt.col.errs...)
	}

	reg, regErrs := BuildRegistry(pass, col.adtDecls)
	col.errs = append(col.errs, regErrs...)

	return col, reg
}
