package config

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// defaultJWTSecret is a dev-only placeholder; Validate rejects it in production.
const defaultJWTSecret = "dev-insecure-jwt-secret-change-me"

type Config struct {
	// Database
	Database DatabaseConfig
	// Redis
	Redis RedisConfig
	// RabbitMQ
	RabbitMQ RabbitMQConfig
	// HTTP Server
	HTTP HTTPConfig
	// TCP Bridge
	Bridge BridgeConfig
	// JWT
	JWT JWTConfig
	// Session
	Session SessionConfig
	// Storage
	Storage StorageConfig
	// Site
	Site SiteConfig
	// Judge limits
	Judge JudgeLimitsConfig
	// SMTP
	SMTP                 SMTPConfig
	WebAuthn             WebAuthnConfig
	RequireEmailVerified bool
}

type WebAuthnConfig struct {
	RPID          string
	RPDisplayName string
	RPOrigins     []string
}

type SMTPConfig struct {
	Host     string
	Port     int
	Username string
	Password string
}

type DatabaseConfig struct {
	Host         string
	Port         int
	User         string
	Password     string
	DBName       string
	SSLMode      string
	MaxOpenConns int
	MaxIdleConns int
	MaxLifetime  time.Duration
}

func (c DatabaseConfig) DSN() string {
	return fmt.Sprintf("postgres://%s:%s@%s:%d/%s?sslmode=%s",
		c.User, c.Password, c.Host, c.Port, c.DBName, c.SSLMode)
}

type RedisConfig struct {
	Host     string
	Port     int
	Password string
	DB       int
}

func (c RedisConfig) Addr() string {
	return fmt.Sprintf("%s:%d", c.Host, c.Port)
}

type RabbitMQConfig struct {
	URI string
}

type HTTPConfig struct {
	Port         string
	ReadTimeout  time.Duration
	WriteTimeout time.Duration
	BodyLimit    int    // bytes
	CORSOrigins  string // comma-separated allowed origins
}

type BridgeConfig struct {
	Port string
}

type JWTConfig struct {
	Secret        string
	AccessExpiry  time.Duration
	RefreshExpiry time.Duration
}

type SessionConfig struct {
	CookieName string
	TTL        time.Duration
	Secure     bool
	Domain     string
	SameSite   string
}

type StorageConfig struct {
	Type     string // "local" or "s3"
	BasePath string
	S3Bucket string
	S3Region string
}

type SiteConfig struct {
	Name            string
	URL             string
	DefaultLanguage string
}

type JudgeLimitsConfig struct {
	MinTimeLimit   float64
	MaxTimeLimit   float64
	MinMemoryLimit int
	MaxMemoryLimit int
	MinPoints      float64
}

