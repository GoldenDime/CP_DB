package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/goldendime/it_project/backend/internal/academic"
	"github.com/goldendime/it_project/backend/internal/worker"
)

const schemaVersion = 5

var errSchema = errors.New("schema version mismatch")

// ExitCode оставляет отдельные коды для ошибок БД, занятой блокировки и несовместимой схемы.
func ExitCode(err error) int {
	switch {
	case errors.Is(err, academic.ErrDatabase):
		return 2
	case errors.Is(err, errSchema):
		return 4
	case errors.Is(err, academic.ErrBusy), errors.Is(err, worker.ErrBusy):
		return 3
	default:
		return 1
	}
}

// Run выбирает команду до подключения к БД. Мигратор и оператор получают отдельные пулы.
func Run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: bsserver serve|worker|init|migrate|check-config|daily-check|version|import|reconcile|bootstrap-admin")
	}
	if args[0] == "version" {
		fmt.Printf("bsserver schema %d\n", schemaVersion)
		return nil
	}

	c, err := loadConfig()
	if err != nil {
		return err
	}

	closeLog := logging(c.LogDir, args[0])
	defer closeLog()

	switch args[0] {
	case "migrate":
		if len(args) != 2 {
			return fmt.Errorf("usage: migrate up|status")
		}
		return migrate(ctx, c, args[1])

	case "init":
		ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
		defer cancel()
		if err := migrate(ctx, c, "up"); err != nil {
			return err
		}
		return initialize(ctx, c)

	case "bootstrap-admin":
		return bootstrapAdmin(ctx, c, args)
	}

	if args[0] == "worker" {
		c.DB.MaxConns = 4
	}

	pool, err := pgxpool.NewWithConfig(ctx, c.DB)
	if err != nil {
		return err
	}
	defer pool.Close()

	if err := checkDatabase(ctx, pool); err != nil {
		return err
	}

	switch args[0] {
	case "check-config":
		return nil
	case "daily-check":
		return dailyCheck(ctx, pool)
	case "serve":
		return serve(ctx, pool, c)
	case "worker":
		return runWorker(ctx, pool, c)
	case "import":
		return importSchedule(ctx, pool, args)
	case "reconcile":
		ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
		defer cancel()
		n, err := pointsService(pool).ReconcileBalances(ctx)
		if err != nil {
			return err
		}
		_, err = fmt.Printf("corrected: %d\n", n)
		return err

	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func importSchedule(ctx context.Context, pool *pgxpool.Pool, args []string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()

	file := ""
	if len(args) == 3 && args[1] == "--file" {
		file = args[2]
	} else if len(args) != 1 {
		return fmt.Errorf("usage: import [--file path]")
	}

	result, err := academic.New(pool).Import(ctx, file)
	if err == nil {
		_, err = fmt.Fprintln(os.Stdout, result)
	}

	return err
}

func checkDatabase(ctx context.Context, pool *pgxpool.Pool) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	if err := pool.Ping(ctx); err != nil {
		return err
	}

	var version int
	const query = `
		SELECT COALESCE(max(version_id), 0)
		FROM goose_db_version
		WHERE is_applied
	`

	if err := pool.QueryRow(ctx, query).Scan(&version); err != nil {
		return err
	}
	if version != schemaVersion {
		return fmt.Errorf("%w: database %d, binary %d", errSchema, version, schemaVersion)
	}

	return nil
}
