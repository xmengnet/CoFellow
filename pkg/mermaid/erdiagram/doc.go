// Package erdiagram parses and draws Mermaid entity relationship diagrams
// (`erDiagram`) as pure Go SVG.
//
// The parser is a hand written port of Mermaid 12.4.1's
// `packages/mermaid/src/diagrams/er/parser/erDiagram.jison` plus `erDb.ts`, and
// the renderer follows `erBox.ts` (the entity table) and the crow's foot
// markers of `rendering-util/rendering-elements/markers.js`. Layout is dagre,
// started from the same graph `erRenderer-unified.ts` builds: one node per
// entity, one edge per relationship, rankdir from the diagram direction.
//
// # Supported syntax
//
//   - `erDiagram` header (case insensitive), `%%` comments, `;` separators.
//   - Entity declarations: `CAR`, `LINE-ITEM`, `"Quoted Name"`, with an
//     optional attribute block and an optional alias (`p[Person]`,
//     `a["Customer Account"]`). The `Entity as E` spelling is accepted as an
//     extension of the grammar.
//   - Attributes: `type name`, `type? name`, `type[] name`, `type(10) name`,
//     `type~T~ name` (drawn as `type<T>`), backtick escaped words
//     (`string \`geo.accuracy\“), several keys (`PK`, `FK`, `UK`, in any
//     combination, comma separated) and a `"comment"`.
//   - Relationships in every cardinality combination: `||`, `|o`, `o|`, `}o`,
//     `o{`, `}|`, `|{`, the word spellings (`one or zero`, `zero or many`,
//     `many(0)`, `many(1)`, `only one`, `1+`, `0+`, `many`, `one`, `1`), the
//     `u` (MD_PARENT) token, and the identifying (`--`, `to`) and
//     non-identifying (`..`, `-.`, `.-`, `optionally to`) line types, with an
//     optional `: label`.
//   - `direction TB|BT|LR|RL`, `title`, `accTitle`, `accDescr` (one line or
//     `{ ... }`).
//   - `style`, `classDef` and `class` declarations, including forward
//     references (upstream only resolves classes declared before their use).
//
// # Not supported
//
// `subgraph ... end` grouping is not implemented: Parse returns an error that
// names the line, instead of silently dropping the group. Everything else in
// the 12.4.1 ER grammar is handled.
//
// # Rendering
//
// Entity boxes are drawn the way erBox.ts lays them out: a header band with the
// entity label, one row per attribute with alternating row fills, column
// dividers between type, name, keys and comment, and the type/name/keys/comment
// text left aligned in its column, and PK/FK/UK in the keys column. The box
// width is the sum of the four padded column widths (or of the columns that
// exist) or the entity name plus padding, whichever is wider, clamped to
// minEntityWidth for entities without attributes; the header's spare width is
// spread over the columns exactly as erBox.ts does.
//
// Relationships are drawn as rounded polylines through dagre's route with
// Mermaid's crow's foot markers (two ticks, tick plus circle, crow's foot plus
// tick, crow's foot plus circle) and a dashed line for non-identifying
// relationships. Edges paint before nodes, so the marker half that falls
// inside an entity box is covered, which is how Mermaid's own paint order makes
// the crow's foot look. The relationship label sits on the middle of the route
// with an opaque background box, i.e. midway between the two entities, and the
// labels are the last pass: the routes first, then the entity tables with their
// text, then the labels, so no line can cover a glyph.
//
// Entity boxes and labels are measured with pkg/mermaid/text, so the same
// diagram lays out identically on every platform; the output only uses SVG
// elements MyGo's ui.ParseSVG understands.
package erdiagram
