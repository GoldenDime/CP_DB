package app

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/goldendime/it_project/backend/internal/academic"
	"github.com/goldendime/it_project/backend/internal/accounts"
	"github.com/goldendime/it_project/backend/internal/shop/repository/photos"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func initialize(ctx context.Context, c Config) error {
	if c.Dataset != "empty" && c.Dataset != "demo" {
		return fmt.Errorf("unknown BS_DATASET %q", c.Dataset)
	}
	cfg := c.Migrator.Copy()
	cfg.ConnConfig.RuntimeParams["role"] = "mai_owner"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return err
	}
	defer pool.Close()
	reference, err := os.ReadFile(c.Reference)
	if err != nil {
		return err
	}
	if _, err = pool.Exec(ctx, string(reference)); err != nil {
		return fmt.Errorf("reference data: %w", err)
	}
	if err = initializeDataset(ctx, pool, c); err != nil {
		return err
	}
	if c.Dataset == "demo" {
		if c.Operator == nil {
			return fmt.Errorf("demo bootstrap requires BS_OPERATOR_DSN")
		}
		op, err := pgxpool.NewWithConfig(ctx, c.Operator)
		if err != nil {
			return err
		}
		defer op.Close()
		const query = `
			INSERT INTO user_roles(user_id, role_id)
			SELECT
			    u.id,
			    r.id
			FROM users u,
			    roles r
			WHERE u.email =('admin' || '@staff.mai.demo')
			    AND u.is_active
			    AND u.consent_at IS NOT NULL
			    AND r.code = 'admin'
			ON CONFLICT
			    DO NOTHING
		`
		_, err = op.Exec(ctx, query)
		if err != nil {
			return err
		}
	}
	if c.Schedule != "" {
		data, err := os.ReadFile(setting("BS_SCHEDULE_TEMPLATE", "/app/ops/schedule-demo.json"))
		if err != nil {
			return err
		}
		loc, err := time.LoadLocation("Europe/Moscow")
		if err != nil {
			return err
		}
		data = []byte(strings.ReplaceAll(string(data), "{{today}}", time.Now().In(loc).Format("2006-01-02")))
		if err := os.MkdirAll(filepath.Dir(c.Schedule), 0750); err != nil {
			return err
		}
		if err = os.WriteFile(c.Schedule+".tmp", data, 0640); err != nil {
			return err
		}
		if err = os.Rename(c.Schedule+".tmp", c.Schedule); err != nil {
			return err
		}
		app, err := pgxpool.NewWithConfig(ctx, c.DB)
		if err != nil {
			return err
		}
		defer app.Close()
		_, err = academic.New(app).Import(ctx, c.Schedule)
		return err
	}
	return nil
}
func initializeDataset(ctx context.Context, pool *pgxpool.Pool, c Config) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		const query = `
			SELECT
			    pg_advisory_xact_lock(hashtext('dataset_init'))
		`
		if _, err := tx.Exec(ctx, query); err != nil {
			return err
		}
		var current string
		const selectInstallationQuery = `
			SELECT dataset
			FROM installation
		`
		err := tx.QueryRow(ctx, selectInstallationQuery).Scan(&current)
		if err == nil {
			if current != c.Dataset {
				return fmt.Errorf("existing dataset %q, requested %q; choose another Compose project for a fresh demo", current, c.Dataset)
			}
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if c.Mode == "demo" || c.Mode == "test" {
			const query = `
				UPDATE parameters
				SET
				    value = 'student.mai.demo,staff.mai.demo'
				WHERE code = 'email_domains'
			`
			if _, err = tx.Exec(ctx, query); err != nil {
				return err
			}
		}
		if c.Dataset == "demo" {
			var exists bool
			const query = `
				SELECT
				    EXISTS (
				        SELECT id
				        FROM users
				        UNION ALL
				        SELECT
				            id::bigint
				        FROM products)
			`
			if err = tx.QueryRow(ctx, query).Scan(&exists); err != nil {
				return err
			}
			if exists {
				return fmt.Errorf("demo fixtures require a fresh database")
			}
			if err = demo(ctx, tx, c); err != nil {
				return err
			}
		}
		const insertInstallationQuery = `
			INSERT INTO installation(dataset)
			    VALUES ($1)
		`
		_, err = tx.Exec(ctx, insertInstallationQuery, c.Dataset)
		return err
	})
}

// demoTables lists the CSV files of db/seed/demo and their staging tables
// from demo-staging.sql. Rows reference each other by natural keys.
var demoTables = []string{"faculties", "subjects", "groups", "users", "students", "teachers", "user_roles", "products"}

