package transport

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestF003OnlyPublicProductReadAndPublicAuthRoutes(t *testing.T) {
	for _, c := range []struct {
		method, path string
		want         bool
	}{
		{"GET", "/consent", true}, {"GET", "/files/products/no-photo.png", true},
		{"POST", "/auth/register/code", true}, {"GET", "/auth/register/code", false},
		{"GET", "/admin/audit", false}, {"POST", "/files/products/photo.png", false},
		{"GET", "/files/products/foo/bar", false}, {"GET", "/files/products/..", false},
	} {
		if got := public(c.method, c.path); got != c.want {
			t.Errorf("%s %s: %t", c.method, c.path, got)
		}
	}

	handler := New(nil, "").Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }))
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/files/products/no-photo.png", nil))
	if w.Code != 200 {
		t.Fatalf("public image: %d", w.Code)
	}
}
