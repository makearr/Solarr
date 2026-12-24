package app

import (
	"context"
	"os"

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

func hostName() string {
	name, err := os.Hostname()
	if err != nil || name == "" {
		return "solarr"
	}
	return name
}
