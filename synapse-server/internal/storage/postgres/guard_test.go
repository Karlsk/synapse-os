package postgres

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/store"
	"github.com/Karlsk/synapse-os/internal/core/tenant"
)

// globalTables lists the ONLY tables exempt from mandatory company_id partitioning.
var globalTables = map[string]bool{
	"company":      true,
	"user_session": true,
}

// globalStoreReceivers lists the ONLY Store receivers exempt from mandatory tenant.Require(ctx).
var globalStoreReceivers = map[string]bool{
	"companyStore": true,
	"sessionStore": true,
}

// forbiddenDeprecatedColumns locks V1 schema purification so removed legacy columns
// can never creep back into migrations.
var forbiddenDeprecatedColumns = map[string][]string{
	"agent":            {"character_key", "tier"},
	"task":             {"tier"},
	"automation":       {"tier"},
	"superagent_state": {"tracked_json"},
	"event_source":     {"secret_cipher", "vip_names", "urgent_keywords", "status", "last_error", "secretary_agent_id"},
}

var (
	guardGooseUpRe   = regexp.MustCompile(`(?i)^\s*--\s*\+goose\s+up\b`)
	guardGooseDownRe = regexp.MustCompile(`(?i)^\s*--\s*\+goose\s+down\b`)
	guardDropTableRe = regexp.MustCompile(`(?i)\bDROP\s+TABLE\b`)
	guardFKRe        = regexp.MustCompile(`(?i)\b(FOREIGN\s+KEY|REFERENCES)\b`)
	guardPGEnumRe    = regexp.MustCompile(`(?i)\bCREATE\s+TYPE\b[^;]*\bAS\s+ENUM\b`)
	guardPGProcRe    = regexp.MustCompile(`(?i)\bCREATE\s+(?:OR\s+REPLACE\s+)?(?:FUNCTION|PROCEDURE|TRIGGER)\b`)
	guardArrayColRe  = regexp.MustCompile(`(?i)\b(?:(?:TEXT|VARCHAR(?:\s*\(\d+\))?|INTEGER|INT|BIGINT|SMALLINT|BOOLEAN|UUID|JSONB|NUMERIC(?:\s*\(\d+\s*,\s*\d+\))?|TIMESTAMPTZ|BYTEA)\s*\[\s*\]|\w+\s+ARRAY\b)`)
	guardGlobalSQLRe = regexp.MustCompile(`(?i)\b(?:FROM|INTO|UPDATE)\s+(?:ONLY\s+)?(?:company|user_session)\b`)
	guardCreateTblRe = regexp.MustCompile(`(?i)CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?([a-z0-9_]+)\s*\(`)
	guardCreateIdxRe = regexp.MustCompile(`(?i)CREATE\s+(?:UNIQUE\s+)?INDEX\s+(?:IF\s+NOT\s+EXISTS\s+)?([a-z0-9_]+)\s+ON\s+([a-z0-9_]+)\s*\(([^)]+)\)`)
	guardPKRe        = regexp.MustCompile(`(?i)PRIMARY\s+KEY\s*\(([^)]+)\)`)
	guardUniqueRe    = regexp.MustCompile(`(?i)CONSTRAINT\s+([a-z0-9_]+)\s+UNIQUE\s*\(([^)]+)\)`)
	guardAnyUniqueRe = regexp.MustCompile(`(?i)\bUNIQUE\b`)
	guardSQLVerbRe   = regexp.MustCompile(`(?is)\b(SELECT\s+.+?\bFROM\b|INSERT\s+INTO\b|UPDATE\s+(?:ONLY\s+)?[a-z0-9_."]+(?:\s+(?:AS\s+)?[a-z0-9_]+)?\s+SET\b|DELETE\s+FROM\b|MERGE\s+INTO\b)`)
	guardSpaceRe     = regexp.MustCompile(`\s+`)
)