func LoadConfig() (*Config, error) {
	// A .env file is a development convenience; real deployments set real
	// environment variables, which always win over the file.
	loadDotEnv(".env")

	cfg := &Config{
		Database: DatabaseConfig{
			Host:         getEnv("DB_HOST", "localhost"),
			Port:         getEnvInt("DB_PORT", 5432),
			User:         getEnv("DB_USER", "postgres"),
			Password:     getEnv("DB_PASSWORD", "postgres"),
			DBName:       getEnv("DB_NAME", "vnoj"),
			SSLMode:      getEnv("DB_SSLMODE", "disable"),
			MaxOpenConns: getEnvInt("DB_MAX_OPEN_CONNS", 25),
			MaxIdleConns: getEnvInt("DB_MAX_IDLE_CONNS", 25),
			MaxLifetime:  getEnvDuration("DB_MAX_LIFETIME", 5*time.Minute),
		},
		Redis: RedisConfig{
			Host:     getEnv("REDIS_HOST", "localhost"),
			Port:     getEnvInt("REDIS_PORT", 6379),
			Password: getEnv("REDIS_PASSWORD", ""),
			DB:       getEnvInt("REDIS_DB", 0),
		},
		RabbitMQ: RabbitMQConfig{
			URI: getEnv("RABBITMQ_URI", "amqp://guest:guest@localhost:5672/"),
		},
		HTTP: HTTPConfig{
			Port:         getEnv("HTTP_PORT", "8080"),
			ReadTimeout:  getEnvDuration("HTTP_READ_TIMEOUT", 10*time.Second),
			WriteTimeout: getEnvDuration("HTTP_WRITE_TIMEOUT", 10*time.Second),
			BodyLimit:    getEnvInt("HTTP_BODY_LIMIT", 132*1024*1024),
			CORSOrigins:  getEnv("HTTP_CORS_ORIGINS", "http://localhost:3000"),
		},
		Bridge: BridgeConfig{
			Port: getEnv("BRIDGE_PORT", "1506"),
		},
		JWT: JWTConfig{
			Secret:        getEnv("JWT_SECRET", defaultJWTSecret),
			AccessExpiry:  getEnvDuration("JWT_ACCESS_EXPIRY", 15*time.Minute),
			RefreshExpiry: getEnvDuration("JWT_REFRESH_EXPIRY", 7*24*time.Hour),
		},
		Session: SessionConfig{
			CookieName: getEnv("SESSION_COOKIE_NAME", "vnoj_session"),
			TTL:        getEnvDuration("SESSION_TTL", 30*24*time.Hour),
			Secure:     getEnvBool("SESSION_COOKIE_SECURE", false),
			Domain:     getEnv("SESSION_COOKIE_DOMAIN", ""),
			SameSite:   getEnv("SESSION_COOKIE_SAMESITE", "Lax"),
		},
		Storage: StorageConfig{
			Type:     getEnv("STORAGE_TYPE", "local"),
			BasePath: getEnv("STORAGE_BASE_PATH", "./data"),
			S3Bucket: getEnv("STORAGE_S3_BUCKET", ""),
			S3Region: getEnv("STORAGE_S3_REGION", ""),
		},
		Site: SiteConfig{
			Name:            getEnv("SITE_NAME", "judge-me"),
			URL:             getEnv("SITE_URL", "http://localhost:8080"),
			DefaultLanguage: getEnv("SITE_DEFAULT_LANGUAGE", "en"),
		},
		Judge: JudgeLimitsConfig{
			MinTimeLimit:   getEnvFloat("JUDGE_MIN_TIME_LIMIT", 0.1),
			MaxTimeLimit:   getEnvFloat("JUDGE_MAX_TIME_LIMIT", 10.0),
			MinMemoryLimit: getEnvInt("JUDGE_MIN_MEMORY_LIMIT", 16384),
			MaxMemoryLimit: getEnvInt("JUDGE_MAX_MEMORY_LIMIT", 1048576),
			MinPoints:      getEnvFloat("JUDGE_MIN_POINTS", 0.0),
		},
		SMTP: SMTPConfig{
			Host:     getEnv("SMTP_HOST", ""),
			Port:     getEnvInt("SMTP_PORT", 587),
			Username: getEnv("SMTP_USERNAME", ""),
			Password: getEnv("SMTP_PASSWORD", ""),
		},
		RequireEmailVerified: getEnvBool("REQUIRE_EMAIL_VERIFIED", false),
	}

	cfg.WebAuthn = loadWebAuthnConfig(cfg.Site, cfg.HTTP.CORSOrigins)

	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	return cfg, nil
}

