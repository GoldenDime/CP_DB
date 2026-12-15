package app

import (
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestE06DailyRotationPreservesRecordsAndExpiresOldArchives(t *testing.T) {
	location, err := time.LoadLocation("Europe/Moscow")
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().In(location)
	yesterday := now.AddDate(0, 0, -1)
	active := filepath.Join(t.TempDir(), "app-worker.log")
	if err := os.WriteFile(active, []byte("yesterday\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(active, yesterday, yesterday); err != nil {
		t.Fatal(err)
	}

	expired := active + "." + now.AddDate(0, 0, -366).Format(time.DateOnly) + ".gz"
	if err := os.WriteFile(expired, nil, 0600); err != nil {
		t.Fatal(err)
	}

	writer, err := openDaily(active)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := writer.Write([]byte("today\n")); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	for end := time.Now().Add(5 * time.Second); ; {
		if _, err := os.Stat(expired); errors.Is(err, os.ErrNotExist) {
			break
		}
		if time.Now().After(end) {
			t.Fatal("expired archive still present")
		}

		time.Sleep(10 * time.Millisecond)
	}

	f, err := os.Open(active + "." + yesterday.Format(time.DateOnly) + ".gz")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = f.Close() }()

	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = z.Close() }()

	archived, err := io.ReadAll(z)
	if err != nil || string(archived) != "yesterday\n" {
		t.Fatalf("archive content %q: %v", archived, err)
	}

	data, err := os.ReadFile(active)
	if err != nil || string(data) != "today\n" {
		t.Fatalf("active log %q: %v", data, err)
	}
}
