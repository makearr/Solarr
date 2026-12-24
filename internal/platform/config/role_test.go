package config_test

import (
	"testing"

	"github.com/makearr/Solarr/internal/platform/config"
)

func TestRoleFrom(t *testing.T) {
	for name, check := range map[string]struct {
		env  map[string]string
		want config.Role
	}{
		"nothing set":            {nil, config.RoleMain},
		"the project's variable": {map[string]string{"SOLARR_MODE": "node"}, config.RoleNode},
		"the bare name":          {map[string]string{"MODE": "node"}, config.RoleNode},
		"main":                   {map[string]string{"SOLARR_MODE": "main"}, config.RoleMain},
		"a Solarr mode":          {map[string]string{"SOLARR_MODE": "read_only"}, config.RoleMain},
		"somebody else's MODE":   {map[string]string{"MODE": "production"}, config.RoleMain},
	} {
		lookup := func(key string) (string, bool) {
			value, found := check.env[key]
			return value, found
		}
		if got := config.RoleFrom(lookup); got != check.want {
			t.Errorf("%s: role = %q, want %q", name, got, check.want)
		}
	}
}
