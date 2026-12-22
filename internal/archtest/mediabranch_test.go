package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var mediaTypeNames = []string{"music", "tv", "movie", "adult", "book", "comic", "audiobook"}

var mediaTypeConstant = regexp.MustCompile(`^MediaType(Music|TV|Movie|Adult|Book|Comic|Audiobook)$`)

// mediaBranches are the files outside the media modules that may still ask for one type by name, with why.
var mediaBranches = map[string]string{
	"internal/db/settings/metadata_providers.go": "music's own source order and music videos",
	"internal/db/settings/transcodesetup.go":     "a quality target's media type is its family, not a type",
	"cmd/solarr/app/realign.go":                  "music's own job",
}

// isConversion is a call that only retypes its argument; TargetFamily(x) answers a family, not the type.
func isConversion(call *ast.CallExpr) bool {
	name := ""
	switch fun := call.Fun.(type) {
	case *ast.Ident:
		name = fun.Name
	case *ast.SelectorExpr:
		name = fun.Sel.Name
	}
	return len(call.Args) == 1 && (name == "string" || name == "Key" || name == "MediaType")
}

// namesAType is a literal or constant that is one media type.
func namesAType(expr ast.Expr) bool {
	switch e := expr.(type) {
	case *ast.BasicLit:
		value, err := strconv.Unquote(e.Value)
		return err == nil && slices.Contains(mediaTypeNames, value)
	case *ast.SelectorExpr:
		return mediaTypeConstant.MatchString(e.Sel.Name)
	case *ast.CallExpr:
		return isConversion(e) && namesAType(e.Args[0])
	}
	return false
}

// isAType is an expression that holds some media type, by its name.
func isAType(expr ast.Expr) bool {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name == "mediaType" || e.Name == "MediaType"
	case *ast.SelectorExpr:
		return e.Sel.Name == "MediaType"
	case *ast.CallExpr:
		return isConversion(e) && isAType(e.Args[0])
	}
	return false
}

func branchesOnAType(file *ast.File) bool {
	found := false
	ast.Inspect(file, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.BinaryExpr:
			if n.Op == token.EQL || n.Op == token.NEQ {
				found = found || isAType(n.X) && namesAType(n.Y) || isAType(n.Y) && namesAType(n.X)
			}
		case *ast.SwitchStmt:
			if n.Tag != nil && isAType(n.Tag) {
				for _, clause := range n.Body.List {
					found = found || slices.ContainsFunc(clause.(*ast.CaseClause).List, namesAType)
				}
			}
		}
		return !found
	})
	return found
}

func TestCore_DoesNotBranchOnAMediaTypeByName(t *testing.T) {
	root := repoRoot(t)
	seen := map[string]bool{}
	for _, top := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(fullPath string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			relative, err := filepath.Rel(root, fullPath)
			if err != nil {
				return err
			}
			relative = filepath.ToSlash(relative)
			if !strings.HasSuffix(relative, ".go") || strings.HasSuffix(relative, "_test.go") ||
				strings.HasPrefix(relative, mediaModulePrefix) || isMediaRegistration(relative) {
				return nil
			}
			file, err := parser.ParseFile(token.NewFileSet(), fullPath, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			if branchesOnAType(file) {
				seen[relative] = true
				if mediaBranches[relative] == "" {
					t.Errorf("%s asks for a media type by name; have the module declare the fact instead (media.Descriptor)", relative)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walking %s: %v", top, err)
		}
	}
	for file := range mediaBranches {
		if !seen[file] {
			t.Errorf("%s no longer branches on a media type: drop it from mediaBranches", file)
		}
	}
}
