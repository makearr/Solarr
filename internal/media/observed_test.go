package media_test

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/acquiring/plan"
	"github.com/makearr/Solarr/internal/db/settings"
	"github.com/makearr/Solarr/internal/media"
	"github.com/makearr/Solarr/internal/platform/clock"
	"github.com/makearr/Solarr/internal/scanning/scan"
)

// huntingModule fails every hunt and scan with err.
type huntingModule struct{ err *error }

func (m huntingModule) Descriptor() media.Descriptor { return media.Descriptor{Key: "tv"} }
func (m huntingModule) HuntSearch(context.Context, int64) (plan.Outcome, error) {
	var none plan.Outcome
	return none, *m.err
}
func (m huntingModule) ScanSweep() scan.Sweep { return scan.Sweep{Consumer: failingConsumer(m)} }

type failingConsumer struct{ err *error }

func (c failingConsumer) Observe(context.Context, settings.RootFolder, int64, []scan.Observed) error {
	return *c.err
}

func huntingRegistry(t *testing.T, err *error) *media.Registry {
	t.Helper()
	registry, newErr := media.NewRegistry(huntingModule{err})
	if newErr != nil {
		t.Fatal(newErr)
	}
	registry.TrackHealth(clock.NewFakeAtEpoch())
	return registry
}

func unhealthy(registry *media.Registry) []string {
	var names []string
	for _, failure := range registry.Unhealthy() {
		names = append(names, failure.Capability)
	}
	slices.Sort(names)
	return names
}

func TestCapability_ItsCallsCountForTheModulesHealth(t *testing.T) {
	err := errors.New("index broken")
	registry := huntingRegistry(t, &err)
	hunting, found := media.Capability[media.Hunting](registry, "tv")
	scanning, scans := media.Capability[media.Scanning](registry, "tv")
	if !found || !scans {
		t.Fatal("the module's capabilities are not handed out")
	}
	consumer := scanning.ScanSweep().Consumer
	for range media.FailuresBeforeUnhealthy {
		if _, got := hunting.HuntSearch(t.Context(), 1); !errors.Is(got, err) {
			t.Fatalf("HuntSearch = %v, want the module's error", got)
		}
		if got := consumer.Observe(t.Context(), settings.RootFolder{}, 1, nil); !errors.Is(got, err) {
			t.Fatalf("Observe = %v, want the module's error", got)
		}
	}
	if got := unhealthy(registry); !slices.Equal(got, []string{"hunt", "scan"}) {
		t.Errorf("unhealthy = %v, want hunt and scan", got)
	}
}

func TestCapability_ARefusedRequestIsNoFaultOfTheModule(t *testing.T) {
	for _, refused := range []error{
		media.ErrNoIndexers, fmt.Errorf("add: %w", media.ErrSpokenWord), media.Refusal("tv: only seasons"), context.Canceled,
	} {
		err := refused
		registry := huntingRegistry(t, &err)
		hunting, _ := media.Capability[media.Hunting](registry, "tv")
		for range media.FailuresBeforeUnhealthy + 1 {
			_, _ = hunting.HuntSearch(t.Context(), 1)
		}
		if got := unhealthy(registry); len(got) != 0 {
			t.Errorf("%v made %v unhealthy", refused, got)
		}
	}
}

func TestModule_OffersNoCapabilityToGoAroundTheCount(t *testing.T) {
	err := errors.New("unused")
	module, found := huntingRegistry(t, &err).Module("tv")
	if !found || module.Descriptor().Key != "tv" {
		t.Fatal("the module is not found")
	}
	if _, hunts := module.(media.Hunting); hunts {
		t.Error("Module hands out a capability unobserved")
	}
}

// Every capability that can fail is wrapped when handed out; a new one must be added to observed.go or to the list here.
func TestCapability_EveryFallibleCapabilityIsObserved(t *testing.T) {
	// Identifying is not handed out, Jobs counts its handlers through ObservedJobs, a Naming error is a refused template.
	// RowOptioning is asked through Recommending, whose wrapper counts it.
	exempt := []string{"Identifying", "Jobs", "Module", "Naming", "RowOptioning"}
	// Capabilities whose interface is declared in another package.
	aliases := map[string]bool{"Feeding": true, "Upgrading": true, "Renaming": true, "Scanning": true}

	source := token.NewFileSet()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var fallible []string
	wrapped := ""
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(source, name, nil, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(node ast.Node) bool {
			spec, ok := node.(*ast.TypeSpec)
			if !ok {
				return true
			}
			face, ok := spec.Type.(*ast.InterfaceType)
			if !ok {
				return true
			}
			for _, method := range face.Methods.List {
				signature, ok := method.Type.(*ast.FuncType)
				if ok && returnsError(signature) {
					fallible = append(fallible, spec.Name.Name)
					return true
				}
			}
			return true
		})
		if name == "observed.go" {
			for _, match := range regexp.MustCompile(`case \*(?:\w+\.)?(\w+):`).FindAllStringSubmatch(readSource(t, name), -1) {
				wrapped += " " + match[1] + " "
			}
		}
	}
	for name := range aliases {
		fallible = append(fallible, name)
	}
	if len(fallible) < 15 {
		t.Fatalf("found only %d capabilities, the parsing is wrong", len(fallible))
	}
	for _, name := range fallible {
		if !slices.Contains(exempt, name) && !strings.Contains(wrapped, " "+name+" ") {
			t.Errorf("%s can fail and is handed out unobserved", name)
		}
	}
}

func returnsError(signature *ast.FuncType) bool {
	if signature.Results == nil {
		return false
	}
	return slices.ContainsFunc(signature.Results.List, func(field *ast.Field) bool {
		name, ok := field.Type.(*ast.Ident)
		return ok && name.Name == "error"
	})
}

func readSource(t *testing.T, name string) string {
	t.Helper()
	content, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}
