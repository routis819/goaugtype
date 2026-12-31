package analyzer

import (
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"

	"golang.org/x/tools/go/analysis"
)

//go:generate go run ../../cmd/upstreamchecker -config ../../upstream.json -apply-patches

func getCanonicalName(t types.Type) string {
	return types.TypeString(t, func(p *types.Package) string {
		if p == nil {
			return ""
		}
		return p.Path()
	})
}

// SumTypeFact is an analysis.Fact attached to a *types.TypeName object
// representing a sum type exported across package boundaries.
type SumTypeFact struct {
	ConcreteTerms []string
	IfaceTerms    []string
	// TermOrigins preserves the declaring package of private fields and
	// methods in re-exported literals. Concrete terms come first, with an
	// empty or absent entry meaning the fact's own package.
	TermOrigins []string
	// Unresolved identifies a missing leaf in a dependency. In this case
	// the fact carries no terms and cannot be used for membership checks.
	Unresolved string
}

func (*SumTypeFact) AFact() {}

func (f *SumTypeFact) String() string {
	if f.Unresolved != "" {
		return "SumTypeFact(unresolved: " + f.Unresolved + ")"
	}
	var all []string
	all = append(all, f.ConcreteTerms...)
	all = append(all, f.IfaceTerms...)
	return "SumTypeFact(" + strings.Join(all, " | ") + ")"
}

type SumTypeSet struct {
	Name          *types.TypeName
	SumType       types.Type       // Named interface type (e.g. Tree)
	SelfIface     *types.Interface // Underlying interface of SumType
	tset          _TypeSet         // Normalized type set terms
	RawTerms      []types.Type     // Direct evaluated union terms before flattening
	ConcreteTerms []types.Type     // Flattened concrete (non-interface) types
	IfaceTerms    []types.Type     // Flattened regular (non-sum) interface types
	Pos           token.Pos        // Position of the directive comment
}

func (s *SumTypeSet) Includes(v types.Type) bool {
	if s == nil || v == nil {
		return false
	}
	if types.Identical(v, s.SumType) {
		return true
	}
	return s.tset.terms.includes(v)
}

func (s *SumTypeSet) SubsetOf(other *SumTypeSet) bool {
	if s == nil || other == nil {
		return false
	}
	if types.Identical(s.SumType, other.SumType) {
		return true
	}
	return s.tset.subsetOf(&other.tset)
}

func (s *SumTypeSet) IsPermittedType(reg *Registry, valType types.Type) bool {
	if s == nil || valType == nil {
		return false
	}
	if reg != nil {
		return reg.implements(valType, s.SumType, false, nil)
	}
	return s.Includes(valType)
}

func (s *SumTypeSet) IsPermittedValue(tinfo *types.Info, reg *Registry, expr ast.Expr) bool {
	if s == nil || expr == nil || tinfo == nil {
		return false
	}
	x := newOperand(tinfo, expr)
	return x.assignableTo(reg, s.SumType, nil)
}

func (s *SumTypeSet) IsPermittedCaseType(reg *Registry, caseType types.Type) bool {
	if s == nil || caseType == nil {
		return false
	}
	if reg != nil && reg.Lookup(caseType) != nil {
		return false
	}
	return s.tset.terms.includes(caseType)
}

type Registry struct {
	pass       *analysis.Pass
	sets       []*SumTypeSet
	packages   map[string]*types.Package
	origins    map[types.Type]string
	unresolved map[types.Type]string
}

func (r *Registry) Lookup(t types.Type) *SumTypeSet {
	if r == nil || t == nil {
		return nil
	}
	if r.unresolved != nil && r.unresolved[types.Unalias(t)] != "" {
		return nil
	}
	for _, s := range r.sets {
		if types.Identical(t, s.SumType) {
			return s
		}
	}
	named, ok := types.Unalias(t).(*types.Named)
	if !ok || r.pass == nil {
		return nil
	}
	obj := named.Obj()
	if obj.Pkg() == nil || obj.Pkg() == r.pass.Pkg {
		return nil
	}
	var fact SumTypeFact
	if !r.pass.ImportObjectFact(obj, &fact) {
		return nil
	}

	s, missing := r.restoreFact(named, &fact)
	if s == nil {
		if r.unresolved == nil {
			r.unresolved = make(map[types.Type]string)
		}
		r.unresolved[named] = missing
		r.pass.Reportf(r.importPos(obj.Pkg()), "cannot resolve term %q of imported sum type %s", missing, getCanonicalName(named))
		return nil
	}
	r.sets = append(r.sets, s)
	return s
}

