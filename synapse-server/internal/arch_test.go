package internal_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const modulePrefix = "github.com/Karlsk/synapse-os/"

// layerOfTopPkg defines the strict L0-L5 architectural layers under internal/.
// cmd/synapse-server is the L6 wiring root and may import any lower layer.
var layerOfTopPkg = map[string]int{
	"core":         0, // L0: apperror, tenant, crypto, egress, eventbus + pure contracts model/store/spi/api
	"infra":        0, // L0: config, obs, lifecycle, db, httpclient, memcache
	"storage":      1, // L1: postgres Store implementations
	"runtime":      1, // L1: launcher, runner, claude, codex, gateway, mcp, attachment
	"platform":     2, // L2: tenant, user, auth, settings, notice, integration, connector, provider, analytics
	"files":        2, // L2
	"project":      2, // L2
	"skills":       2, // L2
	"agent":        3, // L3
	"task":         3, // L3
	"cost":         3, // L3
	"docs":         3, // L3
	"event":        4, // L4
	"orchestrator": 4, // L4
	"web":          5, // L5
	"ui":           5, // L5
}

func TestArchitectureGuard(t *testing.T) {
	t.Parallel()

	repoRoot, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}

	// Scan go.mod for Rule 6 (Zero Redis).
	goModPath := filepath.Join(repoRoot, "go.mod")
	goModBytes, err := os.ReadFile(goModPath)
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	for _, v := range checkGoMod(string(goModBytes)) {
		t.Errorf("go.mod violation: %s", v)
	}

	// Scan all non-test Go files under internal/ and cmd/ (when present).
	roots := []string{"internal", "cmd"}
	fset := token.NewFileSet()
	checkedFiles := 0
	for _, dir := range roots {
		absDir := filepath.Join(repoRoot, dir)
		if _, err := os.Stat(absDir); os.IsNotExist(err) {
			continue
		}
		err := filepath.WalkDir(absDir, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				if d.Name() == "testdata" || strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
				return nil
			}
			relFile, err := filepath.Rel(repoRoot, path)
			if err != nil {
				return err
			}
			srcRelPkg := filepath.ToSlash(filepath.Dir(relFile))
			fileAST, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				t.Errorf("parse %s: %v", relFile, err)
				return nil
			}
			checkedFiles++
			for _, imp := range fileAST.Imports {
				impPath, err := strconv.Unquote(imp.Path.Value)
				if err != nil {
					t.Errorf("unquote import in %s: %v", relFile, err)
					continue
				}
				if violation := checkImport(srcRelPkg, impPath); violation != "" {
					t.Errorf("%s: %s", relFile, violation)
				}
			}
			for _, v := range checkBareHTTPClient(srcRelPkg, fileAST) {
				t.Errorf("%s: %s", relFile, v)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
	if checkedFiles == 0 {
		t.Fatalf("expected to inspect production Go files, checked 0")
	}
}

