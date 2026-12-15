package app

import (
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/goldendime/it_project/backend/internal/shop/repository/photos"
)

// Сравниваем методы и пути с собранной спецификацией, включая обе пробы вне /api/v1.
func TestRoutesMatchOpenAPI(t *testing.T) {
	t.Parallel()

	spec, err := os.ReadFile("../../api/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}

	handler, err := routes(nil, Config{Photos: photos.Config{Endpoint: "localhost:9000"}})
	if err != nil {
		t.Fatal(err)
	}

	actual := make(map[string]bool)
	err = chi.Walk(handler.(chi.Routes), func(method, path string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		actual[method+" "+path] = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	var path, method string
	for line := range strings.SplitSeq(string(spec), "\n") {
		switch {
		case strings.HasPrefix(line, "  /"):
			path = strings.TrimSuffix(strings.TrimSpace(line), ":")
			if path != "/healthz" && path != "/readyz" {
				path = "/api/v1" + path
			}

		case strings.HasPrefix(line, "    ") && !strings.HasPrefix(line, "     "):
			method = strings.ToUpper(strings.TrimSuffix(strings.TrimSpace(line), ":"))

		case strings.HasPrefix(line, "      operationId:"):
			key := method + " " + path
			if !actual[key] {
				t.Errorf("missing route %s", key)
			}
			delete(actual, key)
		}
	}

	for key := range actual {
		t.Errorf("undocumented route %s", key)
	}
}