func shouldExportFact(pass *analysis.Pass, s *SumTypeSet) bool {
	return s != nil && s.Name != nil && s.Name.Exported() && pass != nil
}

func containsType(list []types.Type, t types.Type) bool {
	for _, item := range list {
		if types.Identical(item, t) {
			return true
		}
	}
	return false
}

func BuildRegistry(pass *analysis.Pass, rawDecls []goAugADTDecl) (*Registry, []augtError) {
	reg := &Registry{pass: pass}
	var errs []augtError

	// Pass 1: Evaluate declarations
	for _, decl := range rawDecls {
		sumTV, err := types.Eval(pass.Fset, pass.Pkg, decl.pos, decl.sumtype)
		if err != nil {
			errs = append(errs, augtError{pos: decl.pos, err: fmt.Errorf("failed to evaluate sum type: %w", err)})
			continue
		}
		if sumTV.Type == nil {
			errs = append(errs, augtError{pos: decl.pos, err: fmt.Errorf("%s is not a type", decl.sumtype)})
			continue
		}
		selfIface, ok := sumTV.Type.Underlying().(*types.Interface)
		if !ok {
			errs = append(errs, augtError{pos: decl.pos, err: fmt.Errorf("%s is not an interface", decl.sumtype)})
			continue
		}

		var rawTerms []types.Type
		hasErr := false
		for _, prm := range decl.permitted {
			if err := parseTilde(prm); err != nil {
				errs = append(errs, augtError{pos: decl.pos, err: err})
				hasErr = true
				continue
			}
			if prm == "nil" {
				errs = append(errs, augtError{pos: decl.pos, err: errors.New("nil is not a type and is not permitted in sum type directives")})
				hasErr = true
				continue
			}
			prmt, err := types.Eval(pass.Fset, pass.Pkg, decl.pos, prm)
			if err != nil {
				errs = append(errs, augtError{pos: decl.pos, err: fmt.Errorf("failed to evaluate permitted type '%s': %w", prm, err)})
				hasErr = true
				continue
			}
			if prmt.IsNil() || !prmt.IsType() {
				errs = append(errs, augtError{pos: decl.pos, err: fmt.Errorf("%s is not a type", prm)})
				hasErr = true
				continue
			}
			rawTerms = append(rawTerms, prmt.Type)
		}
		if hasErr {
			continue
		}

		var typeName *types.TypeName
		if named, ok := sumTV.Type.(*types.Named); ok {
			typeName = named.Obj()
		}

		reg.sets = append(reg.sets, &SumTypeSet{
			Name:      typeName,
			SumType:   sumTV.Type,
			SelfIface: selfIface,
			RawTerms:  rawTerms,
			Pos:       decl.pos,
		})
	}

	// Pass 2: Compute _TypeSet and validate union terms via computeUnionTypeSet
	for _, s := range reg.sets {
		tset, valErrs := computeUnionTypeSet(reg, s.Pos, s.SumType, s.SelfIface, s.RawTerms)
		errs = append(errs, valErrs...)
		if tset == nil {
			// Drivers such as go vet can suppress dependency diagnostics.
			// Propagate the failure so clients still learn why checking failed.
			if shouldExportFact(pass, s) {
				pass.ExportObjectFact(s.Name, &SumTypeFact{Unresolved: reg.unresolved[types.Unalias(s.SumType)]})
			}
			continue
		}
		s.tset = *tset

		for _, t := range s.tset.terms {
			if t != nil && t.typ != nil {
				if types.IsInterface(t.typ) {
					s.IfaceTerms = append(s.IfaceTerms, t.typ)
				} else {
					s.ConcreteTerms = append(s.ConcreteTerms, t.typ)
				}
			}
		}

		if len(valErrs) == 0 && shouldExportFact(pass, s) {
			pass.ExportObjectFact(s.Name, reg.factFor(s))
		}
	}

	return reg, errs
}
