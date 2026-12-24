package config

// Role is what this process is: an instance, or a worker node for other instances.
type Role string

// The roles.
const (
	RoleMain Role = "main"
	RoleNode Role = "node"
)

// RoleFrom reads the role from SOLARR_MODE or the bare MODE; SOLARR_MODE also names the Solarr mode, so only the two role words are roles.
func RoleFrom(lookup Lookup) Role {
	for _, name := range []string{EnvName("mode"), "MODE"} {
		if value, found := lookup(name); found && Role(value) == RoleNode {
			return RoleNode
		}
	}
	return RoleMain
}
