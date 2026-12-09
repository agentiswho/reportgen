package pullrequests

import (
	"bytes"
	_ "embed"
)

//go:embed dataset.schema.json
var datasetSchema []byte

// DatasetSchema returns the versioned partial pull-request dataset schema.
func DatasetSchema() []byte { return bytes.Clone(datasetSchema) }
