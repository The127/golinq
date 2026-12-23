// Package precompile rewrites calls like q.Where(func...) into
// q.WithLambda(tree, args).Where(func...), so the query carries the translated
// lambda to the call. The rewritten copies reach the go command
// through its -overlay flag, so the files on disk stay as they are.
package precompile

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/go/packages"
)

const linqPackagePath = "github.com/The127/golinq/linq"

// generatedImport is the name the rewritten files give package linq. A file
// that calls q.Where may not import linq itself, and a name of our own can't
// clash with the file's names.
const generatedImport = "linqgen"

// lambdaMethods are the methods that take lambdas as their last arguments,
// by the name of the receiver's type.
var lambdaMethods = map[string]map[string]bool{
	"Query": {
		"Where": true, "OrderBy": true, "OrderByDescending": true, "ThenBy": true, "ThenByDescending": true,
		"Select": true, "GroupBy": true, "Include": true, "ThenInclude": true, "SumOf": true, "AvgOf": true, "MinOf": true, "MaxOf": true, "ExecuteUpdate": true, "All": true, "Upsert": true, "InsertIgnore": true,
	},
	"Set": {
		"Where": true, "OrderBy": true, "OrderByDescending": true, "ThenBy": true, "ThenByDescending": true,
		"Select": true, "GroupBy": true, "Include": true, "ThenInclude": true, "SumOf": true, "AvgOf": true, "MinOf": true, "MaxOf": true, "ExecuteUpdate": true, "All": true, "Upsert": true, "InsertIgnore": true,
	},
	"Session": {"Upsert": true, "InsertIgnore": true},
	"Grouped": {
		"Where": true, "Select": true, "OrderBy": true, "OrderByDescending": true, "ThenBy": true, "ThenByDescending": true,
	},
	"EntityBuilder":     {"HasCheckConstraint": true, "HasQueryFilter": true, "HasAlternateKey": true, "HasKey": true, "Property": true, "Ignore": true, "HasIndex": true, "HasMany": true, "HasOne": true, "HasForeignKey": true},
	"IndexBuilder":      {"IncludeProperties": true},
	"CollectionBuilder": {"HasForeignKey": true, "HasPrincipalKey": true},
	"ReferenceBuilder":  {"HasForeignKey": true, "HasPrincipalKey": true},
	"ForeignKeyBuilder": {"HasPrincipalKey": true},
}

// lambdaFunctions are the functions of package linq that take a query first and
// two key lambdas last. The translations go on the query.
var lambdaFunctions = map[string]bool{"Join": true, "LeftJoin": true}

// Overlay rewrites every file under directory that passes a lambda to a linq.Query method. It writes
// the copies and an overlay file into workDirectory and returns the overlay's path.
func Overlay(directory, workDirectory string) (string, error) {
	absoluteDirectory, err := filepath.Abs(directory)
	if err != nil {
		return "", err
	}

	loaded, err := packages.Load(&packages.Config{
		Dir:   absoluteDirectory,
		Tests: true,
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedCompiledGoFiles | packages.NeedImports |
			packages.NeedDeps | packages.NeedTypes | packages.NeedSyntax | packages.NeedTypesInfo,
	}, "./...")
	if err != nil {
		return "", err
	}

	// A file shows up once per package variant, for example with and without its tests.
	visited := map[string]bool{}
	replacements := map[string]string{}

	for _, pkg := range loaded {
		if len(pkg.Errors) > 0 {
			return "", pkg.Errors[0]
		}

		declarations := functionDeclarations(pkg.TypesInfo, pkg.Syntax)

		for index, file := range pkg.Syntax {
			path := pkg.CompiledGoFiles[index]
			if visited[path] || !strings.HasPrefix(path, absoluteDirectory+string(filepath.Separator)) {
				continue
			}

			visited[path] = true

			rewritten, changed, err := rewriteFile(pkg.Fset, pkg.TypesInfo, pkg.Types, declarations, file, path)
			if err != nil {
				return "", err
			}

			if !changed {
				continue
			}

			// The copy keeps the file name, because the cover tool names the
			// file in the coverage profile after it.
			copyDirectory := filepath.Join(workDirectory, strconv.Itoa(len(replacements)))
			if err := os.MkdirAll(copyDirectory, 0o700); err != nil {
				return "", err
			}

			copyPath := filepath.Join(copyDirectory, filepath.Base(path))
			if err := os.WriteFile(copyPath, rewritten, 0o600); err != nil {
				return "", err
			}

			replacements[path] = copyPath
		}
	}

	encoded, err := json.Marshal(map[string]map[string]string{"Replace": replacements})
	if err != nil {
		return "", err
	}

	overlayPath := filepath.Join(workDirectory, "overlay.json")

	return overlayPath, os.WriteFile(overlayPath, encoded, 0o600)
}

// Replacements reads an overlay that Overlay wrote. It maps the path of each
// rewritten file to the path of its copy.
func Replacements(overlayPath string) (map[string]string, error) {
	encoded, err := os.ReadFile(overlayPath) //nolint:gosec // the path is in the user's own project
	if err != nil {
		return nil, err
	}

	var overlay map[string]map[string]string
	if err := json.Unmarshal(encoded, &overlay); err != nil {
		return nil, err
	}

	return overlay["Replace"], nil
}

