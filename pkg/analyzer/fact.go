package analyzer

import (
	"go/token"
	"go/types"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

func (r *Registry) factFor(s *SumTypeSet) *SumTypeFact {
	var f SumTypeFact
	for i, t := range slices.Concat(s.ConcreteTerms, s.IfaceTerms) {
		// Private aliases can be missing from export data. Stop at the
		// first public alias, which may name another package's literal.
		for {
			a, ok := t.(*types.Alias)
			if !ok || a.Obj().Exported() {
				break
			}
			t = a.Rhs()
		}
		name := getCanonicalName(t)
		if strings.Contains(name, "{") {
			origin := r.termOrigin(t)
			if origin != r.pass.Pkg.Path() {
				if f.TermOrigins == nil {
					f.TermOrigins = make([]string, len(s.tset.terms))
				}
				f.TermOrigins[i] = origin
			}
			// With gotypesalias=0, TypeString can print an embedded alias
			// using its target's name (go.dev/issue/44410). Do not export
			// a literal whose field identity would change on import.
			v := r.resolveTypeByCanonicalName(r.pass.Pkg, origin, name)
			if v == nil || !types.Identical(t, v) {
				return &SumTypeFact{Unresolved: name}
			}
		}
		if i < len(s.ConcreteTerms) {
			f.ConcreteTerms = append(f.ConcreteTerms, name)
		} else {
			f.IfaceTerms = append(f.IfaceTerms, name)
		}
	}
	return &f
}

// Unexported fields and methods have package-specific identities even when
// the alias naming their struct or interface has been erased.
func (r *Registry) termOrigin(t types.Type) string {
	switch t := t.(type) {
	case *types.Struct:
		if t.NumFields() > 0 {
			return t.Field(0).Pkg().Path()
		}
	case *types.Interface:
		if t.NumExplicitMethods() > 0 {
			return t.ExplicitMethod(0).Pkg().Path()
		}
	}
	if origin := r.origins[t]; origin != "" {
		return origin
	}
	return r.pass.Pkg.Path()
}

// An imported fact contains flattened, disjoint leaves. Never return a
// partial set: that could make a non-exhaustive switch look exhaustive.
func (r *Registry) restoreFact(named *types.Named, f *SumTypeFact) (*SumTypeSet, string) {
	if f.Unresolved != "" {
		return nil, f.Unresolved
	}
	obj := named.Obj()
	iface, _ := named.Underlying().(*types.Interface)
	s := &SumTypeSet{Name: obj, SumType: named, SelfIface: iface, Pos: obj.Pos()}
	for i, name := range slices.Concat(f.ConcreteTerms, f.IfaceTerms) {
		if name == "" {
			return nil, "<empty>"
		}
		origin := obj.Pkg().Path()
		if i < len(f.TermOrigins) && f.TermOrigins[i] != "" {
			origin = f.TermOrigins[i]
		}
		t := r.resolveTypeByCanonicalName(obj.Pkg(), origin, name)
		if t == nil || types.IsInterface(t) != (i >= len(f.ConcreteTerms)) {
			return nil, name
		}
		// TypeString doesn't qualify unexported fields or methods.
		if strings.Contains(name, "{") {
			if r.origins == nil {
				r.origins = make(map[types.Type]string)
			}
			r.origins[t] = origin
		}
		s.tset.terms = append(s.tset.terms, &term{typ: t})
		if i < len(f.ConcreteTerms) {
			s.ConcreteTerms = append(s.ConcreteTerms, t)
		} else {
			s.IfaceTerms = append(s.IfaceTerms, t)
		}
	}
	return s, ""
}

// TypeString qualifies names with import paths, which aren't necessarily Go
// identifiers. Separate the words in its output, leaving quoted struct tags
// and the ellipsis before a variadic parameter intact.
var factWord = regexp.MustCompile(`"(?:\\.|[^"\\])*"|\.\.\.|[^][(){}*;,"\s]+`)

func (r *Registry) findPackage(path string, owner *types.Package) *types.Package {
	if path == owner.Path() {
		return owner
	}
	if path == types.Unsafe.Path() {
		return types.Unsafe
	}
	if r.packages == nil {
		r.packages = make(map[string]*types.Package)
		var visit func(*types.Package)
		visit = func(pkg *types.Package) {
			if r.packages[pkg.Path()] != nil {
				return
			}
			r.packages[pkg.Path()] = pkg
			for _, imp := range pkg.Imports() {
				visit(imp)
			}
		}
		visit(r.pass.Pkg)
		visit(owner)
	}
	return r.packages[path]
}

func (r *Registry) resolveTypeByCanonicalName(owner *types.Package, origin, name string) types.Type {
	// Avoid parsing the common cases of simple names and pointers to them.
	if elem, ok := strings.CutPrefix(name, "*"); ok {
		if t := r.resolveTypeByCanonicalName(owner, origin, elem); t != nil {
			return types.NewPointer(t)
		}
		return nil
	}
	if !strings.ContainsAny(name, "[](){} ") {
		scope := types.Universe
		if i := strings.LastIndexByte(name, '.'); i >= 0 {
			pkg := r.findPackage(name[:i], owner)
			if pkg == nil {
				return nil
			}
			scope, name = pkg.Scope(), name[i+1:]
		}
		if obj, ok := scope.Lookup(name).(*types.TypeName); ok {
			return obj.Type()
		}
		return nil
	}

	// Let go/types parse and check the full type expression. Use a fresh
	// scope so the importing file can't shadow a predeclared name, and
	// unexported fields and methods belong to the declaring package.
	pkg := types.NewPackage(origin, owner.Name())
	unresolved := false
	expr := factWord.ReplaceAllStringFunc(name, func(word string) string {
		i := strings.LastIndexByte(word, '.')
		if i < 0 || word == "..." || word[0] == '"' {
			return word
		}
		imp := r.findPackage(word[:i], owner)
		if imp == nil {
			unresolved = true
			return word
		}
		// A private name cannot be selected via an import. Bind it
		// directly when it is available in the type checker's scope.
		id := word[i+1:]
		if !token.IsExported(id) {
			obj, ok := imp.Scope().Lookup(id).(*types.TypeName)
			if !ok || types.Universe.Lookup(id) != nil {
				unresolved = true
			} else if prev := pkg.Scope().Insert(obj); prev != nil && prev != obj {
				unresolved = true
			}
			return id
		}
		alias := "_pkg" + strconv.Itoa(pkg.Scope().Len())
		pkg.Scope().Insert(types.NewPkgName(token.NoPos, pkg, alias, imp))
		return alias + word[i:]
	})
	if unresolved {
		return nil
	}
	tv, err := types.Eval(token.NewFileSet(), pkg, token.NoPos, expr)
	if err != nil || !tv.IsType() {
		return nil
	}
	return tv.Type
}

func (r *Registry) importPos(owner *types.Package) token.Pos {
	for _, file := range r.pass.Files {
		for _, spec := range file.Imports {
			if name := r.pass.TypesInfo.PkgNameOf(spec); name != nil && name.Imported() == owner {
				return spec.Path.Pos()
			}
		}
	}
	// The sum may have been reached through a transitive import.
	return r.pass.Files[0].Package
}