func TestMigrationTenantScopeGuard(t *testing.T) {
	t.Parallel()

	entries, err := fs.ReadDir(MigrationsFS, "migrations")
	if err != nil {
		t.Fatalf("read embedded migrations: %v", err)
	}

	seenTables := make(map[string]string)
	tenantTables := 0
	globalCount := 0

	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".sql") {
			continue
		}
		raw, err := fs.ReadFile(MigrationsFS, "migrations/"+e.Name())
		if err != nil {
			t.Fatalf("read migration %s: %v", e.Name(), err)
		}
		upSQL := extractUpSQLStripped(string(raw))
		if strings.TrimSpace(upSQL) == "" {
			t.Errorf("%s: empty -- +goose Up section", e.Name())
			continue
		}

		// Rule 1: -- +goose Up MUST NEVER contain DROP TABLE.
		if guardDropTableRe.MatchString(upSQL) {
			t.Errorf("%s: forbidden DROP TABLE inside -- +goose Up", e.Name())
		}
		// Rule 2: Zero physical foreign keys and zero non-portable PG features (ENUM/proc/trigger).
		if guardFKRe.MatchString(upSQL) {
			t.Errorf("%s: forbidden physical foreign key (FOREIGN KEY / REFERENCES) inside -- +goose Up", e.Name())
		}
		if guardPGEnumRe.MatchString(upSQL) {
			t.Errorf("%s: forbidden PostgreSQL ENUM type (CREATE TYPE ... AS ENUM) inside -- +goose Up", e.Name())
		}
		if guardPGProcRe.MatchString(upSQL) {
			t.Errorf("%s: forbidden stored procedure/function/trigger inside -- +goose Up", e.Name())
		}

		// Rule 3: Inspect every CREATE TABLE (...) block.
		for _, tbl := range extractCreateTables(upSQL) {
			if prev, dup := seenTables[tbl.name]; dup {
				t.Errorf("%s: duplicate table %q (already declared in %s)", e.Name(), tbl.name, prev)
			}
			seenTables[tbl.name] = e.Name()

			if guardArrayColRe.MatchString(tbl.body) {
				t.Errorf("%s: table %q contains forbidden PostgreSQL array column type", e.Name(), tbl.name)
			}

			if globalTables[tbl.name] {
				globalCount++
				continue
			}
			tenantTables++

			normBody := strings.ToLower(guardSpaceRe.ReplaceAllString(tbl.body, " "))
			if !strings.Contains(normBody, "company_id varchar(64) not null") {
				t.Errorf("%s: tenant table %q missing 'company_id VARCHAR(64) NOT NULL'", e.Name(), tbl.name)
			}
			for _, badCol := range forbiddenDeprecatedColumns[tbl.name] {
				if regexp.MustCompile(`\b` + badCol + `\b`).MatchString(normBody) {
					t.Errorf("%s: table %q contains forbidden V1-purged legacy column %q", e.Name(), tbl.name, badCol)
				}
			}

			pkMatch := guardPKRe.FindStringSubmatch(tbl.body)
			if len(pkMatch) < 2 {
				t.Errorf("%s: tenant table %q missing composite PRIMARY KEY (company_id, ...)", e.Name(), tbl.name)
			} else if firstCol(pkMatch[1]) != "company_id" {
				t.Errorf("%s: tenant table %q PRIMARY KEY (%s) MUST start with company_id", e.Name(), tbl.name, strings.TrimSpace(pkMatch[1]))
			}

			namedUniques := guardUniqueRe.FindAllStringSubmatch(tbl.body, -1)
			allUniques := guardAnyUniqueRe.FindAllStringIndex(tbl.body, -1)
			if len(allUniques) != len(namedUniques) {
				t.Errorf("%s: tenant table %q contains inline or unnamed UNIQUE constraint (must use named CONSTRAINT uq_%s_... UNIQUE (company_id, ...))",
					e.Name(), tbl.name, tbl.name)
			}
			for _, uq := range namedUniques {
				cname, cols := strings.ToLower(uq[1]), uq[2]
				wantPrefix := "uq_" + tbl.name + "_"
				if !strings.HasPrefix(cname, wantPrefix) {
					t.Errorf("%s: table %q UNIQUE constraint %q must start with %q", e.Name(), tbl.name, cname, wantPrefix)
				}
				if firstCol(cols) != "company_id" {
					t.Errorf("%s: tenant table %q UNIQUE constraint %q (%s) MUST start with company_id", e.Name(), tbl.name, cname, cols)
				}
			}
		}

		// Rule 4: Inspect every CREATE [UNIQUE] INDEX statement.
		for _, idx := range guardCreateIdxRe.FindAllStringSubmatch(upSQL, -1) {
			idxName := strings.ToLower(idx[1])
			tblName := strings.ToLower(idx[2])
			cols := idx[3]
			if !strings.HasPrefix(idxName, "idx_"+tblName+"_") && !strings.HasPrefix(idxName, "uq_"+tblName+"_") {
				t.Errorf("%s: index %q on table %q must start with idx_%s_ or uq_%s_", e.Name(), idxName, tblName, tblName, tblName)
			}
			if !globalTables[tblName] && firstCol(cols) != "company_id" {
				t.Errorf("%s: index %q on tenant table %q (%s) MUST start with company_id", e.Name(), idxName, tblName, cols)
			}
		}
	}

	// Terminal SA-10 conservation lock: exact 47 tables (2 global + 45 tenant).
	if len(seenTables) != 47 {
		t.Fatalf("expected exact 47 migrated tables, found %d", len(seenTables))
	}
	if globalCount != 2 || tenantTables != 45 {
		t.Fatalf("expected exact 2 global + 45 tenant tables, got global=%d tenant=%d", globalCount, tenantTables)
	}
}

