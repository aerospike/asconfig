// Copyright 2025 Aerospike
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/aerospike/asconfig/param"
)

// DiffOptions stores display configuration options.
type DiffOptions struct {
	Verbose        bool
	FilterSections map[string]struct{}
}

// Schema field constants.
const (
	propertiesField  = "properties"
	itemsField       = "items"
	descriptionField = "description"
)

const (
	// minBoxWidth defines the minimum width for the section box.
	minBoxWidth = 50

	// compactStringEllipsisLimit defines the maximum string length before truncation in compact mode.
	// Set to 50 characters to balance readability with terminal width constraints.
	compactStringEllipsisLimit = 50
)

// Display constants.
const (
	// Configuration headers.
	removedConfigHeader  = "REMOVED CONFIGURATIONS"
	newConfigHeader      = "NEW CONFIGURATIONS"
	modifiedConfigHeader = "MODIFIED CONFIGURATIONS"

	// Icons and prefixes.
	iconRemoval        = "❌"
	iconAddition       = "✅"
	iconModification   = "🔄"
	removalPrefix      = "-"
	additionPrefix     = "+"
	modificationPrefix = "~"

	// Business logic constants.
	defaultSectionName = "general"
	enterpriseOnlyText = "Enterprise Edition Only"
	allowedValuesText  = "Allowed values"
	booleanYesText     = "Yes"
	booleanNoText      = "No"
)

// ChangeSummary groups changes by section and type.
type ChangeSummary struct {
	Sections          map[string]SectionChanges
	AvailableSections []string
	TotalChanges      int
	TotalAdditions    int
	TotalRemovals     int
	TotalModified     int
	LowerVersion      string
	UpperVersion      string
}

// SectionChanges groups changes by operation type.
type SectionChanges struct {
	Additions     []param.Change
	Removals      []param.Change
	Modifications []param.Change
}

// compareVersions compares the parameters of two versions and returns a summary of
// the changes.
func compareVersions(lower, upper *param.Catalog) ChangeSummary {
	changes := param.Compare(lower, upper)

	summary := ChangeSummary{
		Sections:     make(map[string]SectionChanges),
		LowerVersion: lower.Version,
		UpperVersion: upper.Version,
		TotalChanges: len(changes),
	}

	for _, change := range changes {
		// The path is empty for a change of the whole file.
		section, _, _ := strings.Cut(change.Path, ".")
		if section == "" {
			section = defaultSectionName
		}

		sectionChanges := summary.Sections[section]

		switch {
		case change.Added():
			sectionChanges.Additions = append(sectionChanges.Additions, change)
			summary.TotalAdditions++
		case change.Removed():
			sectionChanges.Removals = append(sectionChanges.Removals, change)
			summary.TotalRemovals++
		default:
			sectionChanges.Modifications = append(sectionChanges.Modifications, change)
			summary.TotalModified++
		}

		summary.Sections[section] = sectionChanges
	}

	// Sections without changes are available too.
	available := append(lower.TopSections(), upper.TopSections()...)
	for section := range summary.Sections {
		available = append(available, section)
	}

	slices.Sort(available)
	summary.AvailableSections = slices.Compact(available)

	return summary
}

// validateFilterSections validates that the provided filter sections exist in the available sections.
func validateFilterSections(filterSections map[string]struct{}, availableSections []string) error {
	var invalidSections []string

	availableLookup := make(map[string]struct{}, len(availableSections))
	for _, section := range availableSections {
		availableLookup[section] = struct{}{}
	}

	// Collect all available section names
	validSections := make([]string, len(availableSections))
	copy(validSections, availableSections)

	// Check each filter section
	for filterSection := range filterSections {
		if _, exists := availableLookup[filterSection]; !exists {
			invalidSections = append(invalidSections, filterSection)
		}
	}

	// If there are invalid sections, return an error with helpful information
	if len(invalidSections) > 0 {
		sort.Strings(invalidSections)
		return fmt.Errorf(
			"invalid filter section(s): %s. Available sections: %s",
			strings.Join(invalidSections, ", "),
			strings.Join(validSections, ", "),
		)
	}

	return nil
}

// ============================================================================
// FORMATTING FUNCTIONS (Pure functions that return strings)
// ============================================================================

const (
	detailPrefix = "     → "
	notSetText   = "not set"
)

