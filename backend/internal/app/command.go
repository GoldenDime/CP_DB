package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"

	"github.com/goldendime/it_project/backend/internal/academic"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

const schemaVersion = 8

var errSchema = errors.New("schema version mismatch")

func ExitCode(err error) int {
	switch {
	case errors.Is(err, academic.ErrDatabase):
		return 2
	case errors.Is(err, errSchema):
		return 4
	case errors.Is(err, academic.ErrBusy):
		return 3
	default:
		return 1
	}
}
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
		if err := migrate(ctx, c, "up"); err != nil {
			return err
		}
		return initialize(ctx, c)
	case "bootstrap-admin":
		if c.Operator == nil || len(args) != 2 {
			return fmt.Errorf("set BS_OPERATOR_DSN and supply verified user ID")
		}
		id, err := strconv.ParseInt(args[1], 10, 64)
		if err != nil {
			return err
		}
		op, err := pgxpool.NewWithConfig(ctx, c.Operator)
		if err != nil {
			return err
		}
		defer op.Close()
		return pgx.BeginFunc(ctx, op, func(tx pgx.Tx) error {
			var account int64
			const query = `
				SELECT id
				FROM users
				WHERE id = $1
				    AND is_active
				    AND NOT must_change_password
				    AND consent_at IS NOT NULL
			`
			if err := tx.QueryRow(ctx, query, id).Scan(&account); err != nil {
				return err
			}
			const insertUserRolesQuery = `
				INSERT INTO user_roles(user_id, role_id)
				SELECT
				    $1,
				    id
				FROM roles
				WHERE code = 'admin'
				ON CONFLICT
				    DO NOTHING
			`
			_, err := tx.Exec(ctx, insertUserRolesQuery, account)
			return err
		})
	}
	if args[0] == "worker" {
		c.DB.MaxConns = 4
	}
	pool, err := pgxpool.NewWithConfig(ctx, c.DB)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		return err
	}
	var version int
	const query = `
		SELECT
		    COALESCE(max(version_id), 0)
		FROM goose_db_version
		WHERE is_applied
	`
	if err := pool.QueryRow(ctx, query).Scan(&version); err != nil {
		return err
	}
	if version != schemaVersion {
		return fmt.Errorf("%w: database %d, binary %d", errSchema, version, schemaVersion)
	}
	if args[0] == "check-config" {
		return nil
	}
	if args[0] == "daily-check" {
		const summaryQuery = `
			SELECT
			    (SELECT count(*) FROM v_unlinked_teacher_accounts),
			    (SELECT count(*)
			     FROM audit_log
			     WHERE table_name = 'balances'
			         AND changed_at >= now() - INTERVAL '24 hours'
			         AND new_value ->> '_reason' = 'reconcile')
		`
		var unlinked, corrections int64
		if err := pool.QueryRow(ctx, summaryQuery).Scan(&unlinked, &corrections); err != nil {
			return err
		}
		fmt.Printf("unlinked_teacher_accounts=%d\nbalance_corrections_last_24h=%d\n", unlinked, corrections)
		return nil
	}
	s := academic.New(pool)
	switch args[0] {
	case "serve":
		return serve(ctx, pool, c)
	case "worker":
		return s.Worker(ctx)
	case "import":
		file := ""
		if len(args) == 3 && args[1] == "--file" {
			file = args[2]
		} else if len(args) != 1 {
			return fmt.Errorf("usage: import [--file path]")
		}
		result, err := s.Import(ctx, file)
		if err == nil {
			_, err = fmt.Fprintln(os.Stdout, result)
		}
		return err
	case "reconcile":
		n, err := s.Reconcile(ctx)
		if err == nil {
			fmt.Printf("corrected: %d\n", n)
		}
		return err
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}
func migrate(ctx context.Context, c Config, action string) error {
	if c.Migrator == nil {
		return fmt.Errorf("BS_MIGRATOR_DSN is required")
	}
	cfg := c.Migrator.ConnConfig.Copy()
	cfg.RuntimeParams["role"] = "mai_owner"
	db := stdlib.OpenDB(*cfg)
	defer func() { _ = db.Close() }()
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}
	switch action {
	case "up":
		return goose.UpContext(ctx, db, c.Migrations)
	case "status":
		return goose.StatusContext(ctx, db, c.Migrations)
	default:
		return fmt.Errorf("unknown migration command %q", action)
	}
}
