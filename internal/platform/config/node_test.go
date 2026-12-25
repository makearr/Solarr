package config_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/makearr/Solarr/internal/platform/config"
)

func nodeEnv(values map[string]string) config.Lookup {
	return func(name string) (string, bool) {
		value, found := values[name]
		return value, found
	}
}

func TestNodeFrom(t *testing.T) {
	got, err := config.NodeFrom(nodeEnv(map[string]string{
		"SOLARR_MASTER_URL": "main, main:9000/sub/ ,https://far.example/solarr", "SOLARR_MASTER_API_KEY": "k",
		"SOLARR_NODE_PATHS": "/media/a/,/media/b", "SOLARR_NODE_MAX_PARALLEL": "3",
	}), "/config/cache")
	want := config.Node{
		Masters: []config.NodeMaster{{URL: "http://main:5454", Key: "k"}, {URL: "http://main:9000/sub", Key: "k"}, {URL: "https://far.example/solarr", Key: "k"}},
		TempDir: "/config/cache", ExtraPaths: []string{"/media/a", "/media/b"}, MaxParallel: 3,
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, %v", got, err)
	}
	bare, err := config.NodeFrom(nodeEnv(map[string]string{"MASTER_IP": "10.0.0.2", "MASTER_API": "k"}), "/t")
	if err != nil || bare.Masters[0].URL != "http://10.0.0.2:5454" {
		t.Errorf("bare = %+v, %v", bare, err)
	}
}

func TestNodeFrom_NamesWhatIsMissing(t *testing.T) {
	for name, values := range map[string]map[string]string{
		"SOLARR_MASTER_URL":        {"SOLARR_MASTER_API_KEY": "k"},
		"SOLARR_MASTER_API_KEY":    {"SOLARR_MASTER_URL": "main"},
		"2 keys for 1":             {"SOLARR_MASTER_URL": "main", "SOLARR_MASTER_API_KEY": "a,b"},
		"SOLARR_NODE_MAX_PARALLEL": {"SOLARR_MASTER_URL": "main", "SOLARR_MASTER_API_KEY": "a", "SOLARR_NODE_MAX_PARALLEL": "0"},
		"SOLARR_NODE_TEMP_DIR":     {"SOLARR_MASTER_URL": "main", "SOLARR_MASTER_API_KEY": "a", "SOLARR_NODE_TEMP_DIR": "tmp"},
		"is not an address":        {"SOLARR_MASTER_URL": "ftp://main", "SOLARR_MASTER_API_KEY": "a"},
	} {
		if _, err := config.NodeFrom(nodeEnv(values), "/t"); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
