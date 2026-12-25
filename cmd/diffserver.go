// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"context"
	"fmt"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	lib "github.com/aerospike/aerospike-management-lib"
	asConf "github.com/aerospike/aerospike-management-lib/asconfig"
	"github.com/aerospike/aerospike-management-lib/info"
	"github.com/go-logr/logr"

	"github.com/aerospike/asconfig/conf"
)

const (
	infoEdition     = "edition"
	resolveTimeout  = 2 * time.Second
	heartbeatPrefix = "network.heartbeat."

	// The server's own sets, such as the one that keeps its transaction records.
	internalSetPrefix = "{<ERO~"
)

// serverInfo is what `diff server` compares a config file with.
type serverInfo struct {
	// changed has the settings that aren't at their default, as they read in a
	// file of the local file's format.
	changed map[string]any
	// all has every setting that the server reports.
	all map[string]any
	// defaults has the schema's defaults for the server's version.
	defaults map[string]any
	// hosts are the names and addresses that the server is known by.
	hosts []string
	// community is whether it is the Community Edition.
	community bool
	// lookup resolves a host name.
	lookup func(host string) []string
}

// cachedGetter reads the config of a server once, however often GenerateConf asks
// for it.
type cachedGetter struct {
	asConf.ConfGetter

	configs  asConf.Conf
	metadata asConf.Conf
}

func (g *cachedGetter) AllConfigs() (asConf.Conf, error) {
	if g.configs == nil {
		configs, err := g.ConfGetter.AllConfigs()
		if err != nil {
			return nil, err
		}

		g.configs = configs
	}

	return copyConf(g.configs), nil
}

// GetAsInfo returns the metadata, all that GenerateConf asks for.
func (g *cachedGetter) GetAsInfo(cmdList ...string) (asConf.Conf, error) {
	if g.metadata == nil {
		metadata, err := g.ConfGetter.GetAsInfo(cmdList...)
		if err != nil {
			return nil, err
		}

		g.metadata = metadata
	}

	return copyConf(g.metadata), nil
}

// copyConf copies c, since GenerateConf changes what it is given.
func copyConf(c asConf.Conf) asConf.Conf {
	res, _ := lib.DeepCopy(c).(asConf.Conf)
	return res
}

// readServer reads the config of a server, for comparing with a file in format.
func readServer(asinfo *info.AsInfo, host string, format asConf.Format) (*serverInfo, error) {
	getter := &cachedGetter{ConfGetter: asinfo}

	changed, err := changedSettings(getter, format)
	if err != nil {
		return nil, err
	}

	// Anything that this logs, changedSettings logged before.
	all, err := asConf.GenerateConf(logr.Discard(), getter, false)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUnableToGenerateConfigFromServer, err)
	}

	allConf, err := asConf.NewMapAsConfig(mgmtLibLogger, all.Conf)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUnableToParseGeneratedServerConf, err)
	}

	defaults, err := asConf.GetDefault(all.Version)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUnableToGenerateConfigFromServer, err)
	}

	srv := &serverInfo{
		changed:  changed,
		all:      *allConf.GetFlatMap(),
		defaults: defaults,
		hosts:    []string{host},
		lookup:   lookupHost,
	}

	// Only for telling differences that don't matter from those that do.
	services := []string{"service-clear-std", "service-tls-std", "service-clear-alt", "service-tls-alt"}

	reported, err := asinfo.RequestInfo(append(services, infoEdition)...)
	if err != nil {
		logger.Debugf("Unable to get the server's edition and addresses: %v", err)
		return srv, nil
	}

	srv.community = strings.Contains(reported[infoEdition], "Community")

	for _, service := range services {
		for _, address := range strings.Split(reported[service], ",") {
			if h, _, ok := splitHostPort(address); ok {
				srv.hosts = append(srv.hosts, h)
			}
		}
	}

	return srv, nil
}

// changedSettings returns the settings that aren't at their default. They go
// through a file in the local file's format, to have the same types.
func changedSettings(getter asConf.ConfGetter, format asConf.Format) (map[string]any, error) {
	generated, err := asConf.GenerateConf(mgmtLibLogger, getter, true)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUnableToGenerateConfigFromServer, err)
	}

	handler, err := asConf.NewMapAsConfig(mgmtLibLogger, generated.Conf)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUnableToParseGeneratedServerConf, err)
	}

	text, err := conf.NewConfigMarshaller(handler, format).MarshalText()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUnableToMarshalServerConfig, err)
	}

	parsed, err := asConf.NewASConfigFromBytes(mgmtLibLogger, text, format)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errUnableToParseServerConfigBytes, err)
	}

	return *parsed.GetFlatMap(), nil
}