func demo(ctx context.Context, tx pgx.Tx, c Config) error {
	password, err := demoPassword(setting("BS_DEMO_PASSWORD_FILE", "/db-secrets/demo-password"))
	if err != nil {
		return err
	}
	dir := setting("BS_DEMO_DIR", "/app/seed")
	const query = `
		SELECT
		    set_config('demo.hash', 'pending individual hash', TRUE)
	`
	if _, err = tx.Exec(ctx, query); err != nil {
		return err
	}
	if err = execFile(ctx, tx, filepath.Join(dir, "demo-staging.sql")); err != nil {
		return fmt.Errorf("demo staging tables: %w", err)
	}
	for _, name := range demoTables {
		if err = copyCSV(ctx, tx, filepath.Join(dir, "demo", name+".csv"), "demo_"+name); err != nil {
			return fmt.Errorf("load demo %s.csv: %w", name, err)
		}
	}
	if err = execFile(ctx, tx, filepath.Join(dir, "demo-fixture.sql")); err != nil {
		return fmt.Errorf("load demo fixtures: %w", err)
	}
	const insertAdminQuery = `
		SELECT
		    set_config('app.user_id', '', TRUE);

		INSERT INTO users(email, full_name, password_hash, consent_at, consent_version)
		    VALUES (('admin' || '@staff.mai.demo'), 'Администратор стенда', 'pending', now(), 'demo')
	`
	if _, err = tx.Exec(ctx, insertAdminQuery); err != nil {
		return err
	}
	const listUsersQuery = `
		SELECT id
		FROM users
		ORDER BY id
	`
	rows, err := tx.Query(ctx, listUsersQuery)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	for _, id := range ids {
		hash, err := accounts.HashPassword(password)
		if err != nil {
			return err
		}
		const query = `
			UPDATE users
			SET
			    password_hash = $1
			WHERE id = $2
		`
		if _, err = tx.Exec(ctx, query, hash, id); err != nil {
			return err
		}
	}
	return demoPhotos(ctx, tx, c, filepath.Join(dir, "demo", "photos"))
}

// execFile runs a multi-statement SQL file inside the installation transaction.
func execFile(ctx context.Context, tx pgx.Tx, path string) error {
	script, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, string(script))
	return err
}

// copyCSV streams a CSV file through client-side COPY, the same path as psql \copy.
// The server parses CSV, checks the header against the staging columns and casts values.
func copyCSV(ctx context.Context, tx pgx.Tx, path, table string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	data := bufio.NewReader(file)
	// Excel prepends a UTF-8 byte order mark that would become part of the first header.
	if mark, err := data.Peek(3); err == nil && bytes.Equal(mark, []byte{0xEF, 0xBB, 0xBF}) {
		if _, err = data.Discard(3); err != nil {
			return err
		}
	}
	const query = `
		COPY %s FROM STDIN WITH (FORMAT csv, HEADER MATCH, ENCODING 'UTF8')
	`
	_, err = tx.Conn().PgConn().CopyFrom(ctx, data, fmt.Sprintf(query, pgx.Identifier{"pg_temp", table}.Sanitize()))
	return err
}

// demoPhotos uploads photo_file of products.csv to object storage and stores the keys.
func demoPhotos(ctx context.Context, tx pgx.Tx, c Config, dir string) error {
	const query = `
		SELECT
		    name,
		    photo_file
		FROM demo_products
		WHERE photo_file IS NOT NULL
		ORDER BY name
	`
	rows, err := tx.Query(ctx, query)
	if err != nil {
		return err
	}
	type photo struct{ Name, File string }
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[photo])
	if err != nil || len(list) == 0 {
		return err
	}
	store, err := photos.New(c.Photos)
	if err != nil {
		return err
	}
	for _, p := range list {
		if filepath.Base(p.File) != p.File {
			return fmt.Errorf("products.csv: photo_file %q must be a file name", p.File)
		}
		image, err := os.ReadFile(filepath.Join(dir, p.File))
		if err != nil {
			return err
		}
		key, err := store.Save(ctx, image)
		if err != nil {
			return err
		}
		const updateProductsQuery = `
			UPDATE products
			SET
			    photo_path = $1
			WHERE name = $2
		`
		if _, err = tx.Exec(ctx, updateProductsQuery, key, p.Name); err != nil {
			return err
		}
	}
	return nil
}
func demoPassword(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read generated demo credential: %w", err)
	}
	password := strings.TrimSpace(string(data))
	if len(password) < 32 {
		return "", errors.New("demo credential is too short")
	}
	return password, nil
}
