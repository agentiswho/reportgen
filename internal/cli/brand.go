package cli

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/agentiswho/reportgen/internal/branding"
	"github.com/spf13/cobra"
)

type brandError struct{ code string }

func (e brandError) Error() string { return e.code }

type brandValidation struct {
	Status        string `json:"status"`
	ID            string `json:"id"`
	Version       string `json:"version"`
	SchemaVersion int    `json:"schema_version"`
}

func brandCommand(format *string) *cobra.Command {
	brand := &cobra.Command{Use: "brand", Short: "Validate local brand packages", Args: cobra.NoArgs}
	brand.AddCommand(&cobra.Command{
		Use: "validate PATH", Short: "Validate a local brand directory or ZIP", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if *format != "text" && *format != "json" {
				return errors.New("unsupported format")
			}
			if err := cmd.Context().Err(); err != nil {
				return err
			}
			pkg, err := branding.ReadPath(args[0])
			if canceled := cmd.Context().Err(); canceled != nil {
				return canceled
			}
			if err != nil {
				code := "BRAND_INVALID_PACKAGE"
				switch {
				case errors.Is(err, branding.ErrLimit):
					code = "BRAND_LIMIT"
				case errors.Is(err, branding.ErrPathUnsupported):
					code = "BRAND_PATH_UNSUPPORTED"
				case errors.Is(err, branding.ErrInvalidManifest):
					code = "BRAND_INVALID_MANIFEST"
				case errors.Is(err, branding.ErrInvalidAsset):
					code = "BRAND_INVALID_ASSET"
				}
				return brandError{code: code}
			}
			result := brandValidation{Status: "valid", ID: pkg.Metadata.ID, Version: pkg.Metadata.Version, SchemaVersion: pkg.Metadata.SchemaVersion}
			if *format == "json" {
				if err := json.NewEncoder(cmd.OutOrStdout()).Encode(result); err != nil {
					return outputError{err}
				}
			} else if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Valid brand package: %s %s\n", result.ID, result.Version); err != nil {
				return outputError{err}
			}
			return nil
		},
	})
	return brand
}