// diffWithServer compares a config file with a server. It returns the
// differences, and the settings that the server chose because the file leaves
// them out, which can't be compared.
func diffWithServer(file map[string]any, srv *serverInfo) ([]string, []string) {
	var chosen []string

	file, server := maps.Clone(file), maps.Clone(srv.changed)

	alignSeeds(file, server, srv, "mesh-seed-address-ports", "port")
	alignSeeds(file, server, srv, "tls-mesh-seed-address-ports", "tls-port")
	alignLogging(file, server, srv.all)

	for key, value := range file {
		if _, ok := server[key]; ok {
			continue
		}

		if setsNothing(key, value, server) || srv.omitsDefault(key, value) {
			delete(file, key)
			continue
		}

		if current, ok := srv.current(key, server); ok {
			server[key] = current

			if sameValue(value, current) {
				server[key] = value
			}
		}
	}

	for key, value := range server {
		if _, ok := file[key]; ok {
			continue
		}

		switch {
		case chosenByServer(key):
			chosen = append(chosen, fmt.Sprintf("%s (%v)", key, value))
			delete(server, key)
		case setsNothing(key, value, file), impliedByServer(key, value, srv.community):
			delete(server, key)
		}
	}

	slices.Sort(chosen)

	return diffFlatMaps(file, server), chosen
}

// current returns the server's value for a setting of the file that isn't in
// server, the settings that aren't at their default.
func (s *serverInfo) current(key string, server map[string]any) (any, bool) {
	section, name := splitLast(key)

	// A list with one entry can have the name of a single value, as in
	// feature-key-file and feature-key-files.
	for _, other := range []string{asConf.PluralOf(name), asConf.SingularOf(name)} {
		other = section + "." + other

		if value, ok := server[other]; ok && other != key {
			delete(server, other)
			return value, true
		}

		if value, ok := s.all[other]; ok {
			return value, true
		}
	}

	return nil, false
}

// omitsDefault is whether the file sets a setting to its default, and the server
// doesn't report the setting. It leaves out some that aren't in use, such as
// encryption without a key file.
func (s *serverInfo) omitsDefault(key string, value any) bool {
	section, name := splitLast(key)

	for _, reported := range []string{asConf.PluralOf(name), asConf.SingularOf(name)} {
		if _, ok := s.all[section+"."+reported]; ok {
			return false
		}
	}

	parts := asConf.SplitKey(mgmtLibLogger, key, ".")
	def, ok := s.defaults[asConf.GetFlatKey(parts)]

	if !ok || def == nil || !sameValue(value, def) {
		return false
	}

	// Nothing in a namespace, set, DC or the like that the server doesn't have
	// is at its default there.
	for i, part := range parts {
		if strings.HasPrefix(part, "{") {
			if _, exists := s.all[strings.Join(parts[:i+1], ".")+".name"]; !exists {
				return false
			}
		}
	}

	return true
}

// chosenByServer is whether the server chooses a value for the setting at
// startup if its config file doesn't set it.
func chosenByServer(key string) bool {
	switch key {
	case "service.batch-index-threads", "service.node-id", "service.service-threads", heartbeatPrefix + "mtu":
		return true
	default:
		return false
	}
}

// impliedByServer is whether a server reports the setting without anyone having
// set it, although it isn't the default in the schema.
func impliedByServer(key string, value any, community bool) bool {
	section, name := splitLast(key)

	if strings.Contains(section, ".sets."+internalSetPrefix) {
		return true
	}

	switch name {
	case "name":
		// Writing a record creates its set. Whatever is configured for the set
		// is a setting of its own.
		return strings.Contains(section, ".sets.")
	case "type":
		// The schema has a default for each type, so there isn't one default.
		_, kind := splitLast(section)

		// The Community Edition has only the one, and calls it mem.
		return (kind == "index-type" || kind == "sindex-type") && (value == "shmem" || community)
	case "prefer-uniform-balance", "tls-refresh-period":
		// Enterprise Edition only: the Community Edition reports them as off.
		return community
	default:
		return false
	}
}

// setsNothing is whether key is a section that is there but empty, in one of the
// two configs. An empty security section turns security on, so that one only sets
// nothing if the other config has a security section as well.
func setsNothing(key string, value any, other map[string]any) bool {
	if value == nil {
		return true
	}

	if section, ok := value.(asConf.Conf); !ok || len(section) != 0 {
		return false
	}

	if key != "security" && key != "security.ldap" {
		return true
	}

	for k := range other {
		if k == key || strings.HasPrefix(k, key+".") {
			return true
		}
	}

	return false
}

// alignLogging makes the logging contexts of both configs comparable. The server
// reports a level for each context. In a file, the level can also come from the
// "any" context, or be the default.
func alignLogging(file, server, all map[string]any) {
	for key := range all {
		if sink, name := splitLast(key); name == "name" && strings.HasPrefix(sink, "logging.") {
			if _, ok := file[key]; ok {
				alignSink(file, server, all, sink+".")
			}
		}
	}
}