// AddFile adds a file to an overlay that Overlay wrote. The file doesn't have
// to exist on disk, so the command can run a main package that it generates
// inside your module, where your packages are in reach.
func AddFile(overlayPath, destination string, content []byte) error {
	encoded, err := os.ReadFile(overlayPath) //nolint:gosec // the path is in the user's own project
	if err != nil {
		return err
	}

	var overlay map[string]map[string]string
	if err := json.Unmarshal(encoded, &overlay); err != nil {
		return err
	}

	copyPath := filepath.Join(filepath.Dir(overlayPath), fmt.Sprintf("added_%d_%s", len(overlay["Replace"]), filepath.Base(destination)))
	if err := os.WriteFile(copyPath, content, 0o600); err != nil {
		return err
	}

	overlay["Replace"][destination] = copyPath
	if encoded, err = json.Marshal(overlay); err != nil {
		return err
	}

	return os.WriteFile(overlayPath, encoded, 0o600)
}

type edit struct {
	start, end  int
	replacement string
}

func rewriteFile(fileSet *token.FileSet, info *types.Info, current *types.Package, declarations map[*types.Func]*ast.FuncDecl, file *ast.File, path string) ([]byte, bool, error) {
	source, err := os.ReadFile(path) //nolint:gosec // the path is in the user's own project
	if err != nil {
		return nil, false, err
	}

	typeNames := importQualifier(current, file)

	var (
		edits      []edit
		firstError error
	)

	rewritten := map[*ast.FuncLit]bool{}

	ast.Inspect(file, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.FuncLit:
			// A lambda inside a lambda is part of the translation, not another call to rewrite.
			return !rewritten[node]
		case *ast.CallExpr:
			if firstError != nil {
				return false
			}

			var (
				callEdit *edit
				lambdas  []*ast.FuncLit
			)

			callEdit, lambdas, firstError = rewriteCall(fileSet, info, current, declarations, typeNames, node)
			if callEdit != nil {
				for _, lambda := range lambdas {
					rewritten[lambda] = true
				}

				edits = append(edits, *callEdit)
			}
		}

		return firstError == nil
	})

	if firstError != nil || len(edits) == 0 {
		return nil, false, firstError
	}

	// The import goes on the line of the package clause, so no line moves.
	importAt := fileSet.Position(file.Name.End()).Offset
	edits = append(edits, edit{start: importAt, end: importAt, replacement: fmt.Sprintf("; import %s %q", generatedImport, linqPackagePath)})

	return applyEdits(source, edits), true, nil
}

// importQualifier names a package the way the file does: not at all for its own
// package, and by the import's name or alias for the others. It writes the
// types of the generated code.
func importQualifier(current *types.Package, file *ast.File) types.Qualifier {
	return func(other *types.Package) string {
		if other == current {
			return ""
		}

		for _, imported := range file.Imports {
			path, _ := strconv.Unquote(imported.Path.Value)
			if path == other.Path() && imported.Name != nil {
				return imported.Name.Name
			}
		}

		return other.Name()
	}
}

// applyEdits works from the end of the file, so earlier offsets stay valid.
func applyEdits(source []byte, edits []edit) []byte {
	slices.SortFunc(edits, func(a, b edit) int { return b.start - a.start })

	for _, replacement := range edits {
		source = bytes.Join([][]byte{source[:replacement.start], []byte(replacement.replacement), source[replacement.end:]}, nil)
	}

	return source
}

// calledLinqFunction returns the function or method of package linq that a call
// invokes, or nil.
func calledLinqFunction(info *types.Info, call *ast.CallExpr) *types.Func {
	function := ast.Unparen(call.Fun)
	switch indexed := function.(type) {
	case *ast.IndexExpr:
		function = indexed.X
	case *ast.IndexListExpr:
		function = indexed.X
	}

	selector, isSelector := function.(*ast.SelectorExpr)
	if !isSelector {
		return nil
	}

	called, isFunction := info.Uses[selector.Sel].(*types.Func)
	if !isFunction || called.Pkg() == nil || called.Pkg().Path() != linqPackagePath {
		return nil
	}

	return called
}

