// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

package conf

import (
	"strconv"
	"strings"

	"github.com/aerospike/aerospike-management-lib/asconfig"

	"github.com/aerospike/asconfig/param"
)

const (
	notAllowedType = "additional_property_not_allowed"
	rootContext    = "(root)"
)

// addHints adds a hint to each error about a parameter or a section that isn't
// allowed where it is. The errors still have the contexts that the validation gave
// them.
func (cv *ConfigValidator) addHints(verrs VErrSlice, config map[string]any) {
	var (
		schemas *param.Schemas
		catalog *param.Catalog
	)

	for i, verr := range verrs {
		name, ok := notAllowedName(verr)
		if !ok {
			continue
		}

		if schemas == nil {
			var err error
			if schemas, err = param.NewSchemas(); err != nil {
				cv.mgmtLogger.V(1).Info("No hints for the validation errors", "err", err)
				return
			}

			if catalog, err = schemas.Catalog(cv.version); err != nil {
				cv.mgmtLogger.V(1).Info("No hints for the validation errors", "err", err)
				return
			}
		}

		place := param.Place{InConf: cv.format == asconfig.AeroConfig}
		place.Section, place.Type = sectionAt(config, verr.Context)
		verrs[i].Hint = schemas.Hint(catalog, place, name)
	}
}

// notAllowedName returns the name that the error is about. Only the description has
// it.
func notAllowedName(verr ValidationError) (string, bool) {
	if verr.ErrType != notAllowedType {
		return "", false
	}

	name, hasPrefix := strings.CutPrefix(verr.Description, "Additional property ")
	name, hasSuffix := strings.CutSuffix(name, " is not allowed")

	return name, hasPrefix && hasSuffix
}

// sectionAt returns the path in the schemas of the section with the given context,
// such as (root).namespaces.0.storage-engine, and its type if it is a typed one.
func sectionAt(config map[string]any, context string) (string, string) {
	var (
		path []string
		node any = config
	)

	for part := range strings.SplitSeq(context, ".") {
		if part == rootContext {
			continue
		}

		if index, err := strconv.Atoi(part); err == nil {
			list, _ := node.([]any)
			if index < 0 || index >= len(list) {
				return strings.Join(path, "."), ""
			}

			node = list[index]

			continue
		}

		section, _ := node.(map[string]any)
		node = section[part]

		path = append(path, part)
	}

	section, _ := node.(map[string]any)
	sectionType, _ := section["type"].(string)

	return strings.Join(path, "."), sectionType
}
