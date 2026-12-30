// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	lib "github.com/aerospike/aerospike-management-lib"
	asConf "github.com/aerospike/aerospike-management-lib/asconfig"
	"github.com/spf13/cobra"

	"github.com/aerospike/asconfig/param"
)

// firstDocumentedVersion is the first one that the documentation's text describes
// without differences that matter. From 7.1.0 on, the server has semantic versions.
const firstDocumentedVersion = "7.1.0"

var errUnknownParameter = errors.New("unknown parameter")

func newListParametersCmd() *cobra.Command {
	res := &cobra.Command{
		Use:   "parameters [flags] [name]",
		Short: "Show where a configuration parameter belongs.",
		Long: `Show the sections of the Aerospike configuration that a parameter belongs in.
Without a name, every parameter is listed. The name can be a path too, such as network.service.port.

With --verbose, each parameter has its type, default and range, what it is for, and a link to its
entry in the configuration reference.`,
		Example: `  asconfig list parameters sindex-builder-threads
  asconfig list parameters flush-size --aerospike-version 8.2.1 --verbose`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			logger.Debug("Running list parameters command")

			var name string
			if len(args) > 0 {
				name = args[0]
			}

			return runListParameters(cmd, name)
		},
	}

	res.Flags().StringP("aerospike-version", "a", "",
		"Aerospike server version that has the parameter. Ex: 8.2.1.\n"+
			"The first 3 digits of the Aerospike version number are required.\n"+
			"The default is the newest version that asconfig knows.")
	res.Flags().BoolP("verbose", "v", false, "Describe each parameter, with a link to its documentation")
	res.Version = VERSION

	return res
}

func runListParameters(cmd *cobra.Command, name string) error {
	version, err := cmd.Flags().GetString("aerospike-version")
	if err != nil {
		return err
	}

	verbose, err := cmd.Flags().GetBool("verbose")
	if err != nil {
		return err
	}

	schemas, err := param.NewSchemas()
	if err != nil {
		return err
	}

	if version == "" {
		version = schemas.Newest()
		logger.Debugf("Using the newest version, %s", version)
	}

	catalog, err := getCatalog(schemas, version)
	if err != nil {
		return err
	}

	params := catalog.All()

	if name != "" {
		if params = catalog.Find(name); len(params) == 0 {
			return unknownParameter(catalog, name, schemas.Explain(catalog, name))
		}
	}

	if !verbose {
		for _, p := range params {
			fmt.Fprintln(cmd.OutOrStdout(), p.Path)
		}

		return nil
	}

	return describeParameters(cmd, catalog, params)
}

func getCatalog(schemas *param.Schemas, version string) (*param.Catalog, error) {
	catalog, err := schemas.Catalog(version)
	if errors.Is(err, param.ErrUnsupportedVersion) {
		return nil, fmt.Errorf("%w: see 'asconfig list versions'", err)
	}

	if err != nil {
		return nil, errors.Join(errInvalidAerospikeVersion, err)
	}

	return catalog, nil
}

// unknownParameter returns the error for a name that isn't a parameter, with a hint
// if there is one.
func unknownParameter(catalog *param.Catalog, name, hint string) error {
	err := fmt.Errorf("%w in version %s: %s", errUnknownParameter, catalog.Version, name)
	if hint != "" {
		err = fmt.Errorf("%w: %s", err, hint)
	}

	return err
}

func describeParameters(cmd *cobra.Command, catalog *param.Catalog, params []*param.Param) error {
	var text strings.Builder

	fmt.Fprintf(&text, "Aerospike server version: %s\n", catalog.Version)

	if cmp, err := lib.CompareVersions(catalog.Version, firstDocumentedVersion); err == nil && cmp < 0 {
		text.WriteString("The descriptions are those of the current release.\n")
	}

	for _, p := range params {
		if err := describeParameter(&text, catalog, p); err != nil {
			return err
		}
	}

	fmt.Fprint(cmd.OutOrStdout(), text.String())

	return nil
}

func describeParameter(text *strings.Builder, catalog *param.Catalog, p *param.Param) error {
	const prefix = "     → "

	fmt.Fprintf(text, "\n%s\n%sIn a .conf file: %s\n", p.Path, prefix, confPlace(catalog, p))

	for _, variant := range p.Variants {
		linePrefix := prefix

		// The types differ in what they accept.
		if len(p.Variants) > 1 {
			fmt.Fprintf(text, "%sFor type %s:\n", prefix, strings.Join(variant.Types, ", "))

			linePrefix = prefix + "  "
		}

		for _, line := range describeSchema(variant.Schema) {
			text.WriteString(linePrefix + line + "\n")
		}
	}

	doc, ok, err := p.Doc()
	if err != nil || !ok {
		return err
	}

	if doc.Summary != "" {
		text.WriteString(prefix + doc.Summary + "\n")
	}

	text.WriteString(prefix + doc.URL() + "\n")

	return nil
}

// confPlace returns the sections that lead to the parameter, and its name, as they
// are in a conf file.
func confPlace(catalog *param.Catalog, p *param.Param) string {
	var (
		path string
		res  []string
	)

	for part := range strings.SplitSeq(p.Section(), ".") {
		path = strings.TrimPrefix(path+"."+part, ".")
		kind, _ := catalog.SectionKind(path)

		switch {
		case path == loggingSection:
			res = append(res, loggingSection, "<log>")
		case kind == param.Named:
			res = append(res, asConf.SingularOf(part)+" <name>")
		case kind == param.Typed:
			res = append(res, part+" "+strings.Join(p.Types(), "|"))
		default:
			res = append(res, part)
		}
	}

	name := asConf.SingularOf(p.Name())
	if p.Section() == loggingSection && !loggingSettings[name] {
		name = "context " + name
	}

	return strings.Join(append(res, name), " { ")
}

const loggingSection = "logging"

// loggingSettings are the names in a logging section that aren't a module that logs.
var loggingSettings = map[string]bool{"facility": true, "path": true, "tag": true}

// describeSchema returns what a parameter accepts, a line for each thing.
func describeSchema(schema map[string]any) []string {
	var res []string

	add := func(name string, value any) {
		if text := formatSchemaValue(value); text != "" {
			res = append(res, name+": "+text)
		}
	}

	add("Type", schemaType(schema))
	add("Default", schema["default"])

	least, hasLeast := schema["minimum"]
	most, hasMost := schema["maximum"]

	switch {
	case hasLeast && hasMost:
		res = append(res, fmt.Sprintf("Range: %v to %v", least, most))
	case hasLeast:
		add("Minimum", least)
	case hasMost:
		add("Maximum", most)
	}

	add(allowedValuesText, schema["enum"])
	add("Dynamic", schema["dynamic"])
	add(enterpriseOnlyText, schema["enterpriseOnly"])

	return res
}

func schemaType(schema map[string]any) string {
	if name, ok := schema["type"].(string); ok {
		return name
	}

	var types []string

	variants, _ := schema["oneOf"].([]any)
	for _, v := range variants {
		if variant, ok := v.(map[string]any); ok {
			if name, isText := variant["type"].(string); isText {
				types = append(types, name)
			}
		}
	}

	return strings.Join(types, " or ")
}

func formatSchemaValue(value any) string {
	switch v := value.(type) {
	case json.Number:
		return v.String()
	case []any:
		texts := make([]string, 0, len(v))
		for _, item := range v {
			texts = append(texts, formatSchemaValue(item))
		}

		return strings.Join(texts, ", ")
	default:
		return formatValue(value)
	}
}