func TestStoreMethodTenantGuard(t *testing.T) {
	t.Parallel()

	matches, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("glob *.go: %v", err)
	}

	fset := token.NewFileSet()
	checkedTenantMethods := 0
	seenGlobalStores := make(map[string]bool)
	seenTenantStores := make(map[string]bool)

	for _, file := range matches {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		src, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		fileAST, err := parser.ParseFile(fset, file, src, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", file, err)
		}

		for _, decl := range fileAST.Decls {
			// Also inspect package-level const/var SQL strings in ALL files (exempting only
			// queries targeting global tables company / user_session).
			if gd, ok := decl.(*ast.GenDecl); ok && (gd.Tok == token.CONST || gd.Tok == token.VAR) {
				ast.Inspect(gd, func(n ast.Node) bool {
					if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
						val, err := strconv.Unquote(lit.Value)
						if err == nil {
							cleanSQL := stripCommentsForGuard(val)
							if guardSQLVerbRe.MatchString(cleanSQL) &&
								!guardGlobalSQLRe.MatchString(cleanSQL) &&
								!strings.Contains(strings.ToLower(cleanSQL), "company_id") {
								t.Errorf("%s: package-level SQL literal without company_id predicate: %q", file, strings.TrimSpace(val))
							}
						}
					}
					return true
				})
				continue
			}

			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			recvName := ""
			if fn.Recv != nil && len(fn.Recv.List) > 0 {
				recvName = receiverTypeName(fn.Recv.List[0].Type)
			}
			isStoreMethod := strings.HasSuffix(recvName, "Store") && recvName != "baseStore"
			if isStoreMethod {
				if globalStoreReceivers[recvName] {
					seenGlobalStores[recvName] = true
					continue
				}
				seenTenantStores[recvName] = true
			}

			hasCompanyCall := false
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch node := n.(type) {
				case *ast.CallExpr:
					if sel, ok := node.Fun.(*ast.SelectorExpr); ok {
						if sel.Sel.Name == "company" || sel.Sel.Name == "Require" {
							hasCompanyCall = true
						}
					}
				case *ast.BasicLit:
					if node.Kind == token.STRING {
						val, err := strconv.Unquote(node.Value)
						if err == nil {
							cleanSQL := stripCommentsForGuard(val)
							if guardSQLVerbRe.MatchString(cleanSQL) && !strings.Contains(strings.ToLower(cleanSQL), "company_id") {
								t.Errorf("%s: (%s).%s executes SQL without company_id predicate: %q",
									file, recvName, fn.Name.Name, strings.TrimSpace(val))
							}
						}
					}
				}
				return true
			})

			if isStoreMethod && fn.Name.IsExported() {
				checkedTenantMethods++
				if !hasCompanyCall {
					t.Errorf("%s: tenant store method (%s).%s MUST call s.company(ctx) or tenant.Require(ctx)",
						file, recvName, fn.Name.Name)
				}
			}
		}
	}

	// Terminal SA-10 conservation lock: exact 38 stores (2 global + 36 tenant).
	if len(seenGlobalStores) != 2 || len(seenTenantStores) != 36 {
		t.Fatalf("expected exact 2 global + 36 tenant stores (38 total), got global=%d tenant=%d",
			len(seenGlobalStores), len(seenTenantStores))
	}
	if checkedTenantMethods == 0 {
		t.Fatalf("expected exported tenant store methods in store_*.go, checked 0")
	}
}

