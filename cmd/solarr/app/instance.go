package app

import (
	"context"
	"os"
	"regexp"
	"strings"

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

// readableHost is the machine's name; empty where it has none worth showing.
func readableHost(host string) string {
	if containerID.MatchString(host) {
		return ""
	}
	return host
}

// defaultName is what other instances call this one until a person names it: paired instances have to tell each other
// apart, so one without a machine name carries the start of its id.
func (p *process) defaultName() string {
	host, _ := os.Hostname()
	if name := readableHost(host); name != "" {
		return name
	}
	id := p.cache.Snapshot().InstanceID()
	return strings.TrimSuffix("solarr-"+id[:min(4, len(id))], "-")
}
