package db

import (
	"context"
	"fmt"
	"io/fs"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

// MigrationResult summarizes a single applied or reverted goose migration.
type MigrationResult struct {
	Version  int64
	Source   string
	Duration time.Duration
}

var (
	dropTableRe = regexp.MustCompile(`(?i)\bDROP\s+TABLE\b`)
	gooseUpRe   = regexp.MustCompile(`(?i)^\s*--\s*\+goose\s+up\b`)
	gooseDownRe = regexp.MustCompile(`(?i)^\s*--\s*\+goose\s+down\b`)
)

func subMigrationsFS(migrationsFS fs.FS, dir string) (fs.FS, error) {
	if migrationsFS == nil {
		return nil, fmt.Errorf("migrations fs must not be nil")
	}
	cleanDir := strings.TrimSpace(dir)
	if cleanDir == "" || cleanDir == "." {
		return migrationsFS, nil
	}
	sub, err := fs.Sub(migrationsFS, cleanDir)
	if err != nil {
		return nil, fmt.Errorf("sub migrations fs %q: %w", cleanDir, err)
	}
	return sub, nil
}

// ValidateMigrations statically scans every .sql migration file and rejects any
// DROP TABLE statement inside the -- +goose Up section (ignoring comments and -- +goose Down).
func ValidateMigrations(migrationsFS fs.FS, dir string) error {
	subFS, err := subMigrationsFS(migrationsFS, dir)
	if err != nil {
		return err
	}
	entries, err := fs.ReadDir(subFS, ".")
	if err != nil {
		return fmt.Errorf("read migrations dir: %w", err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".sql") {
			continue
		}
		data, err := fs.ReadFile(subFS, e.Name())
		if err != nil {
			return fmt.Errorf("read migration %s: %w", e.Name(), err)
		}
		upSQL := extractGooseUpSQL(string(data))
		if dropTableRe.MatchString(upSQL) {
			return fmt.Errorf("forbidden DROP TABLE in migration %s (+goose Up)", e.Name())
		}
	}
	return nil
}

// extractGooseUpSQL returns only the executable SQL between -- +goose Up and -- +goose Down
// with both block (/* ... */) and line (-- ...) comments stripped in a single lexical pass.
func extractGooseUpSQL(content string) string {
	lines := strings.Split(content, "\n")
	var upLines []string
	inUp := false
	for _, line := range lines {
		if gooseUpRe.MatchString(line) {
			inUp = true
			continue
		}
		if gooseDownRe.MatchString(line) {
			inUp = false
			continue
		}
		if inUp {
			upLines = append(upLines, line)
		}
	}
	return stripSQLComments(strings.Join(upLines, "\n"))
}

func stripSQLComments(sql string) string {
	var out strings.Builder
	out.Grow(len(sql))
	for i := 0; i < len(sql); {
		// Handle PostgreSQL escape string literals E'...' / e'...' where \' escapes a quote.
		if (sql[i] == 'E' || sql[i] == 'e') && i+1 < len(sql) && sql[i+1] == '\'' &&
			(i == 0 || !isSQLIdentChar(sql[i-1])) {
			out.WriteString("''")
			i += 2
			for i < len(sql) {
				if sql[i] == '\\' && i+1 < len(sql) {
					i += 2
					continue
				}
				if sql[i] == '\'' {
					i++
					if i < len(sql) && sql[i] == '\'' {
						i++
						continue
					}
					break
				}
				i++
			}
			continue
		}
		// Replace single-quoted string literal contents with '' so 'application/*'
		// or '--' inside literals cannot open fake comments or trigger false positives.
		if sql[i] == '\'' {
			out.WriteString("''")
			i++
			for i < len(sql) {
				if sql[i] == '\'' {
					i++
					if i < len(sql) && sql[i] == '\'' {
						i++
						continue
					}
					break
				}
				i++
			}
			continue
		}
		// Preserve double-quoted identifiers verbatim so "--" or "/*" inside identifiers
		// cannot start fake comments.
		if sql[i] == '"' {
			out.WriteByte('"')
			i++
			for i < len(sql) {
				out.WriteByte(sql[i])
				if sql[i] == '"' {
					i++
					if i < len(sql) && sql[i] == '"' {
						out.WriteByte('"')
						i++
						continue
					}
					break
				}
				i++
			}
			continue
		}
		// Handle PostgreSQL dollar-quoted string literals $tag$...$tag$ (including $$...$$)
		// only at token boundaries so identifiers like a$b$ cannot open a fake dollar quote.
		if sql[i] == '$' && (i == 0 || !isSQLIdentChar(sql[i-1])) {
			if tag, ok := matchDollarQuoteTag(sql[i:]); ok {
				out.WriteString("''")
				i += len(tag)
				if end := strings.Index(sql[i:], tag); end >= 0 {
					i += end + len(tag)
				} else {
					i = len(sql)
				}
				continue
			}
		}
		if sql[i] == '-' && i+1 < len(sql) && sql[i+1] == '-' {
			i += 2
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
			continue
		}
		// PostgreSQL supports nested /* /* ... */ */ block comments.
		if sql[i] == '/' && i+1 < len(sql) && sql[i+1] == '*' {
			depth := 1
			i += 2
			for i < len(sql) && depth > 0 {
				if sql[i] == '/' && i+1 < len(sql) && sql[i+1] == '*' {
					depth++
					i += 2
					continue
				}
				if sql[i] == '*' && i+1 < len(sql) && sql[i+1] == '/' {
					depth--
					i += 2
					continue
				}
				i++
			}
			out.WriteByte(' ')
			continue
		}
		out.WriteByte(sql[i])
		i++
	}
	return out.String()
}

func isSQLIdentChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '$'
}