func TestStoresStructReflectionGuard(t *testing.T) {
	t.Parallel()

	stType := reflect.TypeOf(Stores{})
	if stType.NumField() != 39 {
		t.Fatalf("Stores has %d fields, want exact 39 (Tx + 38 stores)", stType.NumField())
	}
	txType := reflect.TypeOf((*store.TxManager)(nil)).Elem()
	storeInterfaces := 0
	for i := range stType.NumField() {
		f := stType.Field(i)
		if !f.IsExported() {
			t.Errorf("Stores.%s must be exported", f.Name)
		}
		if f.Type.Kind() != reflect.Interface {
			t.Errorf("Stores.%s has kind %s, want interface", f.Name, f.Type.Kind())
		}
		if f.Name == "Tx" {
			if f.Type != txType {
				t.Errorf("Stores.Tx type = %v, want store.TxManager", f.Type)
			}
			continue
		}
		storeInterfaces++
	}
	if storeInterfaces != 38 {
		t.Fatalf("Stores declares %d store interface fields, want exact 38", storeInterfaces)
	}
}

// assertTenantFailClosed verifies a tenant store operation rejects a bare context
// without tenant identity using tenant.ErrMissingTenant.
func assertTenantFailClosed(t testing.TB, name string, fn func(ctx context.Context) error) {
	t.Helper()
	if err := fn(context.Background()); !errors.Is(err, tenant.ErrMissingTenant) {
		t.Fatalf("%s without tenant context returned %v, want tenant.ErrMissingTenant", name, err)
	}
}

func companyCtx(t testing.TB, companyID string) context.Context {
	t.Helper()
	ctx, err := tenant.WithCompany(context.Background(), companyID)
	if err != nil {
		t.Fatalf("tenant.WithCompany(%q): %v", companyID, err)
	}
	return ctx
}

func TestHelpersFormattingAndDefaults(t *testing.T) {
	t.Parallel()

	if joinCSV(nil) != "" || joinCSV([]string{"USER", "ADMIN"}) != "USER,ADMIN" {
		t.Fatalf("joinCSV mismatch")
	}
	if len(splitCSV("")) != 0 || len(splitCSV(" USER , , ADMIN ")) != 2 {
		t.Fatalf("splitCSV mismatch")
	}
	if joinLines(nil) != "" || joinLines([]string{"a", "b"}) != "a\nb" {
		t.Fatalf("joinLines mismatch")
	}
	if len(splitLines("")) != 0 || len(splitLines("a\n\nb")) != 2 {
		t.Fatalf("splitLines mismatch")
	}
	if nullableJSONB(nil) != nil || nullableJSONB([]byte{}) != nil || len(nullableJSONB([]byte("[]"))) != 2 {
		t.Fatalf("nullableJSONB mismatch")
	}
	if utcPtr(nil) != nil {
		t.Fatalf("utcPtr(nil) should be nil")
	}
	if !utcExact(time.Time{}).IsZero() {
		t.Fatalf("utcExact(zero) must preserve zero time")
	}
	// Guard regression: multiline SELECT, aliased UPDATE, MERGE, and SQL comments MUST be caught accurately.
	multilineSQL := "\n\t\tSELECT id, name\n\t\t  FROM app_user\n\t\t WHERE id = $1"
	if !guardSQLVerbRe.MatchString(multilineSQL) {
		t.Fatalf("guardSQLVerbRe failed to match multiline SELECT statement")
	}
	if !guardSQLVerbRe.MatchString("UPDATE task t SET status = $1 WHERE id = $2") {
		t.Fatalf("guardSQLVerbRe failed to match aliased UPDATE statement")
	}
	if !guardSQLVerbRe.MatchString("MERGE INTO task USING src ON task.id = src.id WHEN MATCHED THEN UPDATE SET status = src.status") {
		t.Fatalf("guardSQLVerbRe failed to match MERGE INTO statement")
	}
	commentSpoof := stripCommentsForGuard("SELECT id FROM task WHERE id = $1 -- company_id")
	if strings.Contains(strings.ToLower(commentSpoof), "company_id") {
		t.Fatalf("comment spoof bypassed stripCommentsForGuard: %q", commentSpoof)
	}
	if clampLimit(0, 50, 1000) != 50 || clampLimit(-5, 50, 1000) != 50 || clampLimit(99999, 50, 1000) != 1000 || clampLimit(25, 50, 1000) != 25 {
		t.Fatalf("clampLimit unexpected behavior")
	}
}

type parsedTable struct {
	name string
	body string
}

