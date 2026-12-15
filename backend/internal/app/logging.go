package app

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

func logging(dir, command string) func() {
	var dest io.Writer = os.Stdout
	var files []*dailyFile
	var imports *dailyFile

	// При недоступном каталоге вывод в stdout остаётся рабочим.
	open := func(name string) *dailyFile {
		f, err := openDaily(filepath.Join(dir, name))
		if err != nil {
			slog.Warn("open log file", "name", name, "error", err)
			return nil
		}

		files = append(files, f)
		return f
	}
	if dir != "" {
		if err := os.MkdirAll(dir, 0750); err != nil {
			slog.Warn("create log directory", "error", err)
		}
		if command == "serve" || command == "worker" {
			name := "app-api.log"
			if command == "worker" {
				name = "app-worker.log"
			}

			if f := open(name); f != nil {
				dest = io.MultiWriter(os.Stdout, f)
			}
		}

		if command == "worker" || command == "import" || command == "init" {
			imports = open("import.log")
		}
	}

	var handler slog.Handler = slog.NewJSONHandler(dest, nil)
	if imports != nil {
		handler = slog.NewMultiHandler(handler, importHandler{slog.NewJSONHandler(imports, nil)})
	}

	slog.SetDefault(slog.New(handler).With("proc", command))
	return func() {
		for _, f := range files {
			if err := f.Close(); err != nil {
				slog.New(slog.NewJSONHandler(os.Stderr, nil)).Warn("close log file", "error", err)
			}
		}
	}
}

type importHandler struct{ slog.Handler }

func (h importHandler) Handle(ctx context.Context, r slog.Record) error {
	if strings.HasPrefix(r.Message, "import_") {
		return h.Handler.Handle(ctx, r)
	}
	return nil
}

func (h importHandler) WithAttrs(a []slog.Attr) slog.Handler {
	return importHandler{h.Handler.WithAttrs(a)}
}

func (h importHandler) WithGroup(name string) slog.Handler {
	return importHandler{h.Handler.WithGroup(name)}
}
