package issues

import (
	"bytes"
	_ "embed"
)

//go:embed dataset.schema.json
var datasetSchema []byte

// DatasetSchema returns the versioned schema for locally queried issues.
func DatasetSchema() []byte { return bytes.Clone(datasetSchema) }