func (c *Config) Validate() error {
	if c.Database.Host == "" {
		return fmt.Errorf("database host is required")
	}
	// Default signing keys or dev credentials in production let anyone mint
	// tokens or access backing services.
	if os.Getenv("APP_ENV") == "production" {
		if c.JWT.Secret == defaultJWTSecret || strings.Contains(strings.ToLower(c.JWT.Secret), "change-me") {
			return fmt.Errorf("JWT_SECRET must be set to a real secret in production")
		}
		if c.Database.Password == "" || c.Database.Password == "postgres" {
			return fmt.Errorf("DB_PASSWORD must not be empty or default in production")
		}
		if strings.Contains(c.RabbitMQ.URI, "guest:guest@") {
			return fmt.Errorf("RABBITMQ_URI must not use default guest credentials in production")
		}
	}
	if len(c.JWT.Secret) < 16 {
		return fmt.Errorf("JWT_SECRET must be at least 16 characters")
	}
	return nil
}

// loadDotEnv reads KEY=value lines from path into the environment without
// overwriting variables that are already set. Enough for local development;
// no quoting rules beyond stripping a single surrounding pair of quotes.
func loadDotEnv(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return // no .env is the normal case in production
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, found := strings.Cut(line, "=")
		if !found {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		if _, exists := os.LookupEnv(key); !exists {
			_ = os.Setenv(key, value)
		}
	}
}

func getEnvBool(key string, defaultValue bool) bool {
	valueStr := os.Getenv(key)
	if valueStr == "" {
		return defaultValue
	}
	value, err := strconv.ParseBool(valueStr)
	if err != nil {
		return defaultValue
	}
	return value
}

func getEnv(key, defaultValue string) string {
	value := os.Getenv(key)
	if value == "" {
		return defaultValue
	}
	return value
}

func getEnvInt(key string, defaultValue int) int {
	valueStr := os.Getenv(key)
	if valueStr == "" {
		return defaultValue
	}
	value, err := strconv.Atoi(valueStr)
	if err != nil {
		return defaultValue
	}
	return value
}

func getEnvDuration(key string, defaultValue time.Duration) time.Duration {
	valueStr := os.Getenv(key)
	if valueStr == "" {
		return defaultValue
	}
	value, err := time.ParseDuration(valueStr)
	if err != nil {
		return defaultValue
	}
	return value
}

func getEnvFloat(key string, defaultValue float64) float64 {
	valueStr := os.Getenv(key)
	if valueStr == "" {
		return defaultValue
	}
	value, err := strconv.ParseFloat(valueStr, 64)
	if err != nil {
		return defaultValue
	}
	return value
}

func loadWebAuthnConfig(site SiteConfig, corsOrigins string) WebAuthnConfig {
	rpID := strings.TrimSpace(os.Getenv("WEBAUTHN_RP_ID"))
	if rpID == "" {
		if u, err := url.Parse(site.URL); err == nil && u.Hostname() != "" {
			rpID = u.Hostname()
		} else {
			rpID = "localhost"
		}
	}

	rpDisplayName := strings.TrimSpace(os.Getenv("WEBAUTHN_RP_DISPLAY_NAME"))
	if rpDisplayName == "" {
		rpDisplayName = site.Name
	}
	if rpDisplayName == "" {
		rpDisplayName = "judge-me"
	}

	var origins []string
	seen := make(map[string]struct{})
	addOrigin := func(raw string) {
		o := strings.TrimRight(strings.TrimSpace(raw), "/")
		if o == "" || o == "*" {
			return
		}
		if _, ok := seen[o]; ok {
			return
		}
		seen[o] = struct{}{}
		origins = append(origins, o)
	}

	if raw := strings.TrimSpace(os.Getenv("WEBAUTHN_RP_ORIGINS")); raw != "" {
		for _, part := range strings.Split(raw, ",") {
			addOrigin(part)
		}
	} else {
		if u, err := url.Parse(site.URL); err == nil && u.Scheme != "" && u.Host != "" {
			addOrigin(u.Scheme + "://" + u.Host)
		}
		for _, part := range strings.Split(corsOrigins, ",") {
			addOrigin(part)
		}
	}

	return WebAuthnConfig{
		RPID:          rpID,
		RPDisplayName: rpDisplayName,
		RPOrigins:     origins,
	}
}
