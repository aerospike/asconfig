// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

package upgrade

import (
	"fmt"
	"strings"
)

const detailPrefix = "     → "

// String returns the report as text.
func (r *Report) String() string {
	var res strings.Builder

	fmt.Fprintf(&res, "Upgrade from %s to %s\n", r.From, r.To)

	sections := []struct {
		title, none string
		items       []Item
	}{
		{"TO CHANGE: not valid for " + r.To, "Nothing has to change in the file.", r.Refused},
		{"OTHER BEHAVIOR: these have no error", "", r.Changed},
		{"DEPRECATED: the server accepts these, with a warning", "", r.Deprecated},
		{"BEFORE THE UPGRADE: not in the file", "", r.Tasks},
	}

	for _, section := range sections {
		if len(section.items) == 0 {
			if section.none != "" {
				res.WriteString("\n" + section.none + "\n")
			}

			continue
		}

		fmt.Fprintf(&res, "\n%s (%d)\n", section.title, len(section.items))

		for _, item := range section.items {
			res.WriteString("\n" + item.String())
		}
	}

	return res.String()
}

// String returns the item as text, with a line for each thing to know.
func (i Item) String() string {
	lines := i.Text
	first := strings.TrimSpace(i.Path + " " + i.Value)

	if first == "" {
		first, lines = i.Text[0], i.Text[1:]
	}

	var res strings.Builder

	res.WriteString("  " + first + "\n")

	for _, line := range lines {
		res.WriteString(detailPrefix + line + "\n")
	}

	if i.Link != "" {
		res.WriteString(detailPrefix + i.Link + "\n")
	}

	return res.String()
}
