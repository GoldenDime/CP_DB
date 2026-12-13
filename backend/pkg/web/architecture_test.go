package web_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Business rules and domain values must compile without knowing which HTTP or
// PostgreSQL implementation the application wires in.
func TestBusinessLayersDependInward(t *testing.T) {
	root := filepath.Join("..", "..", "internal")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		layer := filepath.Base(filepath.Dir(path))
		if layer != "service" && layer != "pkg" {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, spec := range file.Imports {
			dep, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			for _, forbidden := range []string{"net/http", "database/sql", "github.com/jackc/pgx", "github.com/go-chi/chi", "/repository", "/transport", "/pkg/web"} {
				if strings.Contains(dep, forbidden) {
					t.Errorf("%s: %s layer imports %s", path, layer, dep)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
