// Package compile compiles thema's authoring form to its normal form, the
// thema.Lineage struct, and decompiles the normal form back.
//
// # The authoring form
//
// A lineage is a directory, whose base name is the lineage's name, containing
// one file per version that has been cut, history/<major>.<minor>.thema, and
// its tip, tip.thema, the version being worked on. A numbered file at the top
// of the directory is an error (E0148). Each file is CUE syntax with at most
// three fields:
//
//	Schema: {...}
//	ForwardLens: (prev): {       // from the previous version to this one
//		self: {...}
//		lacunas: {...}
//	}
//	BackwardLens: (self): {      // from this version to the previous one
//		prev: {...}
//		lacunas: {...}
//	}
//
// A lens reads like a function: its parameter, (prev) or (self), names the
// instance it takes, and the struct after it contains the body producing the
// instance it returns, under that instance's name, shaped like its version's
// schema. In every version file, self is an instance of the file's own
// version, and prev one of the version before it. The parameter is CUE's
// syntax for a field labeled by an expression; the compiler reads it as
// syntax, and the normal form names both instances by their versions (v0_0,
// v1_0). Each entry of the body is a target field, and its value says where
// the field comes from. The vocabulary is
//
//	after: prev.before                      // a move: a reference into the instance
//	kind:  "v2"                             // a constant
//	area:  prev.w * prev.h                  // a computed value
//	meta: {owner: prev.name}                // a nested body; {prev.m, x: 1} copies from m
//	legacy: _drop                           // a drop, keyed by the source field
//	nick:  _coalesce(prev.nick, prev.name)    // an optional source: the fallback when absent
//	kind:  _match(prev.kind, {"a": 1, [_]: 0})     // a match on the value, with an optional [_] arm
//	items: _each(prev.items, {name: _item.title})  // a list, mapped element by element
//
// The operations and _item start with _, a hidden identifier in CUE: a lens
// body declares no hidden field (E0333), so nothing in it can shadow them.
//
// A field both schemas declare, that no entry mentions, is copied. A reference
// to an optional source field is copied only when present; where the target
// requires the field, _coalesce says what to use instead (for a struct, a struct
// of constants). A struct the target may omit is written where there is
// enough data for it: where any of its content is (the source struct it
// copies counts, so absent stays absent and empty stays empty), and every
// field it requires is satisfied. Where its content is present and a required
// field is not, the struct is not written, and no lacuna is derived for what
// it would have contained: the lens refers to those values. A struct the target requires is written always, as {}
// where the source lacks it. A match's arms map
// values to constants; a value no arm matches passes through where the target
// accepts it, else the [_] arm applies, which must have a lacuna; without one,
// the arms must be exhaustive: every source value matched or accepted. An _each body is a lens body over _item. A field
// the forward direction's source has and its target lacks must be mapped or
// dropped. A required target field must be produced. The backward lens is
// derived from the forward lens (the inverse of each single-use move, and a
// drop of each field the version added, with a derived lacuna; a struct the
// version added is dropped whole); what the
// author writes in BackwardLens overrides it. _coalesce, _match and _each have no
// derived inverse. A minor version, which the compatibility check derives,
// has no forward lens and its file is usually just its schema.
//
// The optional lacunas field declares what the body's mappings lose. It is
// keyed like the body, and each key lists the lacunas of that mapping:
//
//	lacunas: {
//		count: [{type: Placeholder, message: "count was absent; 0 is a placeholder"}]
//		meta: {team: [{type: LossyFieldMapping, message: "...", when: len(prev.name) > 64}]}
//	}
//
// Without a when, a lacuna applies under the condition its mapping implies:
// always, for a constant; where it is written, for a move or a computed value
// (when the optional fields it reads are present); when the fallback is used,
// for a _coalesce; when the [_] arm applies, for a match; when the field is
// present (and for a struct or a list, not empty), for a drop. A DroppedField
// lacuna on a drop refines the derived one's message. A
// when replaces the implied condition. It compares and combines source
// fields with CUE's operators, len and the integer divisions (quo, rem, div,
// mod): what the totality proof proves a boolean. A when that reads an
// optional field concerns only the instances that have it; an optional field
// named bare, when: prev.x, tests its presence, and a required bool named
// bare is its value. Inside an each body, only the DroppedField refinement is
// supported yet, keyed through the list (items: {legacy: [...]}).
//
// A computed value is built from source fields with CUE's operators, len,
// the integer divisions and the strings functions the totality proof proves
// (lenscheck.Builtins and lenscheck.StringFuncs, the one list of each); the
// file needs no import for strings. A computed value that reads optional
// fields is written only where they are present, so a target field that
// requires it takes _coalesce(<expression>, fallback), which uses the fallback
// where any of them is absent.
//
// # The tip
//
// The tip's version is never written: readTip derives it by the
// compatibility check against the newest version under history/, the next
// minor version or the next major one, or 0.0 with no history. Its lenses are
// written as any version's: self compiles to the name of the version the tip
// cuts as, and cutting it renames nothing. A tip is
// clean when its schema's canonical form (internal/contenthash) equals the
// newest version's and it declares no lenses.
//
// Compile reads the history alone, which is what is published; the tip is
// not read. Development reads the tip too, appending it as the newest
// version unless it is clean, and records a lens the tip's edge needs and
// does not write as Pending (E1001) rather than failing: thema.BindLineage,
// given the provisional option through internal/provisional, then tolerates
// the missing lens, and translating across it fails with E1002.
//
// # Layout
//
// Format lays authoring text out in thema's style: every struct keeps its
// braces and every field has its own line. CUE has no normal form and this
// is not one; it is the one layout Decompile produces, so that decompiling a
// formatted file gives back its text. A version file's three fields are
// written with their braces: CUE's struct shorthand, Schema: a: int, is
// refused on them, and expanded by Format beneath them.
//
// # Positions
//
// The compiler builds CUE AST, never text, and positions every node in the
// authoring file it came from, so that the evaluator and thema's checks
// report the author's line. Nodes with no text of their own (implicit copies,
// derived lacunas, the normal form's scaffolding) are positioned at the nearest
// authored construct. The *_test.go files that pin this behavior predate the
// compiler and are kept: the design depends on it, and they fail loudly if a
// CUE upgrade moves it.
//
// # Decompile
//
// Decompile is Compile's inverse on the canonical subset of the normal form,
// the lineages Compile produces: implicit copies are dropped, derived lacunas
// become drops, and derived backward entries are omitted. A lens outside that
// subset is an error, never an approximation. Every round-trip fixture checks
// both directions.
package compile
