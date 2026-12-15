package app

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

// Администратора назначает оператор под собственной учётной записью БД.
func bootstrapAdmin(ctx context.Context, c Config, args []string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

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
		var userID int64
		const query = `
			SELECT id
			FROM users
			WHERE id = $1
			    AND is_active
			    AND NOT must_change_password
			    AND consent_at IS NOT NULL
		`

		if err := tx.QueryRow(ctx, query, id).Scan(&userID); err != nil {
			return err
		}

		const insertUserRolesQuery = `
			INSERT INTO user_roles(user_id, role_id)
			SELECT
			    $1,
			    id
			FROM roles
			WHERE code = 'admin'
			ON CONFLICT DO NOTHING
		`
		_, err := tx.Exec(ctx, insertUserRolesQuery, userID)
		return err
	})
}

func dailyCheck(ctx context.Context, pool *pgxpool.Pool) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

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

	_, err := fmt.Printf("unlinked_teacher_accounts=%d\nbalance_corrections_last_24h=%d\n", unlinked, corrections)
	return err
}

func migrate(ctx context.Context, c Config, action string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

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