func TestArchRulesDetectViolations(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		srcRelPkg string
		source    string
		wantRule  string
	}{
		{
			name:      "Rule3_agent_imports_task",
			srcRelPkg: "internal/agent/chat",
			source:    `package chat; import _ "github.com/Karlsk/synapse-os/internal/task"`,
			wantRule:  "Rule 3",
		},
		{
			name:      "Rule3_task_imports_agent",
			srcRelPkg: "internal/task/watchdog",
			source:    `package watchdog; import _ "github.com/Karlsk/synapse-os/internal/agent"`,
			wantRule:  "Rule 3",
		},
		{
			name:      "Rule3_storage_imports_runtime",
			srcRelPkg: "internal/storage/postgres",
			source:    `package postgres; import _ "github.com/Karlsk/synapse-os/internal/runtime/launcher"`,
			wantRule:  "Rule 3",
		},
		{
			name:      "Rule3_platform_imports_files",
			srcRelPkg: "internal/platform/auth",
			source:    `package auth; import _ "github.com/Karlsk/synapse-os/internal/files"`,
			wantRule:  "Rule 3",
		},
		{
			name:      "Rule3_event_imports_orchestrator",
			srcRelPkg: "internal/event/feishu",
			source:    `package feishu; import _ "github.com/Karlsk/synapse-os/internal/orchestrator"`,
			wantRule:  "Rule 3",
		},
		{
			name:      "Rule3_web_imports_ui",
			srcRelPkg: "internal/web/server",
			source:    `package server; import _ "github.com/Karlsk/synapse-os/internal/ui"`,
			wantRule:  "Rule 3",
		},
		{
			name:      "Rule1_L1_imports_L2",
			srcRelPkg: "internal/storage/postgres",
			source:    `package postgres; import _ "github.com/Karlsk/synapse-os/internal/platform/tenant"`,
			wantRule:  "Rule 1",
		},
		{
			name:      "Rule1_infra_imports_L1",
			srcRelPkg: "internal/infra/httpclient",
			source:    `package httpclient; import _ "github.com/Karlsk/synapse-os/internal/runtime/mcp"`,
			wantRule:  "Rule 1",
		},
		{
			name:      "Rule2_core_imports_infra_db",
			srcRelPkg: "internal/core/crypto",
			source:    `package crypto; import _ "github.com/Karlsk/synapse-os/internal/infra/db"`,
			wantRule:  "Rule 2",
		},
		{
			name:      "Rule2_apperror_imports_obs",
			srcRelPkg: "internal/core/apperror",
			source:    `package apperror; import _ "github.com/Karlsk/synapse-os/internal/infra/obs"`,
			wantRule:  "Rule 2",
		},
		{
			name:      "Rule2_core_imports_database_sql",
			srcRelPkg: "internal/core/tenant",
			source:    `package tenant; import _ "database/sql"`,
			wantRule:  "Rule 2",
		},
		{
			name:      "Rule4_web_imports_pgx",
			srcRelPkg: "internal/web/handler",
			source:    `package handler; import _ "github.com/jackc/pgx/v5/pgxpool"`,
			wantRule:  "Rule 4",
		},
		{
			name:      "Rule4_platform_imports_goose",
			srcRelPkg: "internal/platform/tenant",
			source:    `package tenant; import _ "github.com/pressly/goose/v3"`,
			wantRule:  "Rule 4",
		},
		{
			name:      "Rule5_platform_imports_os_exec",
			srcRelPkg: "internal/platform/provider/installer",
			source:    `package installer; import _ "os/exec"`,
			wantRule:  "Rule 5",
		},
		{
			name:      "Rule6_redis_driver_import",
			srcRelPkg: "internal/infra/memcache",
			source:    `package memcache; import _ "github.com/redis/go-redis/v9"`,
			wantRule:  "Rule 6",
		},
		{
			name:      "Rule6_clickhouse_gorm_di_imports",
			srcRelPkg: "internal/storage/postgres",
			source:    `package postgres; import _ "gorm.io/gorm"`,
			wantRule:  "Rule 6",
		},
		{
			name:      "Rule2_infra_imports_core_model",
			srcRelPkg: "internal/infra/db",
			source:    `package db; import _ "github.com/Karlsk/synapse-os/internal/core/model"`,
			wantRule:  "Rule 2",
		},
		{
			name:      "Rule4_runtime_imports_database_sql",
			srcRelPkg: "internal/runtime/mcp",
			source:    `package mcp; import _ "database/sql"`,
			wantRule:  "Rule 4",
		},
		{
			name:      "Rule4_platform_imports_gin",
			srcRelPkg: "internal/platform/auth",
			source:    `package auth; import _ "github.com/gin-gonic/gin"`,
			wantRule:  "Rule 4",
		},
	}

	fset := token.NewFileSet()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fileAST, err := parser.ParseFile(fset, tc.name+".go", tc.source, parser.ImportsOnly)
			if err != nil {
				t.Fatalf("parse fixture: %v", err)
			}
			var got string
			for _, imp := range fileAST.Imports {
				impPath, _ := strconv.Unquote(imp.Path.Value)
				if v := checkImport(tc.srcRelPkg, impPath); v != "" {
					got = v
					break
				}
			}
			if !strings.Contains(got, tc.wantRule) {
				t.Fatalf("checkImport(%s) = %q, want violation containing %q", tc.srcRelPkg, got, tc.wantRule)
			}
		})
	}

	// Verify bare http.Client / http.DefaultClient / http.Get guard catches violations outside httpclient.
	bareHTTPCases := []struct {
		name string
		src  string
	}{
		{"composite_client", `package x; import "net/http"; var c = &http.Client{}`},
		{"default_client", `package x; import "net/http"; var c = http.DefaultClient`},
		{"http_get", `package x; import "net/http"; func f() { _, _ = http.Get("https://example.com") }`},
		{"aliased_http_post", `package x; import h "net/http"; func f() { _, _ = h.Post("https://example.com", "", nil) }`},
	}
	for _, tc := range bareHTTPCases {
		t.Run("Rule7_"+tc.name, func(t *testing.T) {
			t.Parallel()
			astFile, err := parser.ParseFile(fset, tc.name+".go", tc.src, 0)
			if err != nil {
				t.Fatalf("parse fixture: %v", err)
			}
			if vs := checkBareHTTPClient("internal/runtime/mcp", astFile); len(vs) == 0 {
				t.Fatalf("expected Rule 7 violation for %s, got none", tc.name)
			}
			if vs := checkBareHTTPClient("internal/infra/httpclient", astFile); len(vs) != 0 {
				t.Fatalf("httpclient should be exempt from Rule 7, got %v", vs)
			}
		})
	}

	// Verify go.mod Rule 6 catches Redis, ClickHouse, ORM, and reflection DI modules.
	for _, mod := range []string{
		"github.com/redis/go-redis/v9",
		"github.com/ClickHouse/clickhouse-go/v2",
		"gorm.io/gorm",
		"go.uber.org/fx",
	} {
		fakeGoMod := "module github.com/Karlsk/synapse-os\n\nrequire (\n\t" + mod + " v1.0.0\n)\n"
		if violations := checkGoMod(fakeGoMod); len(violations) == 0 {
			t.Fatalf("expected checkGoMod to detect %s", mod)
		}
	}

	// Verify sanctioned imports remain allowed.
	allowed := []struct {
		src string
		imp string
	}{
		{"internal/core/tenant", "github.com/Karlsk/synapse-os/internal/infra/obs"},
		{"internal/infra/db", "github.com/jackc/pgx/v5/pgxpool"},
		{"internal/storage/postgres", "github.com/pressly/goose/v3"},
		{"cmd/synapse-server", "github.com/jackc/pgx/v5"},
		{"internal/runtime/launcher", "os/exec"},
		{"internal/agent/chat", "github.com/Karlsk/synapse-os/internal/core/eventbus"},
		{"cmd/synapse-server", "github.com/Karlsk/synapse-os/internal/web/server"},
	}
	for _, tc := range allowed {
		if v := checkImport(tc.src, tc.imp); v != "" {
			t.Errorf("sanctioned import %s -> %s unexpectedly rejected: %s", tc.src, tc.imp, v)
		}
	}
}

