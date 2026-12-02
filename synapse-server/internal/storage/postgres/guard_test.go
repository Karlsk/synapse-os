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
	guardCreateTblRe = regexp.MustCompile(`(?i)CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?([a-z0-9_]+)\s*\(`)
	guardCreateIdxRe = regexp.MustCompile(`(?i)CREATE\s+(?:UNIQUE\s+)?INDEX\s+(?:IF\s+NOT\s+EXISTS\s+)?([a-z0-9_]+)\s+ON\s+([a-z0-9_]+)\s*\(([^)]+)\)`)
	guardPKRe        = regexp.MustCompile(`(?i)PRIMARY\s+KEY\s*\(([^)]+)\)`)
	guardUniqueRe    = regexp.MustCompile(`(?i)CONSTRAINT\s+([a-z0-9_]+)\s+UNIQUE\s*\(([^)]+)\)`)
	guardSQLVerbRe   = regexp.MustCompile(`(?is)\b(SELECT\s+.+?\bFROM\b|INSERT\s+INTO\b|UPDATE\s+[a-z0-9_]+\s+SET\b|DELETE\s+FROM\b)`)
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
		// Rule 2: Zero physical foreign keys.
		if guardFKRe.MatchString(upSQL) {
			t.Errorf("%s: forbidden physical foreign key (FOREIGN KEY / REFERENCES) inside -- +goose Up", e.Name())
		}

		// Rule 3: Inspect every CREATE TABLE (...) block.
		for _, tbl := range extractCreateTables(upSQL) {
			if prev, dup := seenTables[tbl.name]; dup {
				t.Errorf("%s: duplicate table %q (already declared in %s)", e.Name(), tbl.name, prev)
			}
			seenTables[tbl.name] = e.Name()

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

			for _, uq := range guardUniqueRe.FindAllStringSubmatch(tbl.body, -1) {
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

	matches, err := filepath.Glob("store_*.go")
	if err != nil {
		t.Fatalf("glob store_*.go: %v", err)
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
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv == nil || len(fn.Recv.List) == 0 || fn.Body == nil {
				continue
			}
			recvName := receiverTypeName(fn.Recv.List[0].Type)
			if !strings.HasSuffix(recvName, "Store") {
				continue
			}
			if globalStoreReceivers[recvName] {
				seenGlobalStores[recvName] = true
				continue
			}
			seenTenantStores[recvName] = true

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
						if err == nil && guardSQLVerbRe.MatchString(val) {
							if !strings.Contains(strings.ToLower(val), "company_id") {
								t.Errorf("%s: (%s).%s executes SQL without company_id predicate: %q",
									file, recvName, fn.Name.Name, strings.TrimSpace(val))
							}
						}
					}
				}
				return true
			})

			if fn.Name.IsExported() {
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
	// Guard regression: multiline SELECT ... FROM MUST match guardSQLVerbRe.
	multilineSQL := "\n\t\tSELECT id, name\n\t\t  FROM app_user\n\t\t WHERE id = $1"
	if !guardSQLVerbRe.MatchString(multilineSQL) {
		t.Fatalf("guardSQLVerbRe failed to match multiline SELECT statement")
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
		if s[i] == '-' && i+1 < len(s) && s[i+1] == '-' {
			i += 2
			for i < len(s) && s[i] != '\n' {
				i++
			}
			continue
		}
		if s[i] == '/' && i+1 < len(s) && s[i+1] == '*' {
			i += 2
			for i+1 < len(s) && !(s[i] == '*' && s[i+1] == '/') {
				i++
			}
			if i+1 < len(s) {
				i += 2
			} else {
				i = len(s)
			}
			b.WriteByte(' ')
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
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
