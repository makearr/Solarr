package app

import (
	"context"
	"os"
	"regexp"

	"github.com/makearr/Solarr/internal/nodes"
)

// ensureIdentity gives a new installation its instance id and the built-in node.
func (p *process) ensureIdentity(ctx context.Context) error {
	id, err := nodes.NewID()
	if err != nil {
		return err
	}
	groups := make([]string, len(nodes.Groups))
	for index, group := range nodes.Groups {
		groups[index] = string(group)
	}
	return p.cache.EnsureIdentity(ctx, p.wall, id, groups)
}

// containerID is the host name Docker gives a container that was not told one; it means nothing to a person.
var containerID = regexp.MustCompile(`^[0-9a-f]{12}$`)

// readableName is the machine's name, or the fallback with the start of the id where the machine has none worth showing.
func readableName(host, fallback, id string) string {
	if host != "" && !containerID.MatchString(host) {
		return host
	}
	if len(id) < 4 {
		return fallback
	}
	return fallback + "-" + id[:4]
}

// defaultName is what this instance is called until a person names it.
func (p *process) defaultName() string {
	host, _ := os.Hostname()
	return readableName(host, "solarr", p.cache.Snapshot().InstanceID())
}
