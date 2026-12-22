package archtest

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

// forEachSource visits every hand-written, non-test Go file of the program, named from the repository root.
func forEachSource(t *testing.T, fn func(name string, file *ast.File)) {
	t.Helper()
	root := repoRoot(t)
	visited := 0
	for _, top := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			name, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			if !strings.Contains(name, "/gen/") {
				visited++
				fn(filepath.ToSlash(name), file)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", top, err)
		}
	}
	if visited == 0 {
		t.Fatal("no source file was checked; the test would pass vacuously")
	}
}

// Invariant 24: events are notification only, so the live stream to the browser is the bus's one consumer; anything
// that must happen is a job.
func TestEventsHaveNoConsumerButTheLiveStream(t *testing.T) {
	found := false
	forEachSource(t, func(name string, file *ast.File) {
		ast.Inspect(file, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || len(call.Args) != 2 {
				return true
			}
			if selector, ok := call.Fun.(*ast.SelectorExpr); !ok || selector.Sel.Name != "Subscribe" {
				return true
			}
			if name == "internal/api/apiserver/sse.go" {
				found = true
			} else {
				t.Errorf("%s subscribes to the event bus; work that must happen is a job (invariant 24)", name)
			}
			return true
		})
	})
	if !found {
		t.Error("the live stream's subscription was not found; the check no longer matches the bus")
	}
}

// Invariant 39: a visibility tier only says which settings are shown, so outside the settings package a tier is named
// only as a setting's own declaration and the caller's tier is read only to report it.
func TestVisibilityTiersChangeNoBehaviour(t *testing.T) {
	tiers := map[string]bool{"TierNormal": true, "TierAdvanced": true, "TierExpert": true}
	// The account answer reports the caller's tier, and reports the highest where no account exists.
	const report = "internal/api/apiserver/system.go"
	forEachSource(t, func(name string, file *ast.File) {
		if strings.HasPrefix(name, "internal/db/settings/") {
			return
		}
		declared := map[ast.Expr]bool{}
		ast.Inspect(file, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.KeyValueExpr:
				if key, ok := n.Key.(*ast.Ident); ok && key.Name == "Tier" {
					ast.Inspect(n.Value, func(value ast.Node) bool {
						if expression, ok := value.(ast.Expr); ok {
							declared[expression] = true
						}
						return true
					})
				}
			case *ast.SelectorExpr:
				if pkg, ok := n.X.(*ast.Ident); ok && pkg.Name == "settings" && tiers[n.Sel.Name] && !declared[n] && name != report {
					t.Errorf("%s uses settings.%s outside a setting's declaration (invariant 39)", name, n.Sel.Name)
				}
			case *ast.CallExpr:
				selector, ok := n.Fun.(*ast.SelectorExpr)
				if ok && selector.Sel.Name == "Tier" && len(n.Args) == 0 && name != report {
					t.Errorf("%s reads the caller's tier; only the account answer reports it (invariant 39)", name)
				}
			}
			return true
		})
	})
}

// Invariant 42: no external database, broker or cache server.
func TestNoServerDependencyIsRequired(t *testing.T) {
	content, err := os.ReadFile(filepath.Join(repoRoot(t), "go.mod"))
	if err != nil {
		t.Fatalf("read go.mod: %v", err)
	}
	servers := []string{
		"postgres", "pgx", "lib/pq", "mysql", "mariadb", "mssql", "mongo", "redis", "valkey", "memcache",
		"kafka", "sarama", "rabbitmq", "amqp", "nats-io", "etcd", "elasticsearch", "cassandra", "gocql",
	}
	required := strings.ToLower(string(content))
	for _, server := range servers {
		if strings.Contains(required, server) {
			t.Errorf("go.mod names %q; Solarr runs without any server beside it (invariant 42)", server)
		}
	}
}

// Invariant 43: no host resource monitoring; Solarr reads its own process and children, and the free memory once to
// size the in-memory database copy.
func TestNoHostResourceMonitoring(t *testing.T) {
	hostWide := []string{"/proc/stat", "/proc/loadavg", "/proc/diskstats", "/proc/meminfo", "/proc/net", "/proc/uptime", "/proc/pressure", "/proc/vmstat"}
	forEachSource(t, func(name string, file *ast.File) {
		ast.Inspect(file, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.ImportSpec:
				if strings.Contains(n.Path.Value, "gopsutil") {
					t.Errorf("%s imports %s (invariant 43)", name, n.Path.Value)
				}
			case *ast.SelectorExpr:
				if n.Sel.Name == "Sysinfo" {
					t.Errorf("%s asks the host for its load and memory (invariant 43)", name)
				}
			case *ast.BasicLit:
				value, err := strconv.Unquote(n.Value)
				if n.Kind != token.STRING || err != nil || name == "internal/platform/ramcopy/memory.go" {
					return true
				}
				for _, path := range hostWide {
					if strings.HasPrefix(value, path) {
						t.Errorf("%s reads %s, a figure of the whole host (invariant 43)", name, value)
					}
				}
			}
			return true
		})
	})
}
