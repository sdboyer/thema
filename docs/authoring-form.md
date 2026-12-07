# The authoring form

This is the reference for the authoring form: the files a lineage author writes, and the language lenses are written in. For a guided introduction to lineages, start with the [overview](overview.md) and the [authoring tutorial](authoring.md), which show the normal form that every thema tool consumes. The authoring form compiles to that normal form, and decompiles back from it, without loss. What translation then does with each field of an instance is defined in [translation](translation.md).

`thema lineage init` starts a lineage in this form: `thema lineage init empty -l <dir>` writes a new lineage's `tip.thema` in `<dir>`, containing an empty schema, and `init openapi` and `init jsonschema` write one converted from an OpenAPI or JSON Schema document; `--stdout` prints the tip instead. Every `thema` command that takes a lineage with `-l` accepts a lineage's directory in this form, `thema lineage fmt -l <dir>` lays out its files in place, `thema lineage tip -l <dir>` reports the version its tip cuts as, and `thema lineage cut -l <dir>` cuts it. In Go, `load.AuthoringLineage` loads, compiles and binds a directory in one call, and the `authoring` package exposes the pieces: the files, the compiled normal form, the tip, a new lineage's tip, cutting it, the decompiler and the formatter. A tool that composes many lineages into one CUE value compiles each with `authoring.At(dir)`, which positions its files under its directory, so that every position, and every diagnostic, names its own `dir/history/0.0.thema`. A tool that keeps every lineage's history apart from its tip, in a tree of its own, loads and compiles each with `authoring.HistoryAt(hdir)` as well: the versions are read from `hdir/history/` in place of `dir/history/`, and positioned there, as `hdir/history/0.0.thema`, while the tip stays in `dir`. Versions in `dir/history/` as well are an error (`E0629`). Every call that loads or compiles such a lineage takes the same `HistoryAt`; `load.AuthoringLineage` and `load.DevelopmentLineage` take `load.HistoryAt(hdir)`. The `thema` commands read a lineage's own `history/`.

## Files

A lineage is a directory. The directory's base name is the lineage's name. It contains the lineage's history, one file per version that has been cut, and its tip, the version being worked on:

```
ship/
  tip.thema
  history/
    0.0.thema
    0.1.thema
    1.0.thema
```

