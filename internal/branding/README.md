# Brand package validation

`Validate` checks a bounded, in-memory snapshot; it does not read files, extract archives, or provide a renderer sandbox. Callers must supply the same immutable bytes for subsequent storage and use.

A package can provide single-font TrueType (`.ttf`) or CFF OpenType (`.otf`) files in `fonts/`. Each font must have an explicit entry in `brand.yaml` pointing to an existing, nonempty UTF-8 file in `licenses/`:

```yaml
font_licenses:
  fonts/example.ttf: licenses/example.txt
  fonts/other.otf: licenses/other.txt
```

Multiple fonts may refer to the same license. Associations identify the license provided by the package author; they do not prove that the text applies, is legally valid, or permits distribution. The validator uses `golang.org/x/image/font/sfnt` to parse supported SFNT structure and required tables. It does not sanitize font files or validate every optional table and glyph program. Rendering untrusted fonts needs its own appropriate isolation. WOFF, WOFF2, font collections, and unsupported SFNT variants are rejected.

SVG validation accepts only a restricted static subset. References such as `use`, `href`, and `url()` are rejected, including local fragments, to prevent cycles and expansion. This restriction can exclude otherwise valid logos.
