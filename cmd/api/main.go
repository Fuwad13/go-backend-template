package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"

	"github.com/Fuwad13/go-backend-template/internal/auth"
	"github.com/Fuwad13/go-backend-template/internal/config"
	"github.com/Fuwad13/go-backend-template/internal/db/cache"
	"github.com/Fuwad13/go-backend-template/internal/db/postgresql"
	"github.com/Fuwad13/go-backend-template/internal/db/postgresql/migrations"
	"github.com/Fuwad13/go-backend-template/internal/jsonx"
	"github.com/Fuwad13/go-backend-template/internal/ratelimiter"
	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" database/sql driver for goose
	"github.com/joho/godotenv"
	"github.com/pressly/goose/v3"
	"go.uber.org/zap"
)

//	@title			Go Backend Template API
//	@description	REST API built from the Go backend template (chi, sqlc, Goose, PostgreSQL, Redis).

//	@license.name	MIT
//	@license.url	https://opensource.org/licenses/MIT

//	@BasePath	/v1

// @securityDefinitions.apikey	BearerAuth
// @in							header
// @name						Authorization
// @description				Type "Bearer" followed by a space and JWT token.
func main() {
	ctx := context.Background()

	envErr := godotenv.Load()

	logger := newLogger(config.GetString("ENV", "dev"))
	defer func() { _ = logger.Sync() }()

	if envErr != nil {
		logger.Warnw("no .env file loaded, using the process environment", "error", envErr)
	}

	cfg, err := config.Load()
	if err != nil {
		logger.Fatalw("invalid configuration", "error", err)
	}

	if len(os.Args) > 1 && os.Args[1] == "migrate" {
		if err := runMigrateCommand(ctx, cfg.DB.DSN, os.Args[2:]); err != nil {
			logger.Fatalw("migration failed", "error", err)
		}
		return
	}

	pool, err := postgresql.NewPool(ctx, cfg.DB)
	if err != nil {
		logger.Fatalw("unable to connect to database", "error", err)
	}
	defer pool.Close()
	logger.Infow("connected to database")

	if cfg.DB.MigrateOnStart {
		if err := runMigrations(ctx, cfg.DB.DSN, "up"); err != nil {
			pool.Close()
			logger.Fatalw("migrations failed", "error", err)
		}
		logger.Infow("migrations applied")
	}

	var cacheClient cache.CacheClient = &cache.NoOpCacheClient{}
	if cfg.Redis.Enabled {
		redisClient, err := cache.NewRedisClient(cfg.Redis.DSN)
		if err != nil {
			logger.Warnw("unable to connect to redis, continuing without cache", "error", err)
		} else {
			cacheClient = redisClient
			logger.Infow("connected to redis")
		}
	}
	defer func() { _ = cacheClient.Close() }()

	jwtAuth := auth.NewJWTAuthenticator(cfg.JWT.Secret, cfg.JWT.Audience, cfg.JWT.Issuer, cfg.JWT.Expiry)

	var rateLimiter ratelimiter.RateLimiter
	if cfg.RateLimiter.Enabled {
		rateLimiter = ratelimiter.NewFixedWindowRateLimiter(cfg.RateLimiter.RequestPerTimeFrame, cfg.RateLimiter.TimeFrame)
	}

	app := newApplication(cfg, logger, pool, cacheClient, jsonx.NewValidator(), jwtAuth, rateLimiter)
	app.mount()

	if err := app.run(); err != nil {
		logger.Errorw("server error", "error", err)
		pool.Close()
		_ = logger.Sync()
		os.Exit(1)
	}
}

func newLogger(env string) *zap.SugaredLogger {
	if env == "dev" {
		return zap.Must(zap.NewDevelopment()).Sugar()
	}
	return zap.Must(zap.NewProduction()).Sugar()
}

const migrateUsage = "usage: api migrate up|down|status|version"

// runMigrateCommand handles `api migrate <command>` using the migrations
// embedded in the binary.
func runMigrateCommand(ctx context.Context, dsn string, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("missing migrate command; %s", migrateUsage)
	}
	switch args[0] {
	case "up", "down", "status", "version":
	default:
		return fmt.Errorf("unknown migrate command %q; %s", args[0], migrateUsage)
	}
	return runMigrations(ctx, dsn, args[0], args[1:]...)
}

func runMigrations(ctx context.Context, dsn, command string, args ...string) error {
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer db.Close()

	goose.SetBaseFS(migrations.FS)
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}
	return goose.RunContext(ctx, command, db, ".", args...)
}
