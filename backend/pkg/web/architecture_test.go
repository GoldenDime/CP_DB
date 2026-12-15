package web_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Проверяем и вложенные пакеты, иначе перенос кода в подкаталог
// позволил бы незаметно завязать бизнес-правило на HTTP или драйвер БД.
func TestBusinessLayersDependInward(t *testing.T) {
	root := filepath.Join("..", "..", "internal")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}

		dirs := strings.Split(filepath.ToSlash(filepath.Dir(path)), "/")
		if !slices.Contains(dirs, "service") && !slices.Contains(dirs, "model") && !slices.Contains(dirs, "pkg") {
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
					t.Errorf("%s: domain package imports %s", path, dep)
				}
			}
		}

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