// formatChange formats a change. Verbose output has a line for each detail.
func formatChange(change param.Change, verbose bool) string {
	name := changeName(change)

	switch {
	case change.Added() && verbose:
		return fmt.Sprintf("  %s %s\n%s", iconAddition, name, formatNew(change, detailPrefix))
	case change.Added():
		return fmt.Sprintf("%s %s %s\n", additionPrefix, name, summarizeNew(change))
	case change.Removed() && verbose:
		return fmt.Sprintf("  %s %s\n", iconRemoval, name)
	case change.Removed():
		return fmt.Sprintf("%s %s (removed)\n", removalPrefix, name)
	case verbose:
		var result strings.Builder
		fmt.Fprintf(&result, "  %s %s\n", iconModification, name)

		for _, setting := range change.Settings {
			result.WriteString(detailPrefix + formatSetting(setting) + "\n")
		}

		result.WriteString(formatWithin(change, detailPrefix))

		return result.String()
	default:
		return fmt.Sprintf("%s %s (%s)\n", modificationPrefix, name, summarizeSettings(change.Settings))
	}
}

// changeName returns the path, and the types of its section that changed.
func changeName(change param.Change) string {
	name := change.Path
	if name == "" {
		name = "configuration file"
	}

	if len(change.Types) > 0 {
		name += " for " + strings.Join(change.Types, ", ")
	}

	return name
}

// formatNew formats what a new parameter accepts, or what is in a new section.
func formatNew(change param.Change, prefix string) string {
	if !change.Section {
		return formatDetails(change.New, prefix)
	}

	var result strings.Builder

	if needs, ok := change.New[param.NeedsOneOf]; ok {
		fmt.Fprintf(&result, "%s%s: %v\n", prefix, formatKeyName(param.NeedsOneOf), needs)
	}

	for _, name := range []string{param.Required, "enterpriseOnly"} {
		if value, ok := change.New[name]; ok {
			fmt.Fprintf(&result, "%s%s: %s\n", prefix, formatKeyName(name), formatValue(value))
		}
	}

	return result.String() + formatWithin(change, prefix)
}

// formatWithin formats the content of a new section.
func formatWithin(change param.Change, prefix string) string {
	var result strings.Builder

	for _, child := range change.Within {
		name := strings.TrimPrefix(strings.TrimPrefix(changeName(child), change.Path), ".")
		fmt.Fprintf(&result, "%s%s:\n%s", prefix, strings.TrimSpace(name), formatNew(child, prefix+"  "))
	}

	return result.String()
}

// formatSetting formats a change in what a parameter accepts.
func formatSetting(setting param.Setting) string {
	name := formatKeyName(setting.Name)

	switch {
	case setting.Name == param.Rules:
		// These are written for a program that validates.
		return "The rules for which parameters are needed together changed"
	case setting.Name == param.NeedsOneOf && setting.Old == nil:
		return fmt.Sprintf("Now needs one of: %v", setting.New)
	case setting.Name == param.NeedsOneOf && setting.New == nil:
		return fmt.Sprintf("No longer needs one of: %v", setting.Old)
	default:
		return fmt.Sprintf("%s changed from: %s to: %s", name, settingText(setting.Old), settingText(setting.New))
	}
}

func settingText(value any) string {
	switch value {
	case nil:
		return notSetText
	case "":
		return `""`
	default:
		return formatSchemaValue(value)
	}
}

// summarizeNew returns what a new parameter or section is, in one line.
func summarizeNew(change param.Change) string {
	if !change.Section {
		return getValueSummary(change.New)
	}

	count := countParameters(change)
	if count == 1 {
		return "(section, 1 parameter)"
	}

	return fmt.Sprintf("(section, %d parameters)", count)
}

func countParameters(change param.Change) int {
	if !change.Section {
		return 1
	}

	var res int
	for _, child := range change.Within {
		res += countParameters(child)
	}

	return res
}

// summarizeSettings returns the changes of a parameter in one line.
func summarizeSettings(settings []param.Setting) string {
	res := make([]string, 0, len(settings))

	for _, setting := range settings {
		switch setting.Name {
		case param.Rules, param.NeedsOneOf:
			text := formatSetting(setting)
			res = append(res, strings.ToLower(text[:1])+text[1:])
		default:
			res = append(res, fmt.Sprintf("%s: %s → %s", strings.ToLower(formatKeyName(setting.Name)),
				formatCompactValue(settingText(setting.Old)), formatCompactValue(settingText(setting.New))))
		}
	}

	return strings.Join(res, ", ")
}

