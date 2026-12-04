package db

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"
)

func TestDBHardening(t *testing.T) {
	t.Parallel()

	t.Run("LockKeyID resists delimiter ambiguity", func(t *testing.T) {
		t.Parallel()
		if LockKeyID("a:b", "c") == LockKeyID("a", "b:c") {
			t.Fatalf("expected distinct LockKeyID for (a:b, c) vs (a, b:c)")
		}
	})

	t.Run("stripSQLComments handles dollar-quoted, nested block comments, double-quoted idents, and E-strings", func(t *testing.T) {
		t.Parallel()
		// Dollar-quoted literal containing -- does not hide trailing DROP TABLE
		badDollar := fstest.MapFS{
			"00001_bad.sql": &fstest.MapFile{Data: []byte(`
-- +goose Up
SELECT $$safe -- still literal$$;
DROP TABLE victim;
-- +goose Down
`)},
		}
		if err := ValidateMigrations(badDollar, "."); err == nil {
			t.Fatalf("expected ValidateMigrations to reject DROP TABLE after dollar-quoted literal")
		}

		// Nested block comment must close at outer */, not inner */
		nestedBlock := fstest.MapFS{
			"00001_nested.sql": &fstest.MapFile{Data: []byte(`
-- +goose Up
/* outer /* inner */ DROP TABLE still_commented; */
SELECT 1;
-- +goose Down
`)},
		}
		if err := ValidateMigrations(nestedBlock, "."); err != nil {
			t.Fatalf("expected nested block comment to be ignored, got %v", err)
		}

		// Double-quoted identifier containing /* must not open a comment that hides DROP TABLE
		dqIdent := fstest.MapFS{
			"00001_dq.sql": &fstest.MapFile{Data: []byte(`
-- +goose Up
SELECT "col/*not_comment" FROM t;
DROP TABLE victim;
-- +goose Down
`)},
		}
		if err := ValidateMigrations(dqIdent, "."); err == nil {
			t.Fatalf("expected DROP TABLE after double-quoted identifier to be rejected")
		}

		// E'...' escaped single quote must not hide trailing DROP TABLE
		escLit := fstest.MapFS{
			"00001_esc.sql": &fstest.MapFile{Data: []byte(`
-- +goose Up
SELECT E'it\'s fine';
DROP TABLE victim;
-- +goose Down
`)},
		}
		if err := ValidateMigrations(escLit, "."); err == nil {
			t.Fatalf("expected DROP TABLE after E-string to be rejected")
		}
		// Identifier containing $ (e.g. a$b$) must not start a fake dollar-quote hiding DROP TABLE
		identDollar := fstest.MapFS{
			"00001_id.sql": &fstest.MapFile{Data: []byte(`
-- +goose Up
SELECT a$b$ FROM t;
DROP TABLE victim;
-- +goose Down
`)},
		}
		if err := ValidateMigrations(identDollar, "."); err == nil {
			t.Fatalf("expected DROP TABLE after identifier a$b$ to be rejected")
		}
	})

	t.Run("MigrateUp and MigrateVersion reject nil pool cleanly", func(t *testing.T) {
		t.Parallel()
		if _, err := MigrateUp(context.Background(), nil, fstest.MapFS{}, "."); err == nil {
			t.Fatalf("expected error for nil pool in MigrateUp")
		}
		if _, err := MigrateVersion(context.Background(), nil, fstest.MapFS{}, "."); err == nil {
			t.Fatalf("expected error for nil pool in MigrateVersion")
		}
	})

	t.Run("Open redacts password on ParseConfig failure", func(t *testing.T) {
		t.Parallel()
		_, err := Open(context.Background(), Config{
			DSN: "postgres://admin:supersecretpw@127.0.0.1:notaport/synapse",
		})
		if err == nil {
			t.Fatalf("expected error on invalid port in DSN")
		}
		if strings.Contains(err.Error(), "supersecretpw") {
			t.Fatalf("password leaked in Open error: %v", err)
		}
	})
}
