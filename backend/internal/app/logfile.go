package app

import (
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// dailyFile rotates on the first write of each Moscow calendar day. A failed
// rotation keeps the active log writable and lets the business request finish.
type dailyFile struct {
	mu        sync.Mutex
	file      *os.File
	path, day string
	location  *time.Location
}

func openDaily(path string) (*dailyFile, error) {
	loc, err := time.LoadLocation("Europe/Moscow")
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0640)
	if err != nil {
		return nil, err
	}
	stat, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return &dailyFile{file: f, path: path, day: stat.ModTime().In(loc).Format(time.DateOnly), location: loc}, nil
}
func (d *dailyFile) Close() error { d.mu.Lock(); defer d.mu.Unlock(); return d.file.Close() }
func (d *dailyFile) Write(b []byte) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now().In(d.location)
	today := now.Format(time.DateOnly)
	if today != d.day {
		archive := d.path + "." + d.day
		if err := os.Rename(d.path, archive); err == nil {
			if next, err := os.OpenFile(d.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0640); err == nil {
				_ = d.file.Close()
				d.file = next
				d.day = today
				go compressLog(archive, d.path, now)
			} else {
				_ = os.Rename(archive, d.path)
			}
		}
	}
	return d.file.Write(b)
}
func compressLog(archive, base string, now time.Time) {
	in, err := os.Open(archive)
	if err != nil {
		return
	}
	defer func() { _ = in.Close() }()
	tmp := archive + ".gz.tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0640)
	if err != nil {
		return
	}
	w := gzip.NewWriter(out)
	_, writeErr := io.Copy(w, in)
	gzipErr := w.Close()
	closeErr := out.Close()
	if writeErr == nil && gzipErr == nil && closeErr == nil && os.Rename(tmp, archive+".gz") == nil {
		_ = os.Remove(archive)
	}
	paths, _ := filepath.Glob(base + ".????-??-??.gz")
	for _, path := range paths {
		date := strings.TrimSuffix(strings.TrimPrefix(path, base+"."), ".gz")
		if date < now.AddDate(0, 0, -365).Format(time.DateOnly) {
			_ = os.Remove(path)
		}
	}
}