func checkImport(srcRelPkg, impPath string) string {
	// Rule 6: Zero Redis, ClickHouse, heavy ORM, or reflection DI anywhere in repository.
	if reason := forbiddenDependencyReason(impPath); reason != "" {
		return "Rule 6 (" + reason + "): forbidden import " + impPath
	}

	// Rule 2: L0 core & infra purity & sub-DAG (checked before Rule 4 so L0 core
	// violations report Rule 2 specifically).
	if isPkgOrSub(srcRelPkg, "internal/core/apperror") {
		if strings.HasPrefix(impPath, modulePrefix) {
			return "Rule 2 (L0 apperror purity): internal/core/apperror MUST NOT import internal package " + impPath
		}
	}
	if isPkgOrSub(srcRelPkg, "internal/core") {
		if isForbiddenCoreExternal(impPath) {
			return "Rule 2 (L0 core purity): " + srcRelPkg + " MUST NOT import " + impPath
		}
		if strings.HasPrefix(impPath, modulePrefix+"internal/infra") {
			relTarget := strings.TrimPrefix(impPath, modulePrefix)
			allowedObs := isPkgOrSub(srcRelPkg, "internal/core/tenant") && isPkgOrSub(relTarget, "internal/infra/obs")
			if !allowedObs {
				return "Rule 2 (L0 core sub-DAG): " + srcRelPkg + " MUST NOT import " + relTarget
			}
		}
	}
	if isPkgOrSub(srcRelPkg, "internal/infra") && strings.HasPrefix(impPath, modulePrefix+"internal/core") {
		relTarget := strings.TrimPrefix(impPath, modulePrefix)
		if !isPkgOrSub(relTarget, "internal/core/apperror") && !isPkgOrSub(relTarget, "internal/core/egress") {
			return "Rule 2 (L0 infra purity): " + srcRelPkg + " MUST NOT import domain contract " + relTarget
		}
	}

	// Rule 4: pgx / goose / database/sql restricted to internal/infra/db, internal/storage/postgres, cmd/synapse-server;
	// Gin restricted to internal/web and cmd/synapse-server.
	if isDBDriverImport(impPath) || impPath == "database/sql" {
		if !isPkgOrSub(srcRelPkg, "internal/infra/db") &&
			!isPkgOrSub(srcRelPkg, "internal/storage/postgres") &&
			!isPkgOrSub(srcRelPkg, "cmd/synapse-server") {
			return "Rule 4 (DB driver isolation): " + srcRelPkg + " MUST NOT import " + impPath
		}
	}
	if impPath == "github.com/gin-gonic/gin" || strings.HasPrefix(impPath, "github.com/gin-gonic/gin/") {
		if !isPkgOrSub(srcRelPkg, "internal/web") && !isPkgOrSub(srcRelPkg, "cmd/synapse-server") {
			return "Rule 4 (web framework isolation): " + srcRelPkg + " MUST NOT import " + impPath
		}
	}

	// Rule 5: os/exec restricted strictly to internal/runtime/launcher.
	if impPath == "os/exec" {
		if !isPkgOrSub(srcRelPkg, "internal/runtime/launcher") {
			return "Rule 5 (subprocess isolation): " + srcRelPkg + " MUST NOT import os/exec directly"
		}
	}

	// Rules 1 & 3: L0-L5 unidirectional layering and universal L1-L5 same-layer module isolation.
	if (srcRelPkg == "internal" || strings.HasPrefix(srcRelPkg, "internal/")) && strings.HasPrefix(impPath, modulePrefix+"internal/") {
		if srcRelPkg == "internal" {
			return "Rule 1 (unknown layer): production files must not live directly in internal/"
		}
		srcTop := topInternalPkg(srcRelPkg)
		dstRel := strings.TrimPrefix(impPath, modulePrefix)
		dstTop := topInternalPkg(dstRel)

		srcLayer, okSrc := layerOfTopPkg[srcTop]
		if !okSrc {
			return "Rule 1 (unknown layer): unmapped source top package internal/" + srcTop
		}
		dstLayer, okDst := layerOfTopPkg[dstTop]
		if !okDst {
			return "Rule 1 (unknown layer): unmapped target top package internal/" + dstTop
		}
		if dstLayer > srcLayer {
			return "Rule 1 (unidirectional layering): L" + strconv.Itoa(srcLayer) + " (" + srcRelPkg + ") MUST NOT import L" + strconv.Itoa(dstLayer) + " (" + dstRel + ")"
		}
		if srcLayer >= 1 && dstLayer == srcLayer && srcTop != dstTop {
			return "Rule 3 (same-layer isolation): L" + strconv.Itoa(srcLayer) + " module " + srcTop + " (" + srcRelPkg + ") MUST NOT import sibling module " + dstTop + " (" + dstRel + ")"
		}
	}

	return ""
}

