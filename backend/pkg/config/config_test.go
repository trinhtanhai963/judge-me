package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadDotEnv(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".env")

	content := `# comment line

DB_HOST=db.example.com
QUOTED="quoted value"
SINGLE='single value'
WITH_SPACES  =  padded
EMPTY=
NOT_A_PAIR
ALREADY_SET=from-file
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	// A real environment variable must win over the file.
	t.Setenv("ALREADY_SET", "from-env")

	for _, k := range []string{"DB_HOST", "QUOTED", "SINGLE", "WITH_SPACES", "EMPTY", "NOT_A_PAIR"} {
		t.Setenv(k, "") // registers cleanup
		os.Unsetenv(k)
	}

	loadDotEnv(path)

	checks := map[string]string{
		"DB_HOST":     "db.example.com",
		"QUOTED":      "quoted value",
		"SINGLE":      "single value",
		"WITH_SPACES": "padded",
		"EMPTY":       "",
		"ALREADY_SET": "from-env",
	}
	for key, want := range checks {
		if got := os.Getenv(key); got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}

	if _, ok := os.LookupEnv("NOT_A_PAIR"); ok {
		t.Error("a line without = should be skipped, not set")
	}
}

func TestLoadDotEnvMissingFileIsFine(t *testing.T) {
	// Production has no .env; this must be a no-op rather than a failure.
	loadDotEnv(filepath.Join(t.TempDir(), "does-not-exist"))
}

func TestValidateRejectsDefaultSecretInProduction(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	cfg := &Config{}
	cfg.Database.Host = "localhost"
	cfg.Database.Password = "strong-db-pass"
	cfg.RabbitMQ.URI = "amqp://vnoj:strong-rmq@rabbitmq:5672/"
	cfg.JWT.Secret = defaultJWTSecret

	if err := cfg.Validate(); err == nil {
		t.Error("production must refuse the default JWT secret")
	}

	cfg.JWT.Secret = "change-me-in-production-min-32-chars"
	if err := cfg.Validate(); err == nil {
		t.Error("production must refuse placeholder JWT secret containing change-me")
	}

	cfg.JWT.Secret = "a-sufficiently-long-real-secret"
	if err := cfg.Validate(); err != nil {
		t.Errorf("a real secret should pass: %v", err)
	}

	cfg.Database.Password = "postgres"
	if err := cfg.Validate(); err == nil {
		t.Error("production must refuse default DB password")
	}
	cfg.Database.Password = "strong-db-pass"

	cfg.RabbitMQ.URI = "amqp://guest:guest@rabbitmq:5672/"
	if err := cfg.Validate(); err == nil {
		t.Error("production must refuse default RabbitMQ guest URI")
	}
}

func TestValidateRejectsShortSecret(t *testing.T) {
	cfg := &Config{}
	cfg.Database.Host = "localhost"
	cfg.JWT.Secret = "tooshort"

	if err := cfg.Validate(); err == nil {
		t.Error("a secret under 16 characters must be rejected")
	}
}
