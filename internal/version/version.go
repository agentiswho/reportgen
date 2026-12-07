// Package version reports metadata actually available in the running binary.
package version

import (
	"runtime"
	"runtime/debug"
)

// Release may be set by a release build using -ldflags; development builds are
// explicitly identified rather than given an invented release number.
var Release = "dev"

type Info struct {
	Version                string  `json:"version"`
	Commit                 *string `json:"commit"`
	Modified               *bool   `json:"modified"`
	GoVersion              string  `json:"go_version"`
	DatabaseSchemaVersion  *int    `json:"database_schema_version"`
	TemplateSchemaVersions []int   `json:"template_schema_versions"`
}

func Current() Info {
	result := Info{Version: Release, GoVersion: runtime.Version(), TemplateSchemaVersions: []int{}}
	if result.Version == "" {
		result.Version = "dev"
	}
	if build, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range build.Settings {
			switch setting.Key {
			case "vcs.revision":
				if setting.Value != "" {
					v := setting.Value
					result.Commit = &v
				}
			case "vcs.modified":
				if setting.Value == "true" || setting.Value == "false" {
					v := setting.Value == "true"
					result.Modified = &v
				}
			}
		}
	}
	return result
}
