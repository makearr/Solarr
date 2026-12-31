package settings_test

import (
	"net/netip"
	"reflect"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"

	"github.com/makearr/Solarr/internal/db/settings"
)

// Settings without a key of their own and a root's placement policy travel through an export and back.
func TestPortable_InstanceSettingsAndRootPolicyRoundTrip(t *testing.T) {
	source, fake := newCache(t)
	if err := source.SetActivityKeepDays(t.Context(), fake, 30); err != nil {
		t.Fatal(err)
	}
	root, err := source.CreateRootFolder(t.Context(), "/media/shelf", "shelf")
	if err != nil {
		t.Fatal(err)
	}
	if err := source.SetRootFolderPolicy(t.Context(), root.ID, true, true, 123, 7); err != nil {
		t.Fatal(err)
	}
	if err := source.SetScanFingerprint(t.Context(), fake, root.ID, "used=1;entries=1"); err != nil {
		t.Fatal(err)
	}
	exported := source.Export()
	encoded, err := yaml.Marshal(exported)
	if err != nil {
		t.Fatal(err)
	}
	var document settings.Document
	if err := yaml.Unmarshal(encoded, &document); err != nil {
		t.Fatal(err)
	}
	if document.InstanceSettings["history.activity_keep_days"] != "30" {
		t.Fatalf("instance_settings = %v", document.InstanceSettings)
	}
	if state, carried := document.InstanceSettings[settings.KeyScanFingerprints]; carried {
		t.Errorf("the scanner's state of this machine is exported: %q", state)
	}
	document.InstanceSettings["metadata.tmdb.api_key"] = "planted"
	document.InstanceSettings["instance.id"] = "planted"

	target, _ := newCache(t)
	if err := target.Import(t.Context(), fake, netip.MustParseAddr("127.0.0.1"), document); err != nil {
		t.Fatal(err)
	}
	roots := target.Snapshot().RootFolders()
	if len(roots) != 1 || !roots[0].ReadOnly || !roots[0].AllowRename || roots[0].MinFreeBytes != 123 || roots[0].MinFreePercent != 7 {
		t.Errorf("roots = %+v", roots)
	}
	if days := target.Snapshot().ActivityKeepDays(); days != 30 {
		t.Errorf("activity keep days = %d, want 30", days)
	}
	after := target.Export()
	if !reflect.DeepEqual(after.InstanceSettings, exported.InstanceSettings) {
		t.Errorf("after = %v, want %v", after.InstanceSettings, exported.InstanceSettings)
	}
	if key, err := target.TMDBAPIKey(); err != nil || key != "" {
		t.Errorf("a credential came in through the block: %q, %v", key, err)
	}

	// A policy the document leaves out stays; a value no setting takes refuses the whole document.
	document.Roots[0].ReadOnly = nil
	if err := target.Import(t.Context(), fake, netip.MustParseAddr("127.0.0.1"), document); err != nil {
		t.Fatal(err)
	}
	if !target.Snapshot().RootFolders()[0].ReadOnly {
		t.Error("a policy left out of the document was reset")
	}
	document.InstanceSettings = map[string]string{"history.activity_keep_days": "often"}
	err = target.Import(t.Context(), fake, netip.MustParseAddr("127.0.0.1"), document)
	if err == nil || !strings.Contains(err.Error(), "instance_settings.history.activity_keep_days") {
		t.Errorf("err = %v, want the bad value named", err)
	}
}