- A version that has been cut is named `history/<major>.<minor>.thema`. Data has been written against it, so it never changes. A numbered file at the top of the directory is an error (`E0148`) that says to move it under `history/`. `thema lineage check -l <dir> --published <published-dir>` checks that `history/` only appends to the one that was published, such as `history/` at the released revision; see [published versions](reference/lineage.md#versions).
- Versions are contiguous from `0.0`: each file is either the next minor version of the one before it, or the next major version with minor `0`.
- Only files ending in `.thema` are read; anything else in the directory is left alone. The playground uses this to keep an `example.cue` beside a lineage that it offers as an example (see `thema serve playground --help`).
- Whether a version is minor or major is not the author's call. thema checks each version against the one before it under the [backwards compatibility](invariants.md#backwards-compatibility) rules: the tip's number is derived from that check, and cutting writes the tip under that number. A version under `history/` whose number its schema contradicts, numbered minor and not compatible with the one before it, or numbered major and compatible, is an immutability violation (`E0207`): since it was cut, one of the two files has changed, or the checker has. No run of the check can tell which, so the error names both; `thema lineage check --published` finds the file that changed, to restore it.

### The tip

`tip.thema` is the one file an author edits. The development path requires one, and decompiling writes one. It is written like any version file, and its version is never written down: thema derives it by checking the tip against the newest version under `history/`. If the tip is backwards compatible with that version, it is the next minor version, and otherwise the next major version. With no history at all, it is `0.0`. Tools show it as `tip (cuts as 2.1)`.

- The tip's lenses are its edge to its parent, the newest version under `history/`. They are written as any version file's are: `self` is the tip's instance, and `prev` its parent's. A tip rebased onto a branch that cut a newer version has that version as its parent, and its lenses connect it to that version. The compiler checks their mappings against its schema as it does any lens's, but a lens whose mappings still fit it compiles with nothing to prompt a review of what they mean, so review them against it.
- A tip is *clean* when its `Schema` equals the newest version's, and it declares no lenses. Formatting, comments and field order do not count. A clean tip has nothing to cut, and tools show it as `tip (clean at v2.0)`. `thema lineage tip -l <dir> --check-clean` fails with `E1003` for a tip that is not clean, for CI to check that the tip was cut before merging; in Go, `authoring.CheckClean`.
- Cutting a tip writes it to `history/` at its derived version: `thema lineage cut -l <dir>` writes the files in place, and `--dry-run` prints the version and the files it would write; in Go, `authoring.CutTip` returns the files after the cut. The frozen file, `history/<major>.<minor>.thema`, is the whole tip file, its notes and lenses included. `tip.thema` is then clean: its `Schema`, with the doc comment above it and the comments within it, and the imports the `Schema` uses. The lenses and the notes stay in the frozen file alone. A tip is cut only once nothing about it is provisional: a lens its edge needs and does not write (`E1001`) refuses the cut (`E1004`), since a version that has been cut never changes. Cutting a clean tip does nothing.

A lineage is read in one of two ways:

- **The history alone.** This is what is published and served: `load.AuthoringLineage`, `authoring.Compile`, and every CLI command by default. The tip is not read, and a directory without one loads.
- **With the tip, for development.** `load.DevelopmentLineage`, `authoring.CompileDevelopment` with `authoring.BindDevelopment` (or `authoring.BindDevelopmentValue`, which binds the compiled lineage as it appears in a larger value, unified with a joinSchema or other constraints), the CLI's `--tip` flag, and the playground bind the tip as the newest version, at the version it cuts as. Unless the tip is clean, that version is *provisional*: it is the tip, and may still change. A directory with no `tip.thema` is an error (`E0149`). While the tip is being written, a lens its edge needs but does not write yet is not an error but a warning (`E1001`). The lineage still binds, and a translation that needs the missing lens fails with `E1002`. A lens the tip does write is checked as any other. Each of these errors unwraps to `thema/errors.ErrProvisional`. Human-readable output names the tip's version `tip (cuts as 2.1)`; JSON output names it `"tip"`, with the derived version in `cutsAs` ([translate](reference/operations.md#translate)).

A version file has at most three fields. A field is a name, a colon and a value; a block is a value written in braces, containing fields of its own.

```cue
Schema: {
	firstfield:  string
	secondfield: int
}

ForwardLens: (prev): {
	self: {
		secondfield: -1
	}
	lacunas: {
		secondfield: [{
			type:    Placeholder
			message: "-1 is a placeholder; replace it before persisting"
		}]
	}
}

BackwardLens: (self): {
	prev: {
		secondfield: _drop
	}
}
```

- `Schema` is the version's schema, written as a schema is in the normal form.
- `ForwardLens` maps instances of the previous version to this one. Only a major version has one: a minor version is backwards compatible, so translating to it needs no lens.
- `BackwardLens` maps instances of this version to the previous one. Every version after the first has one. It is derived from the forward lens unless written, as described under [the backward lens](#the-backward-lens).

`Schema` is written as a block in braces, and each lens as its parameter followed by a block, `ForwardLens: (prev): {...}`. The file has no package clause. It may import CUE's standard packages for its `Schema`'s constraints, such as `strings.MinRunes(1)` or `time.Format(time.RFC3339)`; it imports nothing else, and only what the `Schema` uses, since a lens calls the `strings` functions without an import. A standard constraint is written alone, `name: strings.MinRunes(1)`, since it already says the value is a string.

## Lenses

A lens reads like a function from one version to the next:

```cue
ForwardLens: (prev): {
	self: {
		after: prev.before
	}
}

BackwardLens: (self): {
	prev: {
		before: self.after
	}
}
```

In every version file, `self` is an instance of the file's own version, and `prev` an instance of the version before it. `ForwardLens` takes `prev` and produces `self`, and `BackwardLens` takes `self` and produces `prev`. The parameter in parentheses names the instance the lens takes. The block after it contains the body, under the name of the instance the lens returns, shaped like that version's schema, and an optional `lacunas` field beside it that declares what the mappings lose, described under [lacunas](#lacunas). A block in any other shape is an error (`E0111`) that shows this one.

To CUE, `(prev):` is a field whose label is computed from an expression; thema reads it as the lens's parameter. A version file is the authoring form's syntax, compiled by thema, and is not evaluated as CUE on its own. Tools that read it as CUE, such as an editor's CUE language server, misread lenses: to CUE, `self` is also the struct it is written in, so they take `self.after` in a `BackwardLens` to be a field of the instance being written.

The body contains the target schema's fields. Each entry is a *mapping*: it names a field of the target and says where that field's value comes from. A field of the instance the lens takes is written by its path, `prev.before`, or `prev.meta.owner` for a field inside a field. A mapping reads only the instance its lens takes: in a `ForwardLens`, a reference to `self` is an error (`E0418`). The names stand alone: a schema may declare fields named `self` or `prev`, which a mapping writes, `self: prev.name`, and reads, `prev.self`, like any other. A lens may not write a field named as the [compiled lens](#what-it-compiles-to) names the instance it takes, `v0_0` in the `ForwardLens` from 0.0 or `v1_0` in the `BackwardLens` of 1.0, whether it writes the field by a mapping or by an implicit copy (`E0339`): the field would stand in for the instance in every mapping beside and beneath it.

### Mappings

| Written as | Meaning |
|---|---|
| `after: prev.before` | **Move.** The field takes the value at a path in the source instance. |
| `kind: "v2"` | **Constant.** The field takes a fixed value: a number, a string, `true`, `false`, `null`, or a list of these. The value must be one the target field accepts. |
| `area: prev.width * prev.height` | **Computed.** The field takes a value computed from source fields: arithmetic (`+`, `-`, `*`, and whole-number division with `quo`, `rem`, `div`, `mod`), comparisons, `&&`, `||` and `!`, joining strings with `+` or `"\(...)"`, `len` for the length of a string or list, and the string functions `strings.ToUpper`, `ToLower`, `TrimSpace`, `Trim`, `TrimLeft`, `TrimRight`, `TrimPrefix`, `TrimSuffix`, `Replace`, `HasPrefix`, `HasSuffix` and `Contains`. These are exactly the computations thema can prove never fail; anything else is an error naming what is allowed. |
| `meta: {owner: prev.name}` | **Nested body.** A block is a body for the target field it names, containing mappings for the fields inside. To copy the rest of its fields from a different part of the source, name that part first: `{prev.m, x: 1}`. |
| `legacy: _drop` | **Drop.** The source field named by the key has no place in the target and is dropped. A field the target requires cannot be dropped. |
| `nick: _coalesce(prev.nick, prev.name)` | **Fallback.** The source field is optional; when the instance lacks it, the fallback is used. It is SQL's `COALESCE` with absence in place of null: a field the instance has is used whatever its value, `null` included. The first argument may also be a computed value, `_coalesce(prev.count * 2, 0)`, and the fallback is used when any field it reads is absent. The fallback is a constant, or a field the source always has; for a struct, a struct of constants, `q: _coalesce(prev.q, {a: 0})`. A `_coalesce` whose first argument reads only fields the source always has is an error. |
| `kind: _match(prev.kind, {"a": 1, [_]: 0})` | **Match.** The source value is matched against the arms. A value an arm matches becomes that arm's constant. A value no arm matches passes through unchanged where the target accepts it, and otherwise takes the wildcard arm `[_]`, which must declare a lacuna. Without a wildcard arm the arms must be exhaustive: every value the source may have is matched or accepted. |
| `items: _each(prev.items, {name: _item.title})` | **Each.** A list is mapped element by element. The block is a lens body over `_item`, the element, and every mapping above is available in it, `_each` included: in `_each(prev.steps, {fields: _each(_item.fields, {...})})`, the inner `_item` is an element of the step's `fields`. Instead of a block, the body may copy the element, `_each(prev.tags, _item)`, or a field of it, `ids: _each(prev.users, _item.id)`; the copy is the whole target element, so the field must be one every element has, and the target's element must accept every value of it, as for any copy. Since the copy is the whole element, the rest of the element is lost: in either direction every other field is dropped, with a derived `DroppedField` lacuna naming each element that had it. `_each` applies to lists of any length (`[...T]`). |

A mapping's key is a plain field name, and its value is one of the forms above. Nothing else attaches to a mapping.

The operations, `_drop`, `_coalesce`, `_match` and `_each`, and `_item` inside an `_each` body, start with `_` so that they can never be mistaken for a field. In CUE, a name that starts with `_` is a hidden field, which is not data, and a lens body never declares one: a key there names a field of the target. A field whose name starts with `_` is mapped by quoting its key, `"_x": prev.y`.

### What is written and what is implied

What a lens does to an instance is defined in [translation](translation.md), field by field. The rules below are derivations: what the authoring form writes into the compiled lens when the author says nothing. Each one exists to produce a rule of translation, listed under [what each derivation must produce](#what-each-derivation-must-produce), and is correct exactly when it does. A case translation does not settle is settled there first, never here.

- **Copies are implicit.** A field both schemas declare, that no mapping mentions, is copied. The copy is made as high as the two schemas agree: a field whose contents the target declares whole is copied whole, and one whose contents differ is descended into. A copy, like a move, must fit: the target field has to accept every value the source field may have, or the field must be mapped.
- **`...` and patterns declare nothing.** An open struct admits names it does not declare, as does a pattern constraint (`labels: [string]: string`), and a lens treats a name it only admits as absent from the schema: only a field with a predictable name is declared ([A4](translation.md#what-an-instance-may-contain)). A map both versions declare is copied whole, keys and all, but no mapping reads or writes a key under a pattern by name. To use one, declare it as an optional field in a minor version first, so that the values instances carry there land in it, and map from it in the lens that follows. A field one version declares and the other only admits is added or removed, exactly as between closed structs: it is never copied implicitly, and a major version's forward lens must move or drop a field it removed. A lens reads, drops and writes only fields its schemas declare.
- **What `...` and patterns admit is carried.** Fields an instance has under an open struct or a pattern constraint that its schema does not declare are not the lens's to translate: translation carries them around the lens, with their struct wherever the lens moves or embeds it whole, into the target's struct where it is open or has a pattern constraint that accepts them. It promotes one into a field the target declares when the value is an instance of it and the lens does not write that field; where the lens writes it, the lens's value stands. One it cannot place is set aside, with a lacuna. The same goes, in either direction, for a field the source declares that the lens leaves alone, where the target's struct is open and does not declare it ([fields no lens maps](invariants.md#fields-no-lens-maps)).
- **Optional sources are used only when present.** A copy, a move, a computed value or an `_each` that reads a field the source may omit is written only when the instance has it. Where the target requires the field, the author must say what to use when it is absent, with `_coalesce`; an `_each` has no fallback yet, so it maps an optional list only into a list the target does not require.
- **A struct is written where there is enough data for it.** A struct the target may omit is written where any of its content is written, and only where every field it requires is satisfied, written by the lens or filled by the target's default. The struct of the source it copies is content of its own, so translation keeps the form a struct had: absent stays absent, and empty stays empty. That applies to a struct copied whole, one the copy descends into, and a nested body (`q: {b: prev.q.a}`, or `q: {y: _drop}`). A struct filled from inside and outside an optional struct of the source, such as the backward lens of a move out of it, is written where any of its sources is present; a constant in it is content the struct always has.
- **A struct that cannot be written is not written.** Where some of a struct's content is present but a field it requires is not, the struct is not written. No lacuna is derived for the values that would have gone into it: the lens refers to them, so they have an effect on the target ([translation](translation.md)). With `q?: {a!: int, b?: int}` in 0.0 and `q?: {a!: int}`, `b?: int` in 1.0, `{b: 2}` translates back to `{}` with no lacuna, and `{q: {a: 1}, b: 2}` to `{q: {a: 1, b: 2}}`. An author who wants to report `b` writes a `DroppedField` with a `when`.
- **A struct the target requires is written always.** Copied from a struct the source may omit, it is `{}` where the instance lacks it, since an empty struct and an absent one carry the same information. Where it requires a field of its own that the instance lacks with it, the lens is not total and bind refuses it; `_coalesce(prev.q, {a: 0})` says what to write instead.
- **Removed fields must be accounted for.** In the forward direction, a field the source declares and the target does not must be moved somewhere or dropped. A forgotten rename is an error, not a silent loss. A struct the target lacks is one field: it is accounted for as a whole, unless a mapping reads something beneath it, in which case each of its other fields is. The one exception is an `_each` whose body copies a field of the element, `_each(prev.users, _item.id)`: the copy says what the element becomes, and the body has nowhere to write a drop, so the element's other fields are dropped by derivation, each with its `DroppedField` lacuna. An `_each` whose body is a block must account for them as any body does.
- **Required fields must be produced.** A field the target requires that no mapping and no copy produces is an error, naming the lens and the field.

### The backward lens

The derived backward lens is a derivation like those above, and must produce what [translation](translation.md) says for every field of the newer version.

The backward lens is derived from the forward lens:

- every move whose source is used once is inverted (`after: prev.before` forward derives `before: self.after` backward);
- every field the new version added is dropped, with a derived `DroppedField` lacuna saying so (a struct the new version added is dropped whole, with one lacuna about the struct, reported where it is present and contains more than its fields fill, whose value contains the fields beneath it), unless the old version's struct is open: there the field is left alone, and translation carries it into the old version as a field it does not declare, to be promoted again on the way forward unless the forward lens writes it. A field that a backward mapping reads part of is dropped all the same;
- a value moved into a struct that is not written, for want of a field the struct requires, goes with it, and no lacuna is derived: the lens refers to the value, which counts as an effect ([E3a](translation.md#structs-and-presence)). An author who wants one writes it in `BackwardLens`;
- fields both versions share are copied, as always.

What the author writes in `BackwardLens` overrides the derivation at the same key or beneath it. Writing `x: _drop` for a field the derivation would have moved suppresses the move, and writing it for a field the derivation would have left to translation drops the field, with its `DroppedField` lacuna. `_coalesce`, `_match` and `_each` have no derived inverse, so a forward lens that uses them usually needs a written backward lens.

### What each derivation must produce

| Derivation | The rule of translation it produces |
|---|---|
| Implicit copies: a field both schemas declare is copied | the field is mapped ([B1](translation.md#fields-the-source-declares)), so it never reaches [B6](translation.md#fields-the-source-declares), which would drop it with a `DroppedField` |
| Optional sources are used only when present: a mapping that reads an optional field is written under a presence test | nothing is written from an absent field ([B3](translation.md#fields-the-source-declares)), and an absent optional struct stays absent ([E1](translation.md#structs-and-presence)) |
| Required fields must be produced | a field the target requires with no default is written for every instance ([D3](translation.md#fields-only-the-target-declares)) |
| Removed fields must be accounted for | none: this is an authoring rule, which catches a forgotten rename, not a translation rule ([G3](translation.md#steps-and-direction)) |
| The backward lens inverts a move whose source is used once | the field is mapped ([B1](translation.md#fields-the-source-declares)) |
| The backward lens drops a field the newer version added, with a `DroppedField` | into a closed struct, the field is dropped with a lacuna ([B5](translation.md#fields-the-source-declares)), and a struct is dropped whole with one lacuna ([E2](translation.md#structs-and-presence)). Into an open struct, the field is left for translation to carry ([B4](translation.md#fields-the-source-declares)) |
| A drop derives a `DroppedField` | [B2](translation.md#fields-the-source-declares) |
| The condition a lacuna's mapping implies, and `when` replacing it | [F1–F4](translation.md#lacunas-the-lens-lists) |

## Lacunas

A lacuna records something a translation loses or guesses. The `lacunas` field of a lens is keyed exactly like the body, and each key lists the lacunas of that mapping:

```cue
ForwardLens: (prev): {
	self: {
		name: prev.name
		meta: {
			team: "unassigned"
		}
		count: _coalesce(prev.count, 0)
	}
	lacunas: {
		name: [{
			type:    LossyFieldMapping
			message: "names longer than 64 characters are truncated downstream"
			when:    len(prev.name) > 64
		}]
		meta: {
			team: [{
				type:    Placeholder
				message: "0.0 has no team; \"unassigned\" is a placeholder"
			}]
		}
		count: [{
			type:    Placeholder
			message: "count was absent; 0 is a placeholder"
		}, {
			type:    PrecisionLoss
			message: "counts above 1000 are rounded downstream"
			when:    prev.count > 1000
		}]
	}
}
```

A lacuna has a `type`, a `message`, and optionally a `when`. The types are `Placeholder`, `DroppedField`, `LossyFieldMapping`, `ChangedDefault`, `PrecisionLoss`, `AmbiguousMapping` and `Defaulted`.

A key must name a mapping the author wrote. A copy the author wants a lacuna on is written out as a move from the field to itself, as `name: prev.name` above.

**When a lacuna applies.** Without a `when`, a lacuna applies under the condition its mapping implies:

| Mapping | The lacuna applies when |
|---|---|
| constant; move or computed value reading only fields the source always has | always |
| move or computed value reading a field the source may omit | the fields it reads were present, so that it was written |
| `_coalesce` | the fallback was used |
| `_match` | the wildcard arm applied |
| `_drop` | the dropped field was present, and contained more than the source fills by itself: for a scalar, other than its default; for a struct, other than what its contents fill; for a list, not empty |

A `when` replaces the implied condition. It is a comparison or combination of source fields, built from the usual operators (`==`, `!=`, `<`, `>`, `<=`, `>=`, `&&`, `||`, `!`, `+`, `-`, `*`), `len` for the length of a string or list, and whole-number division (`quo`, `rem`, `div`, `mod`). Three rules govern the fields it reads:

- **A `when` that reads a field the source may omit concerns only the instances that have it.** `when: prev.count > 1000` above applies when `count` is present and exceeds 1000, and never when it is absent. The author does not test for presence.
- **A field the source may omit, named bare, tests its presence.** `when: prev.flag` applies to the instances that have `flag`, whatever its value. To test a bare optional field's value, compare it: `when: prev.flag == true`.
- **A required true-or-false field named bare is its value.** `when: prev.deprecated` applies when `deprecated` is true. Any other field named bare is an error: compare it.

**The fields a lacuna reports.** A lacuna reports the source fields its mapping reads and the target field it writes, each only where the translation has it. A move or computed value that reads a field the source may omit writes its target field only where the instance has what it reads, so a lacuna on it reports the target field only there. Without a `when`, such a lacuna applies only where the mapping writes, so an instance that lacks what it reads raises none; a `when` replaces that condition, as it does any other.

**Drops.** A drop derives a `DroppedField` lacuna by itself. A `DroppedField` lacuna declared on a drop replaces the derived message. A lacuna of another type on a drop is added beside the derived one. A drop of a struct derives one lacuna, about the struct, not one for each field beneath it. An empty struct or list carries no information: an empty container and an absent one are not told apart as data, so dropping an empty one raises no lacuna. Nor does dropping a value the source fills in by itself, its default or a struct of defaults: the filled value and absence are the same information ([translation](translation.md)). The implied condition compares each defaulted field with its default, so it grows with the schema, never with the data.

**Matches.** A wildcard arm must have a lacuna: one on the match's key without a `when`, which applies when the arm does. A lacuna on an arm other than the wildcard is written with a `when` naming the value, `when: prev.kind == "a"`. A match without a wildcard arm has no implied condition, so every lacuna on it needs a `when`.

**Inside `_each`.** A lacuna on a mapping in an `_each` body is keyed through the list, `items: {legacy: [...]}`, and through each list in turn for an `_each` inside another, `steps: {fields: {legacy: [...]}}`. Only the `DroppedField` refinement of a drop in the body is supported today; it applies to the drop's derived lacuna, which is reported once for the whole list, naming every element that had the field (`steps[0].fields[1].legacy`).

## What is not accepted yet

Each of these is refused with an error naming what to write instead, rather than compiled approximately:

- **A reference to the whole source instance from inside an `_each` body.** The body reads only `_item`, the innermost element.
- **An `_each` over a list the source may omit, into a list the target requires** (`l!: [...T]`, or a list with elements it must have). `_each` has no fallback for an absent list.
- **An `_each` body other than a block or a copy** of the element or a field of it: a computed value, `_match`, `_coalesce` or a constant ([#168](https://github.com/sdboyer/thema/issues/168)).
- **Lacunas inside `each`** other than the `DroppedField` refinement ([#103](https://github.com/sdboyer/thema/issues/103)).
- **A match passthrough into a target whose type refers to other fields.** The passthrough tests the value against the target's type, which must stand on its own to be restated; match every value with an arm instead.
- **List-to-map and map-to-list mappings** ([#102](https://github.com/sdboyer/thema/issues/102)).

## What it compiles to

The compiler produces the normal form that the tutorial shows: a `thema.Lineage` with schemas keyed by version and lenses keyed by edge. The normal form names a lens's instances after their versions: in the lenses between 0.0 and 1.0, `prev` is `v0_0` and `self` is `v1_0`, and decompiling names them `prev` and `self` again. Implicit copies are written out, a copy of an optional field or struct is written under a presence test, `_coalesce` and `_match` become one branch per case, `_each` becomes a loop over the list, and each lacuna becomes an entry of the lens's `lacunas` list with its condition and the fields it reports.

Every part of the normal form is positioned in the authoring file it came from. An error from the evaluator, from binding or from translation points at the author's line, and the compiler's own errors are worded in these terms: the file, the lens block and the mapping.

Binding a lineage proves every lens [total](invariants.md#lens-totality). Every form the compiler emits is one the proof decides, so a lineage that compiles binds.

## Layout

The authoring form has one layout: every block keeps its braces, a lens's block follows its parameter, `ForwardLens: (prev): {`, and every field has its own line, the body's mappings included. The formatter produces it, and decompiling a formatted file gives back its text exactly. A file in another layout compiles the same; formatting it is a layout change and nothing else.
