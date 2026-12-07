package repositories

import (
	"bytes"
	_ "embed"
)

//go:embed dataset.schema.json
var datasetSchema []byte

// DatasetSchema returns the versioned schema for locally queried repositories.
func DatasetSchema() []byte { return bytes.Clone(datasetSchema) }
