// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

package upgrade

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// tls13Exclusion is a TLS 1.3 suite with a sign in a list of ciphers.
var tls13Exclusion = regexp.MustCompile(`(^|[:, ])[!+-]TLS_`)

// notAFile is the start of a value that the server doesn't read from a file.
var notAFile = regexp.MustCompile(`^(env|env-b64|secrets|vault):`)

// addRulesWithoutSchema adds what the newer version doesn't start with, and the schemas
// don't have. These are checks that the server makes after it has read the file
// (cf_crash_nostack in cfg.c, and in tls_ee.c of the Enterprise Edition).
func (r *reporter) addRulesWithoutSchema() {
	if r.crosses(version700) {
		r.addClusterName()
		r.addFlashIndex()
	}

	if r.crosses(version710) {
		r.addCommitToDevice()
	}

	r.addTLS()
}

func (r *reporter) addClusterName() {
	const longest = 63

	for _, s := range r.config.at("service") {
		if name, _ := s.values["cluster-name"].(string); len(name) > longest {
			r.addTo(&r.report.Refused, Item{
				Path: s.shown + ".cluster-name",
				Text: []string{fmt.Sprintf("It has %d bytes. The most is %d from 7.0.0 on.", len(name), longest)},
				Link: url(guide700),
			})
		}
	}
}

// addFlashIndex adds an index on flash of a namespace whose data isn't on devices.
func (r *reporter) addFlashIndex() {
	for _, s := range r.config.at(namespaces + ".index-type") {
		if s.kind != typeFlash || !inMemory(s) {
			continue
		}

		r.addTo(&r.report.Refused, Item{
			Path:  s.shown,
			Value: s.kind,
			Text: []string{
				"From 7.0.0 on, index-type flash is only for storage-engine device. Decide: with the data in " +
					"memory, the index has to be in memory too, which is index-type shmem and needs 64 bytes for each record. " +
					"Or keep the index, and have the data on the device only.",
			},
			Link: url("release/7-0/"),
		})
	}
}

func (r *reporter) addCommitToDevice() {
	for _, namespace := range r.config.at(namespaces) {
		storage := storageOf(namespace)
		if memoryOnly(namespace) && storage.values["commit-to-device"] == true {
			r.addTo(&r.report.Refused, Item{
				Path:  r.shown(storage, "commit-to-device"),
				Value: "true",
				Text:  []string{"Remove it. From 7.1.0 on, it is only for a namespace with devices or files."},
				Link:  url("release/7-1/"),
			})
		}
	}
}

func (r *reporter) addTLS() {
	for _, s := range r.config.at("network.tls") {
		if hasCert, hasKey := s.isSet("cert-file"), s.isSet("key-file"); r.crosses(version710) && hasCert != hasKey {
			missing, other := "key-file", "cert-file"
			if hasKey {
				missing, other = other, missing
			}

			r.addTo(&r.report.Refused, Item{
				Path: r.shown(s, missing),
				Text: []string{
					"It isn't set. From 7.1.0 on, a tls section with " + other + " needs it. Set it, or remove " +
						other + ".",
				},
			})
		}

		// The last hotfixes of 7.1 to 8.0 have this too.
		for _, name := range []string{"ca-file", "ca-path"} {
			if text, _ := s.values[name].(string); notAFile.MatchString(text) && older(r.from.Version, version812) &&
				!older(r.to.Version, version710) {
				r.addTo(&r.report.Refused, Item{
					Path: r.shown(s, name),
					Text: []string{
						"It has to be the name of a file, and can't come from the environment, Vault or Secret Agent " +
							"any more. This is from 7.1.0.23, 7.2.0.17, 8.0.0.15 and 8.1.2.0 on.",
					},
					Link: url("release/8-1-2/"),
				})
			}
		}

		if suites, _ := s.values["cipher-suite"].(string); r.crosses(version821) && tls13Exclusion.MatchString(suites) {
			r.addTo(&r.report.Refused, Item{
				Path: s.shown + ".cipher-suite",
				Text: []string{
					"Remove the names of TLS 1.3 suites, which start with TLS_, that have a !, - or + before them. " +
						"The server doesn't start with one from 8.2.1 on.",
				},
				Link: url("release/8-2-1/"),
			})
		}
	}
}