func matchDollarQuoteTag(s string) (string, bool) {
	if len(s) < 2 || s[0] != '$' {
		return "", false
	}
	if s[1] == '$' {
		return "$$", true
	}
	// Tag must start with ASCII letter or underscore, followed by letters/digits/underscore.
	first := s[1]
	if !((first >= 'a' && first <= 'z') || (first >= 'A' && first <= 'Z') || first == '_') {
		return "", false
	}
	for j := 2; j < len(s); j++ {
		c := s[j]
		if c == '$' {
			return s[:j+1], true
		}
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_') {
			return "", false
		}
	}
	return "", false
}

func checkMigratePool(pool *pgxpool.Pool) error {
	if pool == nil {
		return fmt.Errorf("db migrate: pool must not be nil")
	}
	if cfg := pool.Config(); cfg != nil && cfg.MaxConns < 2 {
		return fmt.Errorf("db migrate requires pool MaxConns >= 2 (got %d) to avoid advisory-lock self-deadlock", cfg.MaxConns)
	}
	return nil
}

// MigrateUp validates all forward migrations, acquires a blocking PostgreSQL advisory
// lock to serialize concurrent cold starts, and applies all pending goose migrations.
func MigrateUp(ctx context.Context, pool *pgxpool.Pool, migrationsFS fs.FS, dir string) ([]MigrationResult, error) {
	if err := checkMigratePool(pool); err != nil {
		return nil, err
	}
	if err := ValidateMigrations(migrationsFS, dir); err != nil {
		return nil, err
	}
	subFS, err := subMigrationsFS(migrationsFS, dir)
	if err != nil {
		return nil, err
	}

	locker := NewAdvisoryLocker(pool)
	var out []MigrationResult
	err = locker.withLockBlocking(ctx, "synapse", "goose_migrate", func(lockCtx context.Context) error {
		sqlDB := stdlib.OpenDBFromPool(pool)
		defer func() { _ = sqlDB.Close() }()

		provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, subFS)
		if err != nil {
			return fmt.Errorf("init goose provider: %w", err)
		}
		res, err := provider.Up(lockCtx)
		if err != nil {
			return fmt.Errorf("goose up: %w", err)
		}
		for _, r := range res {
			if r == nil || r.Source == nil {
				continue
			}
			out = append(out, MigrationResult{
				Version:  r.Source.Version,
				Source:   r.Source.Path,
				Duration: r.Duration,
			})
		}
		return nil
	})
	return out, err
}

// MigrateDownOne rolls back the most recently applied migration under the migration advisory lock.
func MigrateDownOne(ctx context.Context, pool *pgxpool.Pool, migrationsFS fs.FS, dir string) (*MigrationResult, error) {
	if err := checkMigratePool(pool); err != nil {
		return nil, err
	}
	subFS, err := subMigrationsFS(migrationsFS, dir)
	if err != nil {
		return nil, err
	}

	locker := NewAdvisoryLocker(pool)
	var result *MigrationResult
	err = locker.withLockBlocking(ctx, "synapse", "goose_migrate", func(lockCtx context.Context) error {
		sqlDB := stdlib.OpenDBFromPool(pool)
		defer func() { _ = sqlDB.Close() }()

		provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, subFS)
		if err != nil {
			return fmt.Errorf("init goose provider: %w", err)
		}
		r, err := provider.Down(lockCtx)
		if err != nil {
			return fmt.Errorf("goose down: %w", err)
		}
		if r != nil && r.Source != nil {
			result = &MigrationResult{
				Version:  r.Source.Version,
				Source:   r.Source.Path,
				Duration: r.Duration,
			}
		}
		return nil
	})
	return result, err
}

// MigrateVersion returns the highest migration version currently recorded in goose_db_version.
func MigrateVersion(ctx context.Context, pool *pgxpool.Pool, migrationsFS fs.FS, dir string) (int64, error) {
	if pool == nil {
		return 0, fmt.Errorf("db migrate: pool must not be nil")
	}
	subFS, err := subMigrationsFS(migrationsFS, dir)
	if err != nil {
		return 0, err
	}
	sqlDB := stdlib.OpenDBFromPool(pool)
	defer func() { _ = sqlDB.Close() }()

	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, subFS)
	if err != nil {
		return 0, fmt.Errorf("init goose provider: %w", err)
	}
	v, err := provider.GetDBVersion(ctx)
	if err != nil {
		return 0, fmt.Errorf("goose get db version: %w", err)
	}
	return v, nil
}
