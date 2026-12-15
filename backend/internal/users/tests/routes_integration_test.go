package users_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/goldendime/it_project/backend/internal/users/model"
	"github.com/goldendime/it_project/backend/internal/users/repository/postgres"
	"github.com/goldendime/it_project/backend/internal/users/service"
	transport "github.com/goldendime/it_project/backend/internal/users/transport/http"
	"github.com/goldendime/it_project/backend/pkg/web"
)

type mailbox struct{ code string }

func (m *mailbox) Send(_ context.Context, _, _, code string, _ int) error {
	m.code = code
	return nil
}

func TestF1F003RegistrationLoginResetOverHTTP(t *testing.T) {
	dsn := os.Getenv("BS_TEST_DSN")
	if dsn == "" {
		t.Skip("requires isolated PostgreSQL with reference seed and BS_TEST_DSN")
	}

	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	var domain string
	const query = `
		SELECT split_part(value, ',', 1)
		FROM parameters
		WHERE code = 'email_domains'
	`

	if err := pool.QueryRow(t.Context(), query).Scan(&domain); err != nil {
		t.Fatal(err)
	}

	var tag [12]byte
	_, _ = rand.Read(tag[:])
	value := hex.EncodeToString(tag[:])
	email := "httptest-" + value + "@" + domain
	mail := &mailbox{}
	cfg := users.Config{ConsentVersion: "test-v1", OTPSecret: value}
	h := transport.New(service.New(postgres.Repository{Pool: pool}, mail, cfg), "")

	r := chi.NewRouter()
	r.Use(web.Boundary)
	r.Route("/api/v1", func(api chi.Router) { api.Use(h.Middleware); h.Register(api) })
	call := func(method, path, token string, input map[string]any, status int) map[string]any {
		t.Helper()
		var body bytes.Buffer
		if input != nil {
			if err := json.NewEncoder(&body).Encode(input); err != nil {
				t.Fatal(err)
			}
		}

		req := httptest.NewRequest(method, "/api/v1"+path, &body)
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}

		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s %s: got status %d, want %d", method, path, w.Code, status)
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("missing no-store for", path)
		}
		if status == http.StatusNoContent {
			return nil
		}

		var out map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if status >= 400 {
			e, ok := out["error"].(map[string]any)
			if !ok || e["code"] == "" || e["request_id"] != w.Header().Get("X-Request-ID") {
				t.Fatal("invalid HTTP error", path)
			}
		}

		return out
	}
	call("GET", "/me", "", nil, 401)

	m := call("GET", "/consent", "", nil, 200)
	call("POST", "/auth/register/code", "", map[string]any{"email": email, "consent": false}, 422)
	call("POST", "/auth/register/code", "", map[string]any{"email": email, "consent": true}, 200)
	if len(mail.code) != 6 {
		t.Fatal("missing registration email")
	}

	payload := map[string]any{"email": email, "full_name": "Участник Испытаний", "password": value, "code": mail.code, "consent": true, "consent_version": "wrong"}
	call("POST", "/auth/register", "", payload, 409)
	payload["consent_version"] = m["consent_version"]
	registered := call("POST", "/auth/register", "", payload, 201)
	token := registered["token"].(string)
	if len(token) != 43 {
		t.Fatal("invalid token length")
	}

	me := call("GET", "/me", token, nil, 200)
	if me["email"] != email || me["student_id"] != nil {
		t.Fatal("wrong profile")
	}

	groups := call("GET", "/groups", token, nil, http.StatusOK)
	items, ok := groups["items"].([]any)
	if !ok || len(items) == 0 {
		t.Fatal("expected demo groups")
	}

	group := items[0].(map[string]any)
	filtered := call("GET", "/groups?faculty_id="+group["faculty_id"].(string)+"&course="+fmt.Sprint(group["course"]), token, nil, http.StatusOK)
	matches := filtered["items"].([]any)
	if len(matches) == 0 {
		t.Fatal("expected at least one group matching both filters")
	}

	for _, item := range matches {
		got := item.(map[string]any)
		if got["faculty_id"] != group["faculty_id"] || got["course"] != group["course"] {
			t.Fatalf("group outside requested faculty/course: %v", got)
		}
	}

	call("GET", "/groups?course=0", token, nil, http.StatusUnprocessableEntity)
	call("POST", "/auth/password-reset/code", "", map[string]any{"email": email}, 200)
	newPassword := "new-" + value
	call("POST", "/auth/password-reset", "", map[string]any{"email": email, "code": mail.code, "new_password": newPassword}, 204)
	call("GET", "/me", token, nil, 401)
	call("POST", "/auth/login", "", map[string]any{"email": email, "password": value}, 401)
	logged := call("POST", "/auth/login", "", map[string]any{"email": email, "password": newPassword}, 200)

	second := logged["token"].(string)
	call("POST", "/auth/logout", second, nil, 204)
	call("GET", "/me", second, nil, 401)
}
