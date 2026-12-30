// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

package edit

import (
	"slices"
	"strings"
)

// defaultIndent is that of the files that asconfig writes.
const defaultIndent = "    "

// text is a file as lines, which keep what they end with.
type text struct {
	lines []string
	end   string // the end of a line, "\n" or "\r\n"
}

func newText(src []byte) *text {
	res := &text{lines: strings.SplitAfter(string(src), "\n"), end: "\n"}

	// After the last line's end.
	if last := len(res.lines) - 1; res.lines[last] == "" {
		res.lines = res.lines[:last]
	}

	if len(res.lines) > 0 && strings.HasSuffix(res.lines[0], "\r\n") {
		res.end = "\r\n"
	}

	return res
}

func (t *text) bytes() []byte { return []byte(strings.Join(t.lines, "")) }

// replace replaces a part of a line.
func (t *text) replace(line, start, end int, with string) {
	t.lines[line] = t.lines[line][:start] + with + t.lines[line][end:]
}

// insert adds lines, which have no ends, before the line with the given index.
func (t *text) insert(at int, lines ...string) {
	// The file's last line may not have an end.
	if at > 0 && !strings.HasSuffix(t.lines[at-1], "\n") {
		t.lines[at-1] += t.end
	}

	added := make([]string, 0, len(lines))
	for _, line := range lines {
		added = append(added, line+t.end)
	}

	t.lines = slices.Insert(t.lines, at, added...)
}

func indentOf(line string) string {
	return line[:len(line)-len(strings.TrimLeft(line, " \t"))]
}
