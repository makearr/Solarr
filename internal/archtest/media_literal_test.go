package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// mediaKeys are the media type keys core code should not branch on.
var mediaKeys = []string{"music", "tv", "movie", "adult", "book", "audiobook", "comic"}

// TestMediaTypeLiterals_OnlyShrinkOutsideTheModules holds each core file to the media type literals it has: a branch
// on a type belongs behind an extension point. Lower a file's allowance in media_literal_allowlist.txt as one goes.
func TestMediaTypeLiterals_OnlyShrinkOutsideTheModules(t *testing.T) {
	root := repoRoot(t)
	allowed := readCommentAllowlist(t, filepath.Join(root, "internal", "archtest", "media_literal_allowlist.txt"))
	found := map[string]int{}
	for _, directory := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, directory), func(fullPath string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(fullPath, ".go") || strings.HasSuffix(fullPath, "_test.go") {
				return err
			}
			relative, err := filepath.Rel(root, fullPath)
			if err != nil {
				return err
			}
			relative = filepath.ToSlash(relative)
			if strings.HasPrefix(relative, mediaModulePrefix) || isMediaRegistration(relative) || strings.Contains(relative, "/gen/") || strings.Contains(relative, "/fixture/") {
				return nil
			}
			file, err := parser.ParseFile(token.NewFileSet(), fullPath, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(file, func(node ast.Node) bool {
				literal, ok := node.(*ast.BasicLit)
				if ok && literal.Kind == token.STRING {
					if value, err := strconv.Unquote(literal.Value); err == nil && slices.Contains(mediaKeys, value) {
						found[relative]++
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(found)) {
		if found[name] > allowed[name] {
			t.Errorf("%s has %d media type literals, %d allowed: ask the media registry or add an extension point", name, found[name], allowed[name])
		}
	}
	for _, name := range slices.Sorted(maps.Keys(allowed)) {
		if found[name] < allowed[name] {
			t.Errorf("%s has %d media type literals, %d allowed: lower its allowance", name, found[name], allowed[name])
		}
	}
}