const (
	networkService   = "network.service"
	networkFabric    = "network.fabric"
	networkHeartbeat = "network.heartbeat"

	addresses    = "addresses"
	tlsAddresses = "tls-addresses"
	portKey      = "port"
	tlsPortKey   = "tls-port"
)

// isAny returns whether a port listens on every address of the host.
func isAny(list []string) bool {
	return len(list) == 0 || slices.ContainsFunc(list, func(address string) bool {
		return address == "any" || address == "0.0.0.0" || address == "::"
	})
}

// addBindAddresses adds the ports that listen on other addresses from 8.1.0 on.
func (r *reporter) addBindAddresses() {
	for _, path := range []string{networkService, networkFabric, networkHeartbeat} {
		for _, s := range r.config.at(path) {
			r.addBindAddress(s, portKey, addresses, tlsAddresses)
			r.addBindAddress(s, tlsPortKey, tlsAddresses, addresses)
		}
	}
}

// addBindAddress adds a port that has no address of its own. Before 8.1.0, it took that
// of the other port of its section.
func (r *reporter) addBindAddress(s *section, port, own, other string) {
	if number, _ := s.number(port); number == 0 || s.isSet(own) {
		return
	}

	before, after := s.texts(other), []string(nil)

	// It has fabric's address since 8.1.0.
	if s.path == networkHeartbeat && port == portKey {
		for _, fabric := range r.config.at(networkFabric) {
			after = fabric.texts(addresses)
		}
	}

	if isAny(before) && isAny(after) || slices.Equal(before, after) {
		return
	}

	r.addTo(&r.report.Changed, Item{
		Path: r.shown(s, own),
		Text: []string{fmt.Sprintf("It isn't set. Before, %s listened on %s. From 8.1.0 on, it listens on %s. "+
			"Set it to keep what it was.", port, r.listens(before, other), listensNow(after))},
		Link: url("release/8-1-0/"),
	})
}

func (r *reporter) listens(list []string, name string) string {
	if isAny(list) {
		return "every address of the host"
	}

	return "what " + r.shownName(name) + " has"
}

func listensNow(fabric []string) string {
	if isAny(fabric) {
		return "every address of the host"
	}

	return "the address of fabric"
}

// forClients returns the addresses that a service gives to clients if it has no access
// addresses: those that it listens on, other than any and the host's own.
func forClients(list []string) []string {
	return slices.DeleteFunc(slices.Clone(list), func(address string) bool {
		return isAny([]string{address}) || address == "::1" || address == "localhost" ||
			strings.HasPrefix(address, "127.")
	})
}

// access is where the addresses for clients are, for those with or without TLS.
type access struct{ own, bind, who string }

// addAccessAddresses adds the addresses that a service gave to clients with TLS and to
// those without, before 8.1.0, if only one of them had any.
func (r *reporter) addAccessAddresses() {
	for _, s := range r.config.at(networkService) {
		plainPort, _ := s.number(portKey)
		if tlsPort, _ := s.number(tlsPortKey); plainPort == 0 || tlsPort == 0 {
			continue
		}

		r.addAccessAddress(s, access{"access-addresses", addresses, "without TLS"},
			access{"tls-access-addresses", tlsAddresses, "with TLS"})
		r.addAccessAddress(s, access{"alternate-access-addresses", "", "without TLS"},
			access{"tls-alternate-access-addresses", "", "with TLS"})
	}
}

func (r *reporter) addAccessAddress(s *section, plain, tls access) {
	has := func(a access) bool { return s.isSet(a.own) || len(forClients(s.texts(a.bind))) > 0 }
	if has(plain) == has(tls) {
		return
	}

	missing, other := tls, plain
	if has(tls) {
		missing, other = plain, tls
	}

	from := other.own
	if !s.isSet(from) {
		// To set the address to listen on, as reported, is enough.
		if !s.isSet(missing.bind) {
			return
		}

		from = other.bind
	}

	r.addTo(&r.report.Changed, Item{
		Path: r.shown(s, missing.own),
		Text: []string{fmt.Sprintf("It isn't set. Before, clients %s got the same addresses as the others, from %s. "+
			"From 8.1.0 on, they don't. Set it if they need them.", missing.who, r.shownName(from))},
		Link: url("release/8-1-0/"),
	})
}
