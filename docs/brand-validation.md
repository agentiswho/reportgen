# Local brand package validation

On supported Linux systems, validate a selected local directory or ZIP:

```sh
reportgen brand validate ./brand-package --format json
reportgen brand validate ./brand-package.zip
```

Successful JSON contains `status`, `id`, `version` and `schema_version`.
Validation reads a bounded snapshot without extracting ZIPs, modifying the
package, accessing GitHub or installing software. It checks the package
manifest, supported assets, font-license associations and size limits. A
directory may change during reading, so the snapshot is not atomic across
files. Font validation does not make an untrusted font safe to render; the
eventual renderer needs separate isolation and license review.

The selected path and its ancestors must not be symbolic links; `..` path
components, special files and hard-linked archives are rejected. Use an
absolute path instead of parent traversal. Safe path inspection needs Linux,
`openat2` and a usable `/proc` filesystem; unsupported systems fail closed.
No package contents or selected paths are included in errors. Error codes
distinguish invalid packages, manifests, assets, limits and unsupported paths.
Cancellation is checked before and after the read; an in-progress filesystem
operation may delay cancellation.

This command validates only. Brand import, persistent registry integration
and use in generated reports are not yet available through the CLI.
