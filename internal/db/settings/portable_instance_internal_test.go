package settings

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// A setting added outside the registry must be listed as exported or not, and a credential never travels.
func TestPortable_EveryStoredSettingIsClassified(t *testing.T) {
	registry := NewDefaultRegistry()
	// Library settings are a category's own, exported with it.
	// The TV module registers its two at start-up.
	perLibrary := map[string]bool{MonitorNewSeasonsKeyID: true, EpisodeTitleRequiredKeyID: true}
	for _, def := range LibrarySettingDefs() {
		perLibrary[def.Key] = true
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	dotted := regexp.MustCompile(`^[a-z_]+(\.[a-z0-9_]+)+$`)
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(node ast.Node) bool {
			spec, ok := node.(*ast.ValueSpec)
			if !ok {
				return true
			}
			for index, ident := range spec.Names {
				if index >= len(spec.Values) || !strings.Contains(ident.Name, "Key") {
					continue
				}
				literal, ok := spec.Values[index].(*ast.BasicLit)
				if !ok || literal.Kind != token.STRING {
					continue
				}
				key, err := strconv.Unquote(literal.Value)
				if err != nil || !dotted.MatchString(key) || perLibrary[key] {
					continue
				}
				_, registered := registry.Lookup(key)
				_, listed := unregisteredExported[key]
				if !registered && !listed && notExported[key] == "" {
					t.Errorf("%s (%s) is neither registered nor listed for the export", key, ident.Name)
				}
			}
			return true
		})
	}
	credential := regexp.MustCompile(`api_key|token|account$|\.client|user_key|password$|secret|credential`)
	for _, def := range registry.All() {
		_, portable := genericSettingKind(registry, def.Key)
		if def.Kind == KindString && credential.MatchString(def.Key) && (portable || !secretSetting(def.Key)) {
			t.Errorf("%s looks like a credential and is not treated as one", def.Key)
		}
	}
}
