package analyzer_test

import (
	"go/types"
	"testing"

	"github.com/routis819/goaugtype/pkg/analyzer"
	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/analysistest"
)

func TestAnalyzer(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), analyzer.Analyzer,
		"simple", "imported", "typeset", "assign", "assignctx",
		"pkga", "pkgb", "pkgc", "example.org/items-v2")
}

func TestUnresolvedFact(t *testing.T) {
	// Export data can omit a dependency referenced only in a directive.
	a := *analyzer.Analyzer
	a.Run = func(pass *analysis.Pass) (any, error) {
		load := pass.ImportObjectFact
		pass.ImportObjectFact = func(obj types.Object, fact analysis.Fact) bool {
			if !load(obj, fact) {
				return false
			}
			f := fact.(*analyzer.SumTypeFact)
			switch obj.Name() {
			case "ExportedSum":
				f.ConcreteTerms = []string{"*pkga.Alpha", "[]missing.Item"}
			case "Result":
				f.IfaceTerms = []string{"missing.Interface"}
			}
			return true
		}
		return analyzer.Analyzer.Run(pass)
	}
	analysistest.Run(t, analysistest.TestData(), &a, "unresolved", "unresolvedclient")
}
