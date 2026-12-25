package config

import (
	"fmt"
	"net"
	"net/url"
	"path"
	"strconv"
	"strings"
)

// NodeMaster is one instance a worker node works for.
type NodeMaster struct {
	URL string
	Key string
}

// Node is everything a worker node is told; it reads no config.yml and no database.
type Node struct {
	Masters []NodeMaster
	// Name is empty for the machine's own.
	Name       string
	TempDir    string
	ExtraPaths []string
	// MaxParallel is zero for no cap of its own.
	MaxParallel int
	Logging     Logging
}

// masterPort is where an address without one is looked for.
const masterPort = "5454"

// NodeFrom reads a node's variables; tempDir is used where SOLARR_NODE_TEMP_DIR is unset.
func NodeFrom(lookup Lookup, tempDir string) (Node, error) {
	get := func(names ...string) string {
		for _, name := range names {
			if value, found := lookup(name); found && strings.TrimSpace(value) != "" {
				return strings.TrimSpace(value)
			}
		}
		return ""
	}
	node := Node{
		Name: get(EnvName("node.name")), TempDir: tempDir,
		Logging: Logging{Level: LogLevel(get(EnvName("log.level"), "LOG_LEVEL")), Format: LogFormat(get(EnvName("log.format"), "LOG_FORMAT"))},
	}
	if dir := get(EnvName("node.temp_dir")); dir != "" {
		if !path.IsAbs(dir) {
			return Node{}, fmt.Errorf("%s must be an absolute path, not %q", EnvName("node.temp_dir"), dir)
		}
		node.TempDir = path.Clean(dir)
	}
	for _, folder := range list(get(EnvName("node.paths"))) {
		if !path.IsAbs(folder) {
			return Node{}, fmt.Errorf("%s names %q, which is not an absolute path", EnvName("node.paths"), folder)
		}
		node.ExtraPaths = append(node.ExtraPaths, path.Clean(folder))
	}
	if limit := get(EnvName("node.max_parallel")); limit != "" {
		value, err := strconv.Atoi(limit)
		if err != nil || value < 1 || value > 64 {
			return Node{}, fmt.Errorf("%s is 1 to 64, not %q", EnvName("node.max_parallel"), limit)
		}
		node.MaxParallel = value
	}

	addresses := list(get(EnvName("master.url"), "MASTER_IP"))
	keys := list(get(EnvName("master.api_key"), "MASTER_API"))
	switch {
	case len(addresses) == 0:
		return Node{}, fmt.Errorf("a node needs %s, the address of the instance it works for", EnvName("master.url"))
	case len(keys) == 0:
		return Node{}, fmt.Errorf("a node needs %s, an API key of purpose Worker node", EnvName("master.api_key"))
	case len(keys) != 1 && len(keys) != len(addresses):
		return Node{}, fmt.Errorf("%s names %d keys for %d addresses; give one, or one each", EnvName("master.api_key"), len(keys), len(addresses))
	}
	for index, address := range addresses {
		normalised, err := masterURL(address)
		if err != nil {
			return Node{}, fmt.Errorf("%s: %w", EnvName("master.url"), err)
		}
		node.Masters = append(node.Masters, NodeMaster{URL: normalised, Key: keys[min(index, len(keys)-1)]})
	}
	return node, nil
}

// masterURL completes an address given as a host, with or without port.
func masterURL(address string) (string, error) {
	whole := address
	if !strings.Contains(address, "://") {
		host, rest, _ := strings.Cut(address, "/")
		if _, _, err := net.SplitHostPort(host); err != nil {
			host = net.JoinHostPort(strings.Trim(host, "[]"), masterPort)
		}
		whole = "http://" + host
		if rest != "" {
			whole += "/" + rest
		}
	}
	parsed, err := url.Parse(whole)
	if err != nil || parsed.Hostname() == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return "", fmt.Errorf("%q is not an address of an instance", address)
	}
	return strings.TrimRight(whole, "/"), nil
}

// list splits a comma-separated value, empty entries left out.
func list(value string) []string {
	var out []string
	for _, one := range strings.Split(value, ",") {
		if one = strings.TrimSpace(one); one != "" {
			out = append(out, one)
		}
	}
	return out
}