// checkBareHTTPClient enforces AGENTS.md Rule 4: all outbound HTTP clients must
// go through internal/infra/httpclient rather than bare net/http clients.
func checkBareHTTPClient(srcRelPkg string, fileAST *ast.File) []string {
	if isPkgOrSub(srcRelPkg, "internal/infra/httpclient") || isPkgOrSub(srcRelPkg, "internal/core/egress") {
		return nil
	}
	httpAliases := make(map[string]bool)
	for _, imp := range fileAST.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		if err != nil || p != "net/http" {
			continue
		}
		if imp.Name != nil {
			if imp.Name.Name != "_" && imp.Name.Name != "." {
				httpAliases[imp.Name.Name] = true
			}
		} else {
			httpAliases["http"] = true
		}
	}
	if len(httpAliases) == 0 {
		return nil
	}
	var violations []string
	ast.Inspect(fileAST, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.CompositeLit:
			if sel, ok := node.Type.(*ast.SelectorExpr); ok {
				if id, ok := sel.X.(*ast.Ident); ok && httpAliases[id.Name] && sel.Sel.Name == "Client" {
					violations = append(violations, "Rule 7 (outbound HTTP isolation): "+srcRelPkg+" MUST NOT construct bare http.Client (use internal/infra/httpclient)")
				}
			}
		case *ast.SelectorExpr:
			if id, ok := node.X.(*ast.Ident); ok && httpAliases[id.Name] {
				switch node.Sel.Name {
				case "DefaultClient", "Get", "Post", "PostForm", "Head":
					violations = append(violations, "Rule 7 (outbound HTTP isolation): "+srcRelPkg+" MUST NOT use http."+node.Sel.Name+" (use internal/infra/httpclient)")
				}
			}
		}
		return true
	})
	return violations
}

