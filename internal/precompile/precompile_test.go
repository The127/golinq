package precompile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOverlayTranslatesLambdas(t *testing.T) {
	overlayPath, err := Overlay("testdata/supported", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	rewritten := readRewrittenFile(t, overlayPath, "supported.go")

	for name, want := range map[string]string{
		"captured value, nil check and logic": `q.WithLambda(linqgen.Binary{Op: linqgen.OpAnd, ` +
			`Left: linqgen.Binary{Op: linqgen.OpGreaterOrEqual, Left: linqgen.Field{Source: 0, Name: "Age"}, Right: linqgen.Param{Index: 0}}, ` +
			`Right: linqgen.Binary{Op: linqgen.OpNotEqual, Left: linqgen.Field{Source: 0, Name: "Email"}, Right: linqgen.Const{}}}, ` +
			`func() []any { return []any{minAge + 1} }).Where(func(u User) bool { return u.Age >= minAge+1 && u.Email != nil })`,
		"string addition in a projection": `q.WithLambda(linqgen.Binary{Op: linqgen.OpConcat, Left: linqgen.Field{Source: 0, Name: "Name"}, Right: linqgen.Param{Index: 0}}, ` +
			`func() []any { return []any{"!"} }).Select(func(u User) string { return u.Name + "!" })`,
		"predicate gets its translation where it is created": `linq.NewPredicate(func(u User) bool { return u.Age >= minAge }).WithLambda(` +
			`linqgen.Binary{Op: linqgen.OpGreaterOrEqual, Left: linqgen.Field{Source: 0, Name: "Age"}, Right: linqgen.Param{Index: 0}}, ` +
			`func() []any { return []any{minAge} })`,
		"a predicate in Where is left alone": "return q.Where(adults)\n",
		"both key lambdas of a join go on the query": `linq.Join(q.WithLambda(linqgen.Field{Source: 0, Name: "ID"}, nil).` +
			`WithLambda(linqgen.Field{Source: 0, Name: "UserID"}, nil), db.Source[Order]()`,
		"a lambda of a joined query follows the sides of the pair": `linqgen.Binary{Op: linqgen.OpGreater, Left: linqgen.Field{Source: 0, Path: []string{"Right"}, Name: "Total"}, Right: linqgen.Field{Source: 0, Path: []string{"Left"}, Name: "ID"}}`,
		"a test for no match":                     `linqgen.Not{Operand: linqgen.Absent{Source: 0, Path: []string{"Right"}}}`,
		"an address is a column that may be NULL": `WithLambda(linqgen.Field{Source: 0, Path: []string{"Right"}, Name: "Total"}, nil)`,
		"a navigation names its field and leaves the keys to the mapping": `linqgen.Subquery{Kind: linqgen.SubCount, Entity: linqgen.EntityOf[Order](), Source: 1, ` +
			`Via: linqgen.Field{Source: 0, Name: "Orders"}, ` +
			`Wheres: []linqgen.Node{linqgen.Binary{Op: linqgen.OpGreater, Left: linqgen.Field{Source: 1, Name: "Total"}, Right: linqgen.Param{Index: 0}}}}`,
		"a ManyToOne field is followed through Row": `linqgen.Binary{Op: linqgen.OpEqual, Left: linqgen.Field{Source: 0, Path: []string{"Account", "Row"}, Name: "Name"}, Right: linqgen.Param{Index: 0}}`,
		"a navigation of a referenced row":          `Via: linqgen.Field{Source: 0, Path: []string{"Account", "Row"}, Name: "Orders"}`,
		"a ThenInclude follows its Include": `q.WithLambda(linqgen.Field{Source: 0, Name: "Orders"}, nil).Include(func(a Account) any { return a.Orders }).` +
			`WithLambda(linqgen.Field{Source: 0, Name: "Account"}, nil).ThenInclude(func(o Order) any { return o.Account })`,
		"the builder gets the function of Property and HasIndex": `builder.WithLambda(linqgen.Field{Source: 0, Name: "Name"}, nil).Property(func(a Account) any { return a.Name }).HasMaxLength(10)`,
		"a foreign key and the key it points to": `builder.WithLambda(linqgen.Field{Source: 0, Name: "ID"}, nil).HasForeignKey[User](func(a Account) any { return a.ID }).` +
			`WithLambda(linqgen.Field{Source: 0, Name: "Age"}, nil).HasPrincipalKey(func(u User) any { return u.Age })`,
		"the key of a group and an aggregate over its rows": `linqgen.Binary{Op: linqgen.OpAdd, Left: linqgen.GroupKey{}, ` +
			`Right: linqgen.Aggregate{Kind: linqgen.SubSum, Selector: linqgen.Field{Source: 0, Name: "Total"}}}`,
		"the condition on groups counts their rows": `linqgen.Binary{Op: linqgen.OpGreater, Left: linqgen.Aggregate{Kind: linqgen.SubCount}, Right: linqgen.Param{Index: 0}}`,
		"a key of two columns is a projection":      `q.WithLambda(linqgen.Projection{Items: []linqgen.ProjectionItem{{Field: "UserID", Value: linqgen.Field{Source: 0, Name: "UserID"}}, {Field: "AccountID", Value: linqgen.Field{Source: 0, Name: "AccountID"}}}}, nil).GroupBy(`,
		"a field of the key":                        `linqgen.GroupKey{Path: []string{"UserID"}}`,
		"dividing integers":                         `linqgen.Binary{Op: linqgen.OpIntDivide, Left: linqgen.Field{Source: 0, Name: "Total"}, Right: linqgen.Param{Index: 0}}`,
		"dividing floats":                           `linqgen.Binary{Op: linqgen.OpDivide, Left: linqgen.Field{Source: 0, Name: "Rate"}, Right: linqgen.Param{Index: 0}}`,
		"known function":                            `linqgen.Not{Operand: linqgen.Call{Func: linqgen.FuncHasPrefix, Args: []linqgen.Node{linqgen.Field{Source: 0, Name: "Name"}, linqgen.Param{Index: 0}}}}`,
		"both calls of a chain": `q.WithLambda(linqgen.Binary{Op: linqgen.OpGreater, Left: linqgen.Field{Source: 0, Name: "Age"}, Right: linqgen.Param{Index: 0}}, ` +
			`func() []any { return []any{1} }).` + "\n" +
			`		Where(func(u User) bool { return u.Age > 1 }).WithLambda(linqgen.Field{Source: 0, Name: "Name"}, nil).` + "\n" +
			`		OrderByDescending(func(u User) any { return u.Name })`,
		"correlated subquery": `linqgen.Subquery{Kind: linqgen.SubAny, Entity: linqgen.EntityOf[Order](), Source: 1, ` +
			`Wheres: []linqgen.Node{linqgen.Binary{Op: linqgen.OpEqual, Left: linqgen.Field{Source: 1, Name: "UserID"}, Right: linqgen.Field{Source: 0, Name: "ID"}}, ` +
			`linqgen.Binary{Op: linqgen.OpGreater, Left: linqgen.Field{Source: 1, Name: "Total"}, Right: linqgen.Param{Index: 0}}}}`,
		"subquery with selector and value": `linqgen.Subquery{Kind: linqgen.SubIn, Entity: linqgen.EntityOf[Order](), Source: 1, ` +
			`Value: linqgen.Field{Source: 0, Name: "ID"}, Selector: linqgen.Field{Source: 1, Name: "UserID"}}`,
		"slice contains": `linqgen.InList{Value: linqgen.Field{Source: 0, Name: "ID"}, List: linqgen.Param{Index: 0}}`,
	} {
		if !strings.Contains(rewritten, want) {
			t.Errorf("%s: rewritten file lacks\n%s\n\nfile:\n%s", name, want, rewritten)
		}
	}
}

func TestOverlayKeepsLineNumbers(t *testing.T) {
	original, err := os.ReadFile("testdata/supported/supported.go")
	if err != nil {
		t.Fatal(err)
	}
	overlayPath, err := Overlay("testdata/supported", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	rewritten := readRewrittenFile(t, overlayPath, "supported.go")

	if got, want := strings.Count(rewritten, "\n"), strings.Count(string(original), "\n"); got != want {
		t.Errorf("the rewrite changed the number of lines from %d to %d", want, got)
	}
}

func TestOverlayAddsTheImportItNeeds(t *testing.T) {
	overlayPath, err := Overlay("testdata/noimport", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	rewritten := readRewrittenFile(t, overlayPath, "noimport.go")

	if want := `package noimport; import linqgen "github.com/The127/golinq/linq"`; !strings.Contains(rewritten, want) {
		t.Errorf("rewritten file lacks %q:\n%s", want, rewritten)
	}
}

func TestOverlayRejectsUnsupportedLambda(t *testing.T) {
	tests := map[string]string{
		"testdata/unsupported":    "unsupported.go:12:",
		"testdata/limitedreplace": "every match",
		"testdata/badsubquery":    "must start with db.Source",
		"testdata/notliteral":     "pass a function literal",
		"testdata/badwindow":      "write the whole window in the lambda",
		"testdata/shadowednamed":  "hides it",
		"testdata/anyaftertake":   "after Skip or Take",
		"testdata/badorder":       "Where after Take",
		"testdata/missingreturn":  "if and switch statements",
		"testdata/emptybranch":    "every path of a lambda must end in a return",
		"testdata/structinif":     "struct",
	}
	for directory, want := range tests {
		t.Run(directory, func(t *testing.T) {
			_, err := Overlay(directory, t.TempDir())

			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("got %v, want an error with %q", err, want)
			}
		})
	}
}

func readRewrittenFile(t *testing.T, overlayPath, fileName string) string {
	t.Helper()
	encoded, err := os.ReadFile(overlayPath)
	if err != nil {
		t.Fatal(err)
	}
	var overlay struct{ Replace map[string]string }
	if err := json.Unmarshal(encoded, &overlay); err != nil {
		t.Fatal(err)
	}
	for original, copyPath := range overlay.Replace {
		if filepath.Base(original) == fileName {
			rewritten, err := os.ReadFile(copyPath)
			if err != nil {
				t.Fatal(err)
			}
			return string(rewritten)
		}
	}
	t.Fatalf("overlay has no replacement for %s: %s", fileName, encoded)
	return ""
}