func alignSink(file, server, all map[string]any, sink string) {
	const defaultLevel = "critical"

	anyLevel, hasAny := file[sink+"any"]
	if !hasAny {
		anyLevel = defaultLevel
	}

	// The contexts that the file doesn't name, and those of them that have
	// another level than the file gives them, by that level.
	unnamed := 0
	changed := map[string][]string{}

	for key, level := range all {
		_, name := splitLast(key)
		if !strings.HasPrefix(key, sink) || !isLoggingContext(name, level) {
			continue
		}

		if _, ok := file[key]; ok {
			server[key] = level
			continue
		}

		delete(server, key)

		unnamed++

		if !isValidLoggingEnumCompare(anyLevel, level) {
			changed[fmt.Sprint(level)] = append(changed[fmt.Sprint(level)], key)
		}
	}

	// GenerateConf makes up an "any" from the level that most contexts have.
	delete(server, sink+"any")

	if hasAny {
		server[sink+"any"] = anyLevel
	}

	for level, keys := range changed {
		if len(keys) == unnamed && unnamed > 1 {
			keys = []string{sink + "any"}
		}

		for _, key := range keys {
			file[key], server[key] = anyLevel, level
		}
	}
}

// isLoggingContext is whether a setting of a log sink is the level of a context.
func isLoggingContext(name string, value any) bool {
	switch name {
	case "facility", "path", "tag":
		return false
	default:
		return isValidLoggingEnumCompare(value, value)
	}
}

// alignSeeds makes the heartbeat seeds of both configs comparable. The server
// drops a seed when it finds that the seed is itself, and their order means
// nothing.
func alignSeeds(file, server map[string]any, srv *serverInfo, name, portName string) {
	key := heartbeatPrefix + name

	fileSeeds, serverSeeds := asStrings(file[key]), asStrings(server[key])
	if len(fileSeeds) == 0 {
		return
	}

	port := fmt.Sprint(srv.all[heartbeatPrefix+portName])

	fileSeeds = slices.DeleteFunc(slices.Clone(fileSeeds), func(seed string) bool {
		return !slices.Contains(serverSeeds, seed) && srv.isSelf(seed, port)
	})

	if len(fileSeeds) == 0 {
		delete(file, key)
		return
	}

	file[key] = fileSeeds

	if slices.Equal(slices.Sorted(slices.Values(fileSeeds)), slices.Sorted(slices.Values(serverSeeds))) {
		server[key] = fileSeeds
	}
}

// isSelf is whether seed, as "host:port", is the server's own heartbeat address.
func (s *serverInfo) isSelf(seed, heartbeatPort string) bool {
	host, port, ok := splitHostPort(seed)
	if !ok || port != heartbeatPort {
		return false
	}

	if s.hasAddress(host) {
		return true
	}

	return net.ParseIP(host) == nil && slices.ContainsFunc(s.lookup(host), s.hasAddress)
}

func (s *serverInfo) hasAddress(host string) bool {
	ip := net.ParseIP(host)
	if host == "localhost" || (ip != nil && ip.IsLoopback()) {
		return true
	}

	same := func(other string) bool {
		return strings.EqualFold(host, other) || (ip != nil && ip.Equal(net.ParseIP(other)))
	}

	if slices.ContainsFunc(s.hosts, same) {
		return true
	}

	for _, name := range []string{"addresses", "tls-addresses"} {
		if slices.ContainsFunc(asStrings(s.all[heartbeatPrefix+name]), same) {
			return true
		}
	}

	return false
}

func lookupHost(host string) []string {
	ctx, cancel := context.WithTimeout(context.Background(), resolveTimeout)
	defer cancel()

	addresses, err := net.DefaultResolver.LookupHost(ctx, host)
	if err != nil {
		logger.Debugf("Unable to resolve heartbeat seed %s: %v", host, err)
	}

	return addresses
}

// splitHostPort splits "host:port", and returns whether address is one. An IPv6
// host can be without brackets.
func splitHostPort(address string) (string, string, bool) {
	i := strings.LastIndex(address, ":")
	if i <= 0 {
		return "", "", false
	}

	host, port := strings.Trim(address[:i], "[]"), address[i+1:]
	if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		return "", "", false
	}

	return host, port, true
}

// splitLast splits a flat key into its section and the last part of it.
func splitLast(key string) (string, string) {
	parts := asConf.SplitKey(mgmtLibLogger, key, ".")
	if len(parts) == 0 {
		return "", key
	}

	name := parts[len(parts)-1]

	return strings.TrimSuffix(strings.TrimSuffix(key, name), "."), name
}

// sameValue compares a value read from a file with one reported by the server,
// whose types can differ.
func sameValue(a, b any) bool {
	return slices.Equal(asStrings(a), asStrings(b))
}

func asStrings(value any) []string {
	switch v := value.(type) {
	case nil:
		return nil
	case []string:
		return v
	case []any:
		res := make([]string, len(v))
		for i := range v {
			res[i] = fmt.Sprint(v[i])
		}

		return res
	default:
		return []string{fmt.Sprint(v)}
	}
}