func checkGoMod(content string) []string {
	var violations []string
	for line := range strings.SplitSeq(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "//") {
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) == 0 {
			continue
		}
		modPath := fields[0]
		if modPath == "require" && len(fields) >= 2 {
			modPath = fields[1]
		}
		if reason := forbiddenDependencyReason(modPath); reason != "" {
			violations = append(violations, "Rule 6 ("+reason+"): forbidden module in go.mod: "+modPath)
		}
	}
	return violations
}

func isPkgOrSub(pkg, prefix string) bool {
	return pkg == prefix || strings.HasPrefix(pkg, prefix+"/")
}

func topInternalPkg(relPkg string) string {
	trimmed := strings.TrimPrefix(relPkg, "internal/")
	if idx := strings.IndexByte(trimmed, '/'); idx >= 0 {
		return trimmed[:idx]
	}
	return trimmed
}

func isDBDriverImport(impPath string) bool {
	return impPath == "github.com/jackc/pgx/v5" ||
		strings.HasPrefix(impPath, "github.com/jackc/pgx/") ||
		impPath == "github.com/pressly/goose/v3" ||
		strings.HasPrefix(impPath, "github.com/pressly/goose/")
}

func isForbiddenCoreExternal(impPath string) bool {
	return impPath == "database/sql" ||
		impPath == "os/exec" ||
		impPath == "github.com/gin-gonic/gin" ||
		strings.HasPrefix(impPath, "github.com/gin-gonic/gin/") ||
		isDBDriverImport(impPath)
}

func forbiddenDependencyReason(p string) string {
	if isRedisPath(p) {
		return "zero Redis"
	}
	lower := strings.ToLower(p)
	for _, f := range []string{
		"github.com/clickhouse/clickhouse-go",
		"github.com/mailru/go-clickhouse",
	} {
		if strings.Contains(lower, f) {
			return "zero ClickHouse"
		}
	}
	for _, f := range []string{
		"gorm.io/",
		"entgo.io/",
		"github.com/uptrace/bun",
		"github.com/jmoiron/sqlx",
	} {
		if strings.Contains(lower, f) {
			return "zero ORM"
		}
	}
	for _, f := range []string{
		"go.uber.org/fx",
		"go.uber.org/dig",
		"github.com/samber/do",
	} {
		if strings.Contains(lower, f) {
			return "zero reflection DI"
		}
	}
	return ""
}

func isRedisPath(p string) bool {
	lower := strings.ToLower(p)
	forbidden := []string{
		"github.com/redis/go-redis",
		"github.com/go-redis/redis",
		"github.com/gomodule/redigo",
		"github.com/redis/rueidis",
		"github.com/mediocregopher/radix",
		"github.com/alicebob/miniredis",
	}
	for _, f := range forbidden {
		if strings.Contains(lower, f) {
			return true
		}
	}
	for seg := range strings.SplitSeq(lower, "/") {
		if seg == "redis" || seg == "go-redis" || seg == "redigo" || seg == "rueidis" {
			return true
		}
	}
	return false
}
