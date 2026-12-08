# Component discovery

`reportgen component list --format json` returns concise, deterministic
summaries. `reportgen component describe <id> --format json` returns the
versioned descriptor, properties JSON Schema, required data references,
layout constraints, renderer capabilities, and an example. Use
`reportgen component schema <id> --format json` to retrieve just the
properties schema. Unknown IDs return a fixed diagnostic without repeating
the input.

These are component contracts, not rendered report components. No HTML or PDF
renderer is currently implemented for these descriptors; their
`supported_renderers` arrays are empty. Discovery does not imply templates or
reports can yet be generated.

The shared component service validates bounded JSON properties and resolved
required-data values against their local draft 2020-12 schemas with external
schema loading disabled. A caller
must provide declared data references and narrative slots as distinct
namespaces; an undeclared reference is rejected. Properties are data, not
executable HTML, CSS, JavaScript, or a template program. Output escaping and
safe Markdown rendering remain responsibilities of future renderers.

The initial `text.markdown` contract supports `error`, `show_notice`, and
`hide` missing-data handling. The specification's `fallback` policy requires
a separately defined and semantically validated fallback; it is not yet
supported by this descriptor. Descriptor availability must not be used to
claim that later template, narrative, or renderer functionality is complete.
