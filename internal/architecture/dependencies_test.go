// Package architecture checks dependency boundaries without adding a runtime
// dependency to the engines it protects.
package architecture

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestInternalPackagesDoNotImportSDKFacades(t *testing.T) {
	// Go runs a package's tests in its source directory.
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}

	positions := token.NewFileSet()

	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}

		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			return nil
		}

		file, err := parser.ParseFile(positions, path, nil, 0)
		if err != nil {
			return err
		}

		relative, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return err
		}

		owner := filepath.ToSlash(relative)
		// The CLI is an SDK consumer/composition root, not an SDK engine.
		if owner == "cli" || strings.HasPrefix(owner, "cli/") {
			return nil
		}

		for _, spec := range file.Imports {
			importPath, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}

			if importPath != "alloy" && !strings.HasPrefix(importPath, "alloy/") {
				continue
			}

			if strings.HasPrefix(importPath, "alloy/internal/") {
				continue
			}
			// OAuth deliberately consumes the public, injectable locked-store
			// contract. It must not construct or select a concrete store.
			if owner == "mcp/auth" && importPath == "alloy/credentials" {
				name := "credentials"
				if spec.Name != nil {
					name = spec.Name.Name
				}

				if name == "." || name == "_" {
					t.Errorf("%s: credential contracts require an explicit package identifier", positions.Position(spec.Pos()))
					continue
				}

				ast.Inspect(file, func(node ast.Node) bool {
					selector, ok := node.(*ast.SelectorExpr)
					if !ok {
						return true
					}

					identifier, ok := selector.X.(*ast.Ident)
					if ok && identifier.Name == name && selector.Sel.Name != "Store" && selector.Sel.Name != "Record" {
						t.Errorf("%s: OAuth engine may consume credential Store/Record contracts, not credentials.%s", positions.Position(selector.Pos()), selector.Sel.Name)
					}

					return true
				})

				continue
			}

			t.Errorf("%s: internal/%s imports SDK facade %s; map settings at the public boundary instead", positions.Position(spec.Pos()), owner, importPath)
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
