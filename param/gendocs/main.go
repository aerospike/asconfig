// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

// Command gendocs makes param/docs.json from the source of the configuration
// reference, which has a YAML file for each parameter. Use 'make param-docs'.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/aerospike/aerospike-management-lib/asconfig"
	"gopkg.in/yaml.v3"

	"github.com/aerospike/asconfig/param"
)

const outputPermissions = 0o644

var errNoEntries = errors.New("no parameters found")

// entry is what is used of a parameter's YAML file.
type entry struct {
	Name        string `yaml:"name"`
	Anchor      string `yaml:"anchor"`
	Context     string `yaml:"context"`
	Subcontext  string `yaml:"subcontext"`
	Description string `yaml:"description"`
}

func main() {
	source := flag.String("source", "", "the directory with the reference's YAML files")
	output := flag.String("output", "param/docs.json", "the file to write")
	flag.Parse()

	if err := run(*source, *output); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(source, output string) error {
	entries, err := readEntries(source)
	if err != nil {
		return err
	}

	schemas, err := param.NewSchemas()
	if err != nil {
		return err
	}

	docs, missing := map[string]param.Doc{}, []string{}

	for _, version := range schemas.Versions() {
		catalog, errCatalog := schemas.Catalog(version)
		if errCatalog != nil {
			return errCatalog
		}

		for _, p := range catalog.All() {
			if e := find(entries, p.Path); e != nil {
				docs[p.Path] = param.Doc{Anchor: e.Anchor, Summary: summary(e.Description)}
			} else if version == schemas.Newest() && !strings.HasPrefix(p.Path, "logging.") {
				missing = append(missing, p.Path)
			}
		}
	}

	var text bytes.Buffer

	encoder := json.NewEncoder(&text)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")

	if err = encoder.Encode(docs); err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr, "%d parameters. In %s, without an entry in the reference: %s\n",
		len(docs), schemas.Newest(), strings.Join(missing, ", "))

	return os.WriteFile(output, text.Bytes(), outputPermissions)
}

func readEntries(source string) ([]entry, error) {
	var res []entry

	err := filepath.WalkDir(source, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Ext(path) != ".yaml" {
			return err
		}

		text, err := os.ReadFile(path) //nolint:gosec // A developer's own checkout.
		if err != nil {
			return err
		}

		var e entry
		if err = yaml.Unmarshal(text, &e); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}

		res = append(res, e)

		return nil
	})
	if err != nil {
		return nil, err
	}

	if len(res) == 0 {
		return nil, fmt.Errorf("%w in %q", errNoEntries, source)
	}

	return res, nil
}

// find returns the entry of the parameter at path, or nil. Those with the same name
// differ in their subcontext, such as "service, fabric, heartbeat" or
// "storage-engine device". One for other subcontexts than the parameter's is not
// its documentation.
func find(entries []entry, path string) *entry {
	parts := strings.Split(path, ".")
	for i := range parts {
		parts[i] = asconfig.SingularOf(parts[i])
	}

	context, name, subsections := parts[0], parts[len(parts)-1], []string{}
	if len(parts) > 1 {
		subsections = parts[1 : len(parts)-1]
	}

	var (
		res  *entry
		best int
	)

	for i, e := range entries {
		if e.Context != context || asconfig.SingularOf(e.Name) != name {
			continue
		}

		if score := match(e, subsections); score > best {
			res, best = &entries[i], score
		}
	}

	return res
}

// match returns 0 if the entry is for other subcontexts, and otherwise how well it
// fits.
func match(e entry, subsections []string) int {
	const possible, exact = 1, 2

	words := strings.FieldsFunc(e.Subcontext, func(r rune) bool { return strings.ContainsRune(" ,/", r) })
	words = slices.DeleteFunc(words, func(word string) bool { return word == e.Context })

	switch {
	case len(words) == 0 && len(subsections) == 0:
		return exact
	case len(words) == 0 || len(subsections) == 0:
		return possible
	case slices.ContainsFunc(subsections, func(s string) bool { return slices.Contains(words, s) }):
		return exact
	default:
		return 0
	}
}

var (
	paragraphEnd = regexp.MustCompile(`\n\s*\n|<br\s*/?>|\n\s*:::`)
	listItem     = regexp.MustCompile(`(^|\n)\s*[-*] `)
	markdownLink = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	htmlTag      = regexp.MustCompile(`</?(a|b|i|p|em|strong|code|span|sub|sup|ul|li)(\s[^>]*)?/?>`)
	// Not a summary: only the values, or a note about the name.
	noSummary = regexp.MustCompile(
		`^(Allowable range|Allowed values|Options|Values?|Default)( are)?:[^.]*\.?$|^Note\b|` +
			`^(true|false|any|user-defined):`)
	sentenceEnd = regexp.MustCompile(`[.!?]\s+`)
	example     = regexp.MustCompile(`^(For example|Example|E\.g\.)`)
)

// summary returns the first paragraph of a description as plain text, without
// examples. A paragraph with only the range or the options is left out, since the
// schema has them.
func summary(description string) string {
	for _, paragraph := range paragraphEnd.Split(strings.TrimSpace(description), -1) {
		// Up to the start of a list.
		text := listItem.Split(paragraph, -1)[0]
		text = markdownLink.ReplaceAllString(text, "$1")
		text = htmlTag.ReplaceAllString(text, "")
		text = strings.NewReplacer("`", "", "*", "", `\`, "").Replace(text)
		text = strings.Join(strings.Fields(text), " ")

		if strings.HasPrefix(text, ":::") || noSummary.MatchString(text) {
			continue
		}

		if text = keepSentences(text); text != "" {
			return text
		}
	}

	return ""
}

// keepSentences leaves out examples and what would make the text too long.
func keepSentences(text string) string {
	const maxLength = 400

	var res string

	for _, sentence := range sentences(text) {
		if example.MatchString(sentence) {
			continue
		}

		// It introduces a list, which is left out.
		if intro, ok := strings.CutSuffix(sentence, ":"); ok {
			if res != "" {
				continue
			}

			sentence = intro + "."
		}

		if res != "" && len(res)+len(sentence) > maxLength {
			break
		}

		res = strings.TrimSpace(res + " " + sentence)
	}

	return res
}

func sentences(text string) []string {
	var res []string

	start := 0

	for _, end := range sentenceEnd.FindAllStringIndex(text, -1) {
		// Not a sentence's end: "e.g. a file" or "vs. the".
		if next := text[end[1]]; next >= 'a' && next <= 'z' {
			continue
		}

		res = append(res, strings.TrimSpace(text[start:end[1]]))
		start = end[1]
	}

	return append(res, strings.TrimSpace(text[start:]))
}