// formatDetails formats what a parameter accepts, a line for each setting.
func formatDetails(propMap map[string]any, prefix string) string {
	var result strings.Builder

	// Get sorted keys for consistent output
	keys := make([]string, 0, len(propMap))
	for key := range propMap {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	// Format each property
	for _, key := range keys {
		val := propMap[key]

		// Skip empty values
		if shouldSkipProperty(key, val) {
			continue
		}

		result.WriteString(formatSingleProperty(key, val, prefix))
	}

	return result.String()
}

// ============================================================================
// RENDERING FUNCTIONS
// ============================================================================

// renderChangeSummary renders a formatted summary of schema changes.
func renderChangeSummary(summary ChangeSummary, options DiffOptions) {
	// Render header with versions
	renderHeader(summary, options)

	// Get all sections and sort them alphabetically
	var sections []string
	for section := range summary.Sections {
		sections = append(sections, section)
	}
	sort.Strings(sections)

	// Render changes by section in alphabetical order
	for _, section := range sections {
		changes := summary.Sections[section]

		// Skip if filtering is enabled and this section is not in the filter
		if len(options.FilterSections) > 0 {
			if _, ok := options.FilterSections[section]; !ok {
				continue
			}
		}

		renderSectionChanges(section, changes, options)
	}
}

// renderHeader renders the header information for the schema changes.
func renderHeader(summary ChangeSummary, options DiffOptions) {
	if options.Verbose {
		// Use dynamic box sizing for the header
		headerText := "AEROSPIKE CONFIGURATION CHANGES SUMMARY"

		// Calculate the required width (text + minimum padding on each side)
		const minPadding = 2 // Total: 1 space on each side minimum
		requiredWidth := len(headerText) + minPadding

		// Use the same minimum box width as renderSectionBox for consistency
		boxWidth := minBoxWidth
		if requiredWidth > minBoxWidth {
			boxWidth = requiredWidth
		}

		// Calculate padding for centering
		leftPadding, rightPadding := calculateBoxPadding(len(headerText), boxWidth)

		// Create the box borders
		border := strings.Repeat("═", boxWidth)

		// Render the header box
		headerBox := fmt.Sprintf("\n╔%s╗\n║%s%s%s║\n╚%s╝\n\n",
			border,
			strings.Repeat(" ", leftPadding),
			headerText,
			strings.Repeat(" ", rightPadding),
			border)
		renderOutputf("%s", headerBox)
	} else {
		renderOutputf("AEROSPIKE CONFIGURATION CHANGES SUMMARY\n\n")
	}

	summaryInfo := fmt.Sprintf(
		"Comparing: %s → %s\nTotal changes: %d (%d additions, %d removals, %d modifications)\n\n",
		summary.LowerVersion,
		summary.UpperVersion,
		summary.TotalChanges,
		summary.TotalAdditions,
		summary.TotalRemovals,
		summary.TotalModified,
	)
	renderOutputf("%s", summaryInfo)
}

// renderSectionChanges renders changes for a specific section.
func renderSectionChanges(section string, changes SectionChanges, options DiffOptions) {
	// Section header
	if options.Verbose {
		renderSectionBox(section)
	} else {
		renderOutputf("\n[SECTION: %s]\n", strings.ToUpper(section))
	}

	// Render all changes for this section
	renderAllChanges(changes, options)
}

// renderSectionBox renders a dynamically-sized box around the section name.
// The box width adjusts to accommodate the section name while maintaining a minimum width.
// The box will never be smaller than minBoxWidth or the text + minimum padding, whichever is larger.
func renderSectionBox(section string) {
	upperSection := strings.ToUpper(section)
	sectionText := "SECTION: " + upperSection

	// Calculate the required width (text + minimum padding on each side)
	const minPadding = 2 // Total: 1 space on each side minimum
	requiredWidth := len(sectionText) + minPadding

	// Use the larger of minimum width or required width
	// This ensures: boxWidth >= requiredWidth >= len(sectionText) + minPadding
	boxWidth := minBoxWidth
	if requiredWidth > boxWidth {
		boxWidth = requiredWidth
	}

	// Calculate padding for centering (with defensive checks)
	leftPadding, rightPadding := calculateBoxPadding(len(sectionText), boxWidth)

	// Create the box borders
	topBorder := "╭" + strings.Repeat("─", boxWidth) + "╮"
	bottomBorder := "╰" + strings.Repeat("─", boxWidth) + "╯"

	// Render the box
	sectionBox := fmt.Sprintf("\n%s\n│%s%s%s│\n%s\n",
		topBorder,
		strings.Repeat(" ", leftPadding),
		sectionText,
		strings.Repeat(" ", rightPadding),
		bottomBorder)
	renderOutputf("%s", sectionBox)
}

// renderAllChanges renders all types of changes in a unified way.
func renderAllChanges(changes SectionChanges, options DiffOptions) {
	// Define change configurations
	changeConfigs := []struct {
		changes []param.Change
		header  string
	}{
		{changes.Removals, removedConfigHeader},
		{changes.Additions, newConfigHeader},
		{changes.Modifications, modifiedConfigHeader},
	}

	// Process each change type
	for _, config := range changeConfigs {
		if len(config.changes) == 0 {
			continue
		}

		// Render header
		if options.Verbose {
			renderOutputf("\n  %s:\n", config.header)
		} else {
			renderOutputf("%s:\n", config.header)
		}

		// Format and render each change
		for _, change := range config.changes {
			renderOutputf("%s", formatChange(change, options.Verbose))
		}
	}
}

// ============================================================================
// FORMATTING HELPERS - Value & Property Formatting
// ============================================================================

// shouldSkipProperty determines if a property should be skipped during rendering.
func shouldSkipProperty(key string, val any) bool {
	return val == nil || (key == descriptionField && val == "")
}

// formatSingleProperty formats a single property with appropriate formatting.
func formatSingleProperty(key string, val any, prefix string) string {
	displayName := formatKeyName(key)

	// Handle complex nested structures (maps and arrays) - expand them hierarchically
	switch v := val.(type) {
	case map[string]any:
		// Render the key and expand the map hierarchically
		var result strings.Builder
		fmt.Fprintf(&result, "%s%s:\n", prefix, displayName)
		result.WriteString(formatNestedData(v, prefix+"  "))
		return result.String()
	case []any:
		// Render the key and expand the array hierarchically
		var result strings.Builder
		fmt.Fprintf(&result, "%s%s:\n", prefix, displayName)
		result.WriteString(formatNestedDataArray(v, prefix+"  "))
		return result.String()
	default:
		// Simple value - format as string
		displayValue := formatValue(val)
		if displayValue != "" {
			return fmt.Sprintf("%s%s: %s\n", prefix, displayName, displayValue)
		}
		return ""
	}
}

// formatNestedData formats a map hierarchically without schema traversal.
func formatNestedData(data map[string]any, prefix string) string {
	var result strings.Builder

	// Get sorted keys for consistent output
	keys := make([]string, 0, len(data))
	for key := range data {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	// Format each key-value pair
	for _, key := range keys {
		val := data[key]
		if val == nil {
			continue
		}

		displayName := formatKeyName(key)

		switch v := val.(type) {
		case map[string]any:
			// Nested map - recurse
			fmt.Fprintf(&result, "%s%s:\n", prefix, displayName)
			result.WriteString(formatNestedData(v, prefix+"  "))
		case []any:
			// Array - format elements
			fmt.Fprintf(&result, "%s%s:\n", prefix, displayName)
			result.WriteString(formatNestedDataArray(v, prefix+"  "))
		default:
			// Simple value
			displayValue := formatValue(v)
			if displayValue != "" {
				fmt.Fprintf(&result, "%s%s: %s\n", prefix, displayName, displayValue)
			}
		}
	}

	return result.String()
}

// formatNestedDataArray formats an array hierarchically.
func formatNestedDataArray(arr []any, prefix string) string {
	var result strings.Builder

	for i, item := range arr {
		switch v := item.(type) {
		case map[string]any:
			// Object in array
			fmt.Fprintf(&result, "%s[%d]:\n", prefix, i)
			result.WriteString(formatNestedData(v, prefix+"  "))
		case []any:
			// Nested array
			fmt.Fprintf(&result, "%s[%d]:\n", prefix, i)
			result.WriteString(formatNestedDataArray(v, prefix+"  "))
		default:
			// Simple value
			displayValue := formatValue(item)
			if displayValue != "" {
				fmt.Fprintf(&result, "%s[%d]: %s\n", prefix, i, displayValue)
			}
		}
	}

	return result.String()
}

// formatKeyName converts camelCase keys to human-readable format.
func formatKeyName(key string) string {
	// Only format known metadata field names for display
	// DO NOT modify actual configuration property names (they must match the schema exactly)
	switch key {
	case "type":
		return "Type"
	case "default":
		return "Default"
	case "description":
		return "Description"
	case "minimum":
		return "Minimum"
	case "maximum":
		return "Maximum"
	case "minLength":
		return "Min Length"
	case "maxLength":
		return "Max Length"
	case "pattern":
		return "Pattern"
	case "format":
		return "Format"
	case "required":
		return "Required"
	case "additionalProperties":
		return "AdditionalProperties"
	case "enterpriseOnly":
		return enterpriseOnlyText
	case "enum":
		return allowedValuesText
	case "properties":
		return "Properties"
	case "items":
		return "Items"
	case "dynamic":
		return "Dynamic"
	case param.NeedsOneOf:
		return "Needs one of"
	default:
		// For actual configuration property names, return as-is
		// DO NOT capitalize or modify them
		return key
	}
}

// getValueSummary generates a one-line summary for a value in compact mode.
// Returns format like: (type, default: value) or (object with N properties).
func getValueSummary(val any) string {
	if val == nil {
		return "(no details)"
	}

	valMap, isMap := val.(map[string]any)
	if !isMap {
		// Simple value
		return fmt.Sprintf("(%s)", formatCompactValue(val))
	}

	// Extract key fields from the map
	var parts []string
	addTypeInfo(valMap, &parts)
	addDefaultInfo(valMap, &parts)
	addPropertiesInfo(valMap, &parts)
	addItemsInfo(valMap, &parts)
	addEnumInfo(valMap, &parts)

	if valMap[param.Required] == true {
		parts = append(parts, "required")
	}

	if len(parts) == 0 {
		return "(object)"
	}

	return fmt.Sprintf("(%s)", strings.Join(parts, ", "))
}

// addTypeInfo adds type information to the summary parts.
func addTypeInfo(valMap map[string]any, parts *[]string) {
	if typeVal, ok := valMap["type"]; ok && typeVal != nil {
		*parts = append(*parts, formatCompactValue(typeVal))
	}
}

// addDefaultInfo adds default value information to the summary parts.
func addDefaultInfo(valMap map[string]any, parts *[]string) {
	if defaultVal, ok := valMap["default"]; ok && defaultVal != nil {
		*parts = append(*parts, fmt.Sprintf("default: %s", formatCompactValue(defaultVal)))
	}
}

// addPropertiesInfo adds property count information to the summary parts.
func addPropertiesInfo(valMap map[string]any, parts *[]string) {
	if props, ok := valMap[propertiesField].(map[string]any); ok && len(props) > 0 {
		*parts = append(*parts, fmt.Sprintf("%d properties", len(props)))
	}
}

// addItemsInfo adds array items information to the summary parts.
func addItemsInfo(valMap map[string]any, parts *[]string) {
	var ok bool
	var items any
	if items, ok = valMap[itemsField]; !ok || items == nil {
		return
	}

	var itemMap map[string]any
	if itemMap, ok = items.(map[string]any); !ok {
		return
	}

	var itemType any
	if itemType, ok = itemMap["type"]; ok {
		*parts = append(*parts, fmt.Sprintf("items: %s", formatCompactValue(itemType)))
	} else {
		*parts = append(*parts, "has items")
	}
}

// addEnumInfo adds enum values count information to the summary parts.
func addEnumInfo(valMap map[string]any, parts *[]string) {
	var ok bool
	var enumVal any
	if enumVal, ok = valMap["enum"]; !ok {
		return
	}

	var enumArr []any
	if enumArr, ok = enumVal.([]any); ok && len(enumArr) > 0 {
		*parts = append(*parts, fmt.Sprintf("%d allowed values", len(enumArr)))
	}
}

// formatCompactValue formats a value for compact one-line display.
func formatCompactValue(val any) string {
	if val == nil {
		return "null"
	}

	switch v := val.(type) {
	case string:
		if len(v) > compactStringEllipsisLimit {
			return v[:compactStringEllipsisLimit-3] + "..."
		}
		return v
	case bool:
		if v {
			return booleanYesText
		}
		return booleanNoText
	case float64:
		// Check if it's an integer value
		if v == float64(int64(v)) {
			return strconv.FormatInt(int64(v), 10)
		}
		return fmt.Sprintf("%.2f", v)
	case []any:
		return fmt.Sprintf("array[%d]", len(v))
	case map[string]any:
		if len(v) == 0 {
			return "object"
		}
		return fmt.Sprintf("object[%d]", len(v))
	default:
		str := fmt.Sprintf("%v", val)
		if len(str) > compactStringEllipsisLimit {
			return str[:compactStringEllipsisLimit-3] + "..."
		}
		return str
	}
}

// formatValue formats any value for display.
func formatValue(value any) string {
	if value == nil {
		return ""
	}

	switch v := value.(type) {
	case bool:
		if v {
			return booleanYesText
		}
		return booleanNoText
	case string:
		if v == "" {
			return ""
		}
		return v
	case float64, int, int64:
		return formatNumber(v)
	case []any:
		return formatArray(v)
	case map[string]any:
		// Use JSON marshaling to show actual content
		jsonBytes, err := json.Marshal(v)
		if err != nil {
			// If JSON marshaling fails, show the raw Go representation
			renderWarningf("Failed to marshal map to JSON: %v\n", err)
			return fmt.Sprintf("%#v", v)
		}
		return string(jsonBytes)
	default:
		// Use JSON marshaling for consistent formatting
		jsonBytes, err := json.Marshal(v)
		if err != nil {
			// If JSON marshaling fails, show the raw Go representation
			renderWarningf("Failed to marshal value to JSON: %v\n", err)
			return fmt.Sprintf("%#v", v)
		}
		return string(jsonBytes)
	}
}

// formatNumber formats numeric values avoiding scientific notation while keeping raw numbers.
func formatNumber(value any) string {
	// Handle integer types directly to avoid float64 precision loss
	switch v := value.(type) {
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case float64:
		// Handle special cases for zero
		if v == 0 {
			return "0"
		}

		// For very small decimal numbers, use limited precision
		if v < 1 && v > -1 && v != 0 {
			return fmt.Sprintf("%.6g", v)
		}

		// For integers (whole numbers), show them as integers without scientific notation
		if v == float64(int64(v)) {
			return fmt.Sprintf("%.0f", v)
		}

		// For decimal numbers, show with limited precision to avoid scientific notation
		return fmt.Sprintf("%.6g", v)
	default:
		return fmt.Sprintf("%v", value)
	}
}

// formatArray formats array values using JSON marshaling - no hiding, no abstractions.
func formatArray(arr []any) string {
	// Always use JSON marshaling to show the actual content
	jsonBytes, err := json.Marshal(arr)
	if err != nil {
		// If JSON marshaling fails, show the raw Go representation instead of hiding content
		renderWarningf("Failed to marshal array to JSON: %v\n", err)
		return fmt.Sprintf("%#v", arr)
	}
	return string(jsonBytes)
}

// ============================================================================
// GENERAL UTILITIES - Miscellaneous Helpers
// ============================================================================

// calculateBoxPadding calculates left and right padding for centering text in a box.
// Returns (leftPadding, rightPadding) ensuring both are non-negative.
func calculateBoxPadding(textLen, boxWidth int) (int, int) {
	// Defensive check: ensure boxWidth is at least as wide as the text
	if boxWidth < textLen {
		// If somehow boxWidth is too small, return minimal padding
		return 0, 0
	}
	const halves = 2 // Divide by 2 to split padding evenly
	totalPadding := boxWidth - textLen
	leftPadding := totalPadding / halves
	rightPadding := totalPadding - leftPadding

	// Defensive check: ensure non-negative values (should never happen with above logic, but safe)
	if leftPadding < 0 {
		leftPadding = 0
	}
	if rightPadding < 0 {
		rightPadding = 0
	}

	return leftPadding, rightPadding
}
