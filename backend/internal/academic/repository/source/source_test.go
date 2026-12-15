package source

import (
	"context"
	"crypto/md5"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const example = `{"group":"G-1","07.12.2026":{"pairs":{"09:00:00":{"Data  systems":{"time_start":"09:00:00","time_end":"10:30:00","lector":{"synthetic-guid":"Sample Teacher"},"type":{"ПЗ":1},"room":{"one":"101"}}}}}}`

func TestFT11_FileAndSiteUseMAIStructure(t *testing.T) {
	file := filepath.Join(t.TempDir(), "schedule.json")
	if err := os.WriteFile(file, []byte(`{"source":"test","groups":[{"name":"G-1","fac":"Institute","course":"1","schedule":`+example+`}]}`), 0600); err != nil {
		t.Fatal(err)
	}

	local, err := (Source{}).Load(t.Context(), file)
	if err != nil || len(local.Lessons) != 1 {
		t.Fatalf("file: %+v %v", local, err)
	}

	var attempts atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/groups.json":
			if _, err := fmt.Fprint(w, `[{"name":"G-1","fac":"Institute","course":"1","level":"Bachelor"}]`); err != nil {
				t.Error(err)
			}
		case fmt.Sprintf("/%x.json", md5.Sum([]byte("G-1"))):
			if attempts.Add(1) < 3 {
				w.WriteHeader(503)
				return
			}
			if _, err := fmt.Fprint(w, example); err != nil {
				t.Error(err)
			}

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	remote, err := (Source{URL: srv.URL, RetryBase: time.Millisecond}).Load(t.Context(), "")
	if err != nil || len(remote.Lessons) != 1 || remote.Lessons[0] != local.Lessons[0] || attempts.Load() != 3 {
		t.Fatalf("site: %+v %v attempts=%d", remote, err, attempts.Load())
	}

	m := remote.Lessons[0]
	if m.Kind != "practice" || m.Subject != "Data systems" || m.Teacher != "synthetic-guid" || m.Room != "101" {
		t.Fatal(m)
	}
}

func TestFT11_MalformedSelectedGroupAbortsImport(t *testing.T) {
	for _, bad := range []string{
		strings.Replace(example, `"synthetic-guid":"Sample Teacher"`, `"a":"One","b":"Two"`, 1),
		strings.Replace(example, "09:00:00", "07:00:00", 1),
		strings.Replace(example, "07.12.2026", "invalid date", 1),
		strings.Replace(example, "G-1", "G-2", 1),
		`{"group":"G-1","01.01.2026":{"day":"Friday"}}`,
	} {
		if _, err := parse("G-1", []byte(bad)); err == nil {
			t.Fatalf("accepted malformed schedule %s", bad)
		}
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	s := Source{URL: "https://fixture.invalid"}
	if _, err := s.Load(ctx, ""); err == nil {
		t.Fatal("cancelled load succeeded")
	}
}
