package app

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/goldendime/it_project/backend/internal/accounts"
	"github.com/goldendime/it_project/backend/internal/shop/repository/photos"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Config struct {
	DB, Migrator, Operator                                                              *pgxpool.Config
	Accounts                                                                            accounts.Config
	Photos                                                                              photos.Config
	Address, Origin, Mode, Dataset, Migrations, Reference, FixtureDir, Schedule, LogDir string
}

func setting(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
func secret(key string) (string, error) {
	if path := os.Getenv(key + "_FILE"); path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("read %s: %w", key, err)
		}
		return strings.TrimSpace(string(b)), nil
	}
	return os.Getenv(key), nil
}
func database(dsn, password string) (*pgxpool.Config, error) {
	raw := os.Getenv(dsn)
	if raw == "" {
		return nil, nil
	}
	cfg, err := pgxpool.ParseConfig(raw)
	if err != nil {
		return nil, fmt.Errorf("invalid %s", dsn)
	}
	pw, err := secret(password)
	if err != nil {
		return nil, err
	}
	if pw != "" {
		cfg.ConnConfig.Password = pw
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = "mai,pg_catalog"
	cfg.ConnConfig.RuntimeParams["timezone"] = "Europe/Moscow"
	return cfg, nil
}
func loadConfig() (Config, error) {
	c := Config{Address: setting("BS_HTTP_ADDR", ":8080"), Origin: setting("BS_PUBLIC_URL", "https://localhost"), Mode: setting("BS_ENV", "dev"), Dataset: setting("BS_DATASET", "empty"), Migrations: setting("BS_MIGRATIONS", "/app/migrations"), Reference: setting("BS_REFERENCE", "/app/reference.sql"), FixtureDir: setting("BS_FIXTURE_DIR", "/var/lib/points"), Schedule: os.Getenv("BS_IMPORT_FILE"), LogDir: os.Getenv("BS_LOG_DIR")}
	var err error
	if c.DB, err = database("BS_DB_DSN", "BS_DB_PASSWORD"); err != nil {
		return c, err
	}
	if c.Migrator, err = database("BS_MIGRATOR_DSN", "BS_MIGRATOR_PASSWORD"); err != nil {
		return c, err
	}
	if c.Operator, err = database("BS_OPERATOR_DSN", "BS_OPERATOR_PASSWORD"); err != nil {
		return c, err
	}
	if c.DB == nil {
		return c, fmt.Errorf("BS_DB_DSN is required")
	}
	c.DB.MaxConns = 20
	c.Accounts.OTPSecret, err = secret("BS_OTP_SECRET")
	if err != nil {
		return c, err
	}
	if len(c.Accounts.OTPSecret) < 32 {
		return c, fmt.Errorf("BS_OTP_SECRET needs at least 32 bytes")
	}
	c.Accounts.ConsentVersion = setting("BS_CONSENT_VERSION", "2026-12-06")
	c.Accounts.ConsentText = setting("BS_CONSENT_TEXT", "Я соглашаюсь на обработку почты, имени, группы и данных посещаемости для работы учебного стенда «Баллы МАИ».")
	c.Accounts.SMTPAddr = setting("BS_SMTP_ADDR", "mailpit:1025")
	c.Accounts.SMTPFrom = setting("BS_SMTP_FROM", "points@mai.demo")
	c.Accounts.SMTPUser = os.Getenv("BS_SMTP_USER")
	c.Accounts.SMTPPassword, err = secret("BS_SMTP_PASSWORD")
	if err != nil {
		return c, err
	}
	c.Accounts.SMTPRequireTLS = c.Mode == "prod" || os.Getenv("BS_SMTP_REQUIRE_TLS") == "true"
	c.Accounts.TrustedProxyCIDR = os.Getenv("BS_TRUSTED_PROXY")
	c.Accounts.SessionTTL, err = time.ParseDuration(setting("BS_SESSION_TTL", "336h"))
	if err != nil {
		return c, err
	}
	c.Photos = photos.Config{Endpoint: setting("BS_S3_ENDPOINT", "minio:9000"), Bucket: setting("BS_S3_BUCKET", "products"), AccessKey: os.Getenv("BS_S3_ACCESS_KEY"), Secure: os.Getenv("BS_S3_TLS") == "true"}
	c.Photos.SecretKey, err = secret("BS_S3_SECRET_KEY")
	if err != nil {
		return c, err
	}
	if c.Mode == "prod" && (os.Getenv("BS_CONSENT_TEXT") == "" || c.Accounts.SMTPUser == "" || c.Photos.SecretKey == "" || c.Dataset == "demo" || os.Getenv("BS_MAIL_MODE") == "log") {
		return c, fmt.Errorf("production requires explicit consent text, SMTP and object credentials, and a clean dataset")
	}
	return c, nil
}