// rewriteCall adds .WithLambda(body, args) for each lambda of a call:
//
//	q.Where(fn)            becomes q.WithLambda(body, args).Where(fn)
//	linq.Join(q, r, f1, f2) becomes linq.Join(q.WithLambda(body1, args1).WithLambda(body2, args2), r, f1, f2)
//	linq.NewPredicate(fn)  becomes linq.NewPredicate(fn).WithLambda(body, args)
//
// The call itself stays as written. The edit adds no line breaks, so line
// numbers in errors still match the original file. It returns nil if the call
// needs no rewrite.
func rewriteCall(fileSet *token.FileSet, info *types.Info, current *types.Package, declarations map[*types.Func]*ast.FuncDecl, typeNames types.Qualifier, call *ast.CallExpr) (*edit, []*ast.FuncLit, error) {
	called := calledLinqFunction(info, call)
	if called == nil || len(call.Args) == 0 {
		return nil, nil, nil
	}

	isFunction := receiverName(called) == ""
	isPredicateConstructor := called.Name() == "NewPredicate" && isFunction
	isLambdaFunction := lambdaFunctions[called.Name()] && isFunction

	isLambdaMethod := lambdaMethods[receiverName(called)][called.Name()]
	if !isPredicateConstructor && !isLambdaMethod && !isLambdaFunction {
		return nil, nil, nil
	}

	lambdaCount := 1
	if isLambdaFunction || called.Name() == "Upsert" {
		lambdaCount = 2
	}

	var (
		lambdas     []*ast.FuncLit
		replacement strings.Builder
	)

	for _, argument := range call.Args[len(call.Args)-lambdaCount:] {
		lambda, isLiteral := argument.(*ast.FuncLit)
		if !isLiteral {
			lambda, isLiteral = namedFunction(info, declarations, argument)
		}

		if !isLiteral {
			if isPredicate(info.TypeOf(argument)) && called.Name() == "Where" {
				// A predicate was translated where it was created.
				return nil, nil, nil
			}

			return nil, nil, fmt.Errorf("%s: golinq: pass a function literal or the name of a function of this package, because the precompiler can't read a function it can't see. To reuse a condition from another package, create it with linq.NewPredicate", fileSet.Position(argument.Pos()))
		}

		lambdaTranslator := newTranslator(fileSet, info, typeNames, generatedImport, lambda)

		body, args, err := lambdaTranslator.translateBody(lambda)
		if err != nil {
			return nil, nil, err
		}

		if _, isLiteral := argument.(*ast.FuncLit); !isLiteral {
			if err := checkNamesAtTheCall(fileSet, info, current, lambda, call); err != nil {
				return nil, nil, err
			}
		}

		fmt.Fprintf(&replacement, ".WithLambda(%s, %s)", body, args)

		lambdas = append(lambdas, lambda)
	}

	insertAt := fileSet.Position(call.End()).Offset

	switch {
	case isLambdaMethod:
		insertAt = fileSet.Position(methodReceiver(call).End()).Offset
	case isLambdaFunction:
		insertAt = fileSet.Position(call.Args[0].End()).Offset
	}

	return &edit{start: insertAt, end: insertAt, replacement: replacement.String()}, lambdas, nil
}

func isPredicate(t types.Type) bool {
	named, isNamed := t.(*types.Named)
	return isNamed && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == linqPackagePath && named.Obj().Name() == "Predicate"
}

// functionDeclarations maps each function of the package, that is no method, to its declaration.
func functionDeclarations(info *types.Info, files []*ast.File) map[*types.Func]*ast.FuncDecl {
	declarations := map[*types.Func]*ast.FuncDecl{}

	for _, file := range files {
		for _, declaration := range file.Decls {
			function, isFunction := declaration.(*ast.FuncDecl)
			if !isFunction || function.Recv != nil || function.Body == nil {
				continue
			}

			if object, isFunc := info.Defs[function.Name].(*types.Func); isFunc {
				declarations[object] = function
			}
		}
	}

	return declarations
}

// namedFunction reads the name of a function of the package, like Select(summaryOf), as the lambda
// that its declaration is. It only reads a function of the package, because the generated code
// has to name its types and the values it captures from the call.
func namedFunction(info *types.Info, declarations map[*types.Func]*ast.FuncDecl, argument ast.Expr) (*ast.FuncLit, bool) {
	name, isName := ast.Unparen(argument).(*ast.Ident)
	if !isName {
		return nil, false
	}

	function, isFunction := info.Uses[name].(*types.Func)
	if !isFunction {
		return nil, false
	}

	declaration, found := declarations[function]
	if !found || declaration.Type.TypeParams != nil {
		return nil, false
	}

	return &ast.FuncLit{Type: declaration.Type, Body: declaration.Body}, true
}

// checkNamesAtTheCall makes sure that the names of the package that a function body uses mean the
// same thing where the query is built, because the captured values are written there. A local
// variable of the same name would change what the function means.
func checkNamesAtTheCall(fileSet *token.FileSet, info *types.Info, current *types.Package, lambda *ast.FuncLit, call *ast.CallExpr) error {
	scope := current.Scope().Innermost(call.Pos())

	var problem error

	ast.Inspect(lambda.Body, func(node ast.Node) bool {
		identifier, isIdentifier := node.(*ast.Ident)
		if !isIdentifier || problem != nil {
			return problem == nil
		}

		object := info.Uses[identifier]
		if object == nil || object.Parent() != current.Scope() {
			return true
		}

		if _, found := scope.LookupParent(identifier.Name, call.Pos()); found != object {
			problem = fmt.Errorf("%s: golinq: the function uses %s of the package, but a variable with that name hides it at this call. Rename the variable", fileSet.Position(identifier.Pos()), identifier.Name)
		}

		return true
	})

	return problem
}
