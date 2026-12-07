//go:build !linux

package workspace

import (
	"context"
	"time"

	"github.com/agentiswho/reportgen/internal/catalogs"
)

func SaveCatalog(context.Context, Options, catalogs.Scope, catalogs.Snapshot, time.Time) (CatalogCollectionInfo, error) {
	return CatalogCollectionInfo{}, failure("WORKSPACE_PLATFORM_UNSUPPORTED")
}
