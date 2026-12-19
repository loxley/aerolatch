// Command coverability reports whether Go packages contain executable
// statements in function declarations or function literals. It is a
// standard-library-only helper invoked by scripts/coverage_gate.py. The
// .github/scripts directory is intentionally not part of go list ./... or
// release binaries.
package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"sort"
)

type packageFiles map[string][]string

func blockHasCoverableStatements(block *ast.BlockStmt) bool {
	if block == nil {
		return false
	}
	for _, statement := range block.List {
		if statementHasCoverableCode(statement) {
			return true
		}
	}
	return false
}

// Go's coverage instrumentation counts statements in function bodies. An
// otherwise empty nested block contributes no statement counter, while any
// other statement (including a semicolon EmptyStmt) produces coverable code.
func statementHasCoverableCode(statement ast.Stmt) bool {
	switch typed := statement.(type) {
	case *ast.BlockStmt:
		return blockHasCoverableStatements(typed)
	case *ast.LabeledStmt:
		return statementHasCoverableCode(typed.Stmt)
	default:
		return true
	}
}

func packageHasStatements(fset *token.FileSet, files []string) (bool, error) {
	coverable := false
	for _, path := range files {
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return false, fmt.Errorf("parse %s: %w", path, err)
		}
		if coverable {
			continue
		}
		ast.Inspect(file, func(node ast.Node) bool {
			if coverable {
				return false
			}
			var body *ast.BlockStmt
			switch n := node.(type) {
			case *ast.FuncDecl:
				body = n.Body
			case *ast.FuncLit:
				body = n.Body
			}
			if body != nil && blockHasCoverableStatements(body) {
				coverable = true
				return false
			}
			return true
		})
	}
	return coverable, nil
}

func main() {
	var input packageFiles
	if err := json.NewDecoder(os.Stdin).Decode(&input); err != nil {
		fmt.Fprintf(os.Stderr, "coverability: decode input: %v\n", err)
		os.Exit(2)
	}
	paths := make([]string, 0, len(input))
	for path := range input {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	output := make(map[string]bool, len(input))
	for _, packagePath := range paths {
		files := append([]string(nil), input[packagePath]...)
		sort.Strings(files)
		coverable, err := packageHasStatements(token.NewFileSet(), files)
		if err != nil {
			fmt.Fprintf(os.Stderr, "coverability: %v\n", err)
			os.Exit(2)
		}
		output[packagePath] = coverable
	}
	if err := json.NewEncoder(os.Stdout).Encode(output); err != nil {
		fmt.Fprintf(os.Stderr, "coverability: encode output: %v\n", err)
		os.Exit(2)
	}
}
