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

// A function body or literal is coverable when it contains at least one
// statement. Go coverage instrumentation is version-dependent for a body
// containing only an empty nested block ({ {} }): Go 1.24.2 emits a
// one-statement counter, while newer toolchains may emit zero statements. A
// non-empty statement list is therefore treated conservatively as coverable,
// while an empty body/literal ({}) is not.
func blockHasCoverableStatements(block *ast.BlockStmt) bool {
	return block != nil && len(block.List) > 0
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