func extractCreateTables(sql string) []parsedTable {
	var out []parsedTable
	locs := guardCreateTblRe.FindAllStringSubmatchIndex(sql, -1)
	for _, loc := range locs {
		name := strings.ToLower(sql[loc[2]:loc[3]])
		openIdx := loc[1] - 1 // position of '('
		depth := 0
		endIdx := -1
		for i := openIdx; i < len(sql); i++ {
			switch sql[i] {
			case '(':
				depth++
			case ')':
				depth--
				if depth == 0 {
					endIdx = i
				}
			}
			if endIdx >= 0 {
				break
			}
		}
		if endIdx > openIdx {
			out = append(out, parsedTable{name: name, body: sql[openIdx+1 : endIdx]})
		}
	}
	return out
}

func extractUpSQLStripped(content string) string {
	lines := strings.Split(content, "\n")
	var up []string
	inUp := false
	for _, line := range lines {
		if guardGooseUpRe.MatchString(line) {
			inUp = true
			continue
		}
		if guardGooseDownRe.MatchString(line) {
			inUp = false
			continue
		}
		if inUp {
			up = append(up, line)
		}
	}
	return stripCommentsForGuard(strings.Join(up, "\n"))
}

func stripCommentsForGuard(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		// PostgreSQL escape string literals E'...' / e'...'
		if (s[i] == 'E' || s[i] == 'e') && i+1 < len(s) && s[i+1] == '\'' &&
			(i == 0 || !isGuardSQLIdentChar(s[i-1])) {
			b.WriteString("''")
			i += 2
			for i < len(s) {
				if s[i] == '\\' && i+1 < len(s) {
					i += 2
					continue
				}
				if s[i] == '\'' {
					i++
					if i < len(s) && s[i] == '\'' {
						i++
						continue
					}
					break
				}
				i++
			}
			continue
		}
		if s[i] == '\'' {
			b.WriteString("''")
			i++
			for i < len(s) {
				if s[i] == '\'' {
					i++
					if i < len(s) && s[i] == '\'' {
						i++
						continue
					}
					break
				}
				i++
			}
			continue
		}
		// Preserve double-quoted identifiers verbatim.
		if s[i] == '"' {
			b.WriteByte('"')
			i++
			for i < len(s) {
				b.WriteByte(s[i])
				if s[i] == '"' {
					i++
					if i < len(s) && s[i] == '"' {
						b.WriteByte('"')
						i++
						continue
					}
					break
				}
				i++
			}
			continue
		}
		// PostgreSQL dollar-quoted literals $tag$...$tag$ at token boundaries.
		if s[i] == '$' && (i == 0 || !isGuardSQLIdentChar(s[i-1])) {
			if tag, ok := matchGuardDollarTag(s[i:]); ok {
				b.WriteString("''")
				i += len(tag)
				if end := strings.Index(s[i:], tag); end >= 0 {
					i += end + len(tag)
				} else {
					i = len(s)
				}
				continue
			}
		}
		if s[i] == '-' && i+1 < len(s) && s[i+1] == '-' {
			i += 2
			for i < len(s) && s[i] != '\n' {
				i++
			}
			continue
		}
		// Nested /* /* ... */ */ block comments.
		if s[i] == '/' && i+1 < len(s) && s[i+1] == '*' {
			depth := 1
			i += 2
			for i < len(s) && depth > 0 {
				if s[i] == '/' && i+1 < len(s) && s[i+1] == '*' {
					depth++
					i += 2
					continue
				}
				if s[i] == '*' && i+1 < len(s) && s[i+1] == '/' {
					depth--
					i += 2
					continue
				}
				i++
			}
			b.WriteByte(' ')
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func isGuardSQLIdentChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '$'
}

func matchGuardDollarTag(s string) (string, bool) {
	if len(s) < 2 || s[0] != '$' {
		return "", false
	}
	if s[1] == '$' {
		return "$$", true
	}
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

func firstCol(colList string) string {
	parts := strings.Split(colList, ",")
	if len(parts) == 0 {
		return ""
	}
	fields := strings.Fields(strings.TrimSpace(parts[0]))
	if len(fields) == 0 {
		return ""
	}
	return strings.ToLower(strings.Trim(fields[0], `"`))
}

func receiverTypeName(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.StarExpr:
		return receiverTypeName(e.X)
	case *ast.Ident:
		return e.Name
	default:
		return ""
	}
}
