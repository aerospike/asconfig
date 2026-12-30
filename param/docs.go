// Copyright 2026 Aerospike
// SPDX-License-Identifier: Apache-2.0

package param

import (
	_ "embed" // For docs.json.
	"encoding/json"
	"fmt"
	"sync"
)

// docsJSON is made by gendocs from the source of the configuration reference.
//
//go:embed docs.json
var docsJSON []byte

const docsURL = "https://aerospike.com/docs/database/reference/config/#"

// Doc is the documentation of a parameter.
type Doc struct {
	// Anchor is that of the parameter's entry in the configuration reference.
	Anchor string `json:"anchor"`
	// Summary is the first paragraph of the entry, as plain text.
	Summary string `json:"summary"`
}

// URL returns the link to the parameter's entry in the configuration reference.
func (d Doc) URL() string { return docsURL + d.Anchor }

var loadDocs = sync.OnceValues(func() (map[string]Doc, error) {
	var docs map[string]Doc
	if err := json.Unmarshal(docsJSON, &docs); err != nil {
		return nil, fmt.Errorf("failed to read the parameters' documentation: %w", err)
	}

	return docs, nil
})

// Doc returns the documentation of the parameter, and whether there is any. It is
// that of the current release.
func (p *Param) Doc() (Doc, bool, error) {
	docs, err := loadDocs()
	if err != nil {
		return Doc{}, false, err
	}

	doc, ok := docs[p.Path]

	return doc, ok, nil
}
