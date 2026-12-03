# Translation

This page defines what translation does to each field of an instance, one step at a time, and when it raises a lacuna. It is the contract that consumers of translated data rely on, that every implementation of translation must meet (Go's `Instance.Translate`, and the Cap'n Proto engine of [#89](https://github.com/sdboyer/thema/issues/89) and [#90](https://github.com/sdboyer/thema/issues/90)), and that the authoring form's derivations must produce.

thema's behaviour is described in three layers:

1. **Translation**, this page: what happens to each field of an instance in a step, and whether it raises a lacuna.
2. **The lens language**: what a lens can say. Copies, moves, constants and computed values, `_drop`, `_coalesce`, `_match`, `_each`, and lacunas with `when`. See [the authoring form](authoring-form.md#lenses), and [lens totality](invariants.md#lens-totality) for what binding proves of a lens.
3. **Authoring derivations**: what the authoring form writes into a lens when the author says nothing. Implicit copies, the derived backward lens, implied presence tests, implied lacuna conditions and derived `DroppedField` lacunas. See [the authoring form](authoring-form.md#what-is-written-and-what-is-implied). A derivation is correct exactly when it produces what this page says.

A case this page does not settle is settled here first, before any derivation or lens rule changes to handle it.

**This page states the contract, not what main does today.** Each rule's **Main** column says whether thema's main branch implements it. Where it doesn't, the column names the issue or pull request that tracks the work, and the list under the table says what main does instead.

## Terms

- **Step.** One translation from an instance of a *source* version to an instance of the adjacent *target* version, forward or backward. A translation across several versions is a sequence of steps, each taking the previous step's result. A step either applies the lens for that pair of versions, or applies no lens ([G1](#steps-and-direction)).
- **Source field, target field.** A field of the step's source instance, and a field of the instance it produces. A field is named by its path from the instance's root: `meta.owner`.
- **Declared.** A schema declares a field when it names it: `a: T`, `a?: T` or `a!: T`, inside a struct the schema declares. Being admitted is not being declared:
  - a name that `...` admits is not declared ([#174](https://github.com/sdboyer/thema/pull/174));
  - a key that matches a pattern constraint, as in `labels: [string]: string`, is not declared ([A4](#what-an-instance-may-contain)). Only a field with a predictable name is.
  - Hidden fields, definitions and `let`s are not data, and are never part of an instance.
- **Undeclared data.** Fields an instance has that its schema does not declare: those admitted by `...` or matched by a pattern constraint.
- **Open and closed.** A struct the author wrote with `...` is open. Every other struct is closed: thema reads a plain struct as closed, as it reads one written with `close()` or as a definition.
- **Present.** A field is present when the instance has it. A field the lens *writes* is one it gives a value in the result it produces for this instance.
- **Carried, promoted, set aside.** What translation does with undeclared data around a step ([C](#undeclared-data)). A carried field keeps its path and stays undeclared. A promoted field lands in a field of the same name that the target declares. A field set aside is dropped, with a lacuna.

Five principles apply to every rule below:

- **Translation never fails** ([#57](https://github.com/sdboyer/thema/issues/57)). Every instance of the source version produces an instance of the target version. Binding proves this for every lens ([lens totality](invariants.md#lens-totality)), and translation handles undeclared data so that it cannot make a step fail. On main, a minor step can still fail on undeclared data ([G1](#steps-and-direction)).
- **Data with no effect on the target always raises a lacuna.** No value that an instance had disappears from a step without either having an effect on the target or a lacuna saying so. Dropping an empty struct or list is not dropping data ([E4](#structs-and-presence)), and neither is dropping a value the source schema fills in by itself (below).
- **A source value has an effect on the target when the lens refers to it.** The test for losing data is effect, not appearance: whether the value, or an expression computed from it, ends up in the target is not the question. A value the lens refers to anywhere raises no lacuna by itself: in a mapping, in a condition that decides which fields exist, or in a struct or arm the lens doesn't write for this instance. Which arms fire, and which fields are written, for a given instance doesn't enter into it; the answer depends only on what the lens is. A value the lens never refers to, and that translation can't carry, has no effect, and is set aside with a lacuna ([B5, B6](#fields-the-source-declares)). A lens that wants to report a value it refers to lists the lacuna itself.
- **A lost default loses nothing.** Where the source schema fills a field by itself when an instance omits it, the filled value and absence are the same point of the source's state space. Setting aside a value equal to that fill loses nothing, so it raises no lacuna. A scalar is compared with its default, or the constant the field is fixed to. A struct is compared with what its contents fill from `{}`: under `o?: {x: *1 | int}`, `{o: {x: 1}}` contains no more than `{o: {}}`, which contains no more than absence ([E4](#structs-and-presence)). A list's fill is `[]`. An optional field fills nothing, since a default written on one never reaches an instance ([field forms](invariants.md#field-forms)), so any value it has is more than its fill. Whether the instance's author wrote the value or the schema filled it is never asked: the two can't be told apart. Only the source schema's fill counts, never the target's, and undeclared data has none ([C](#undeclared-data)).
- **Direction doesn't matter.** Every rule applies the same way forward and backward ([G3](#steps-and-direction)), and every step has a lens both ways ([lenses go in both directions](#lenses-go-in-both-directions)).

One guideline, which settles most cases the rules leave open: **a refusal at bind follows from the target schema; a lacuna follows from the source schema.** A lens is refused when the target requires something it can't produce for some instance (D3, E4). Data the source has that a step can't deliver to the target is never a reason to refuse; it raises a lacuna (B5, B6, C3 to C5). It is a guideline, not a rule: where a row below says otherwise, the row applies.

## What an instance may contain

Validation decides what can reach a translation at all. It closes the schema, but keeps the author's `...`.

| Rule | Case | Outcome | Main |
|---|---|---|---|
| A1 | A field the schema doesn't declare, under the author's `...`, at any depth | Valid. The instance carries it into translation, as undeclared data ([C](#undeclared-data)). | yes |
| A2 | An undeclared field in a struct written without `...` | Invalid: thema reads a plain struct as closed. | yes |
| A3 | An undeclared field under `close()` or a definition | Invalid. | yes |
| A4 | A field matching a pattern constraint (`[string]: T`) | Valid when its value is an instance of `T`. It is undeclared data, carried like data under `...` ([C](#undeclared-data)). A lens never reads or writes a specific key under a pattern: it copies the map only whole (`labels: v0_0.labels`, since `labels` is named). To use a key, the author first declares an optional field for carried values to land in ([C2](#undeclared-data)), then maps from that field in a later version. | yes |
| A5 | A value its field constrains: a kind, a bound, a pattern, a validator such as `strings.MaxRunes`, or a disjunction of values | Valid when it meets every constraint on the field, as CUE evaluates them. | yes |
| A6 | A field absent from the instance | Valid when the field is optional or defaulted, and invalid when it is required ([field forms](invariants.md#field-forms)). A defaulted field is filled: every program reading the instance sees the default, wherever the field is, in a list element, a map value or an optional struct the instance has too, and a default that refers to another field takes that field's value in the instance. | [#295](https://github.com/sdboyer/thema/pull/295) |
| A7 | A JSON number with a fraction or an exponent, such as `1.5`, `1.0` or `1e2` | A float, never an int: invalid for a field that only an `int` satisfies, even when its value is integral. | yes |
| A8 | A JSON string with an escape that is not a character, such as an unpaired surrogate (`"\ud800"`) | Invalid: it is not a string. | yes |
| A9 | A JSON object that names a member twice, such as `{"id":"a","id":"a"}`, at any depth | Invalid, whether or not the values agree: it does not parse. JSON leaves what such an object means to each parser ([RFC 8259 §4](https://www.rfc-editor.org/rfc/rfc8259#section-4)), and I-JSON forbids it ([RFC 7493 §2.3](https://www.rfc-editor.org/rfc/rfc7493#section-2.3)), so no reading of it is the instance's. | no |

- A6: on main, `TypedInstance.Value` fills a default only where the schema alone has a place for it: not in a list element, a map value or an optional struct the instance has, and a default that refers to another field takes the value that field has in the schema alone, not in the instance ([#295](https://github.com/sdboyer/thema/pull/295)).
- A9: on main, CUE reads the object, unifying the values a name is given: two that agree are accepted as one, and two that conflict are refused as a conflict, not as data that does not parse ([#298](https://github.com/sdboyer/thema/issues/298)).

## Fields the source declares

Grouped by what the step's lens does with the field. A lens *maps* a field when it refers to the field or anything beneath it, anywhere in its result: in a value, or in a condition, including a struct or arm it doesn't write for this instance. It *drops* a field when a `DroppedField` lacuna it lists names the field. Steps without a lens are under [G1](#steps-and-direction).

The rules apply field by field, at every depth: a struct the lens refers to in part is mapped in that part, and each declared field beneath it that nothing refers to is a case of its own. A struct that nothing refers to, and that the target lacks, is dropped whole ([E2](#structs-and-presence)).

| Rule | Case | Outcome | Lacuna | Main |
|---|---|---|---|---|
| B1 | The lens maps it: copy, move, computed value, `_match`, `_each` | The target gets the mapped value. | Only those the lens lists, under the conditions in [F](#when-lacunas-fire). | yes |
| B2 | The lens drops it (`_drop`) | Dropped. | `DroppedField`, whenever the field was present, unless it was an empty struct or list ([E4](#structs-and-presence)) or contained only what the source fills by itself (a lost default loses nothing). | yes, except an open struct, or one with an optional struct or list beneath it: its derived condition compares it with `{}` alone |
| B3 | Optional in the source, absent from the instance | Nothing is written from it. A target that requires the field takes a fallback the lens supplies (`_coalesce`). | None from the mapping ([F2](#when-lacunas-fire)). | yes, except `_match` ([F5](#when-lacunas-fire), [#187](https://github.com/sdboyer/thema/issues/187)) |
| B4 | The lens doesn't map it; the target doesn't declare it; the target's struct at the same path is open, or has a pattern constraint that accepts the field | Carried, as undeclared data of the target, at its own path. On the way back it is promoted into the field the source declares ([C2](#undeclared-data)). | None. | yes |
| B5 | The lens doesn't map it; the target doesn't declare it; the target's struct is closed and no pattern constraint of it accepts the field, or the target has no struct at that path | Dropped. | `DroppedField`, raised by translation itself, whenever the field was present and contained more than the source fills by itself: one per struct per cause, naming each field and its value, as for C5. A `DroppedField` the lens lists for the field supersedes this one: it is raised instead, not as well. | yes |
| B6 | The lens doesn't map it; the target also declares it | Not copied. The target field is absent, takes its default ([D2](#fields-only-the-target-declares)), has the value the lens writes there without referring to the source's, or, where the target requires it with no default and nothing writes it, the lens is refused at bind ([D3](#fields-only-the-target-declares)). The source value is dropped. | `DroppedField`, as for B5, unless the target field has the source's own value. Where the lens writes its own value, the lacuna says so. | yes |

Leaving a field unmapped is not refused at bind for that reason alone. A lens must turn every instance of its source into a valid instance of its target; it need not account for how. The authoring form never reaches B6: it copies a field both versions declare implicitly. It reaches B5 only through its derived backward lens, which drops a field the older version lacks with a `DroppedField` of its own; going forward, an unmapped removed field is an error ([E0347](errors/E0347.md)).

Carrying into a field the target declares, promotion, is for undeclared data only ([C2](#undeclared-data)). A declared source field the lens leaves alone is never copied into a target field by translation.

## Undeclared data

Fields an instance has that its schema doesn't declare, under `...` ([A1](#what-an-instance-may-contain)) or a pattern constraint ([A4](#what-an-instance-may-contain)). Lenses never read or write them. Translation handles them around each step, with or without a lens, and the same way for a declared source field the lens doesn't map whose target struct is open ([B4](#fields-the-source-declares)).

| Rule | Case | Outcome | Lacuna | Main |
|---|---|---|---|---|
| C1 | The target's struct at the same path doesn't declare it, and is open or has a pattern constraint that accepts it: one matching its name, of which its value is an instance | Carried at its own path. | None. | yes |
| C2 | The target declares a field of that name, the lens wrote nothing there for this instance, and the value is an instance of the target field | Promoted into the declared field. A value that fits is promoted over the target's default. | None. | yes |
| C3 | The target declares it, the lens wrote nothing there, and the value is not an instance of the target field | Set aside. The target field is absent, or takes its default. This arises only where the target field is optional or has a default: the lens writes every field the target requires without a default ([D3](#fields-only-the-target-declares)), so C4 applies there. | `LossyFieldMapping`. Its `sourceFields` contain the carried field and its value, and its `targetFields` the declared target field and what it ended up as: absent, or its default. | yes |
| C4 | The target declares it, and the lens wrote that field | The lens's value wins. The carried value is discarded. | `DroppedField` for the discarded value. Any lacuna the lens lists on the field still fires. | yes |
| C5 | The target's struct is closed, doesn't declare it, and has no pattern constraint that accepts it | Set aside. | `DroppedField`: one per struct per cause, naming each field and its value. | yes |
| C6 | A target struct's contents come from one source struct as a whole, at another path: a move (`info: v0_0.meta`), an embed (`info: {v0_0.meta, x: 1}`), or a move with mappings beneath it | It follows the struct: carried to the target struct, where C1–C5 apply. Openness belongs to a struct, and taking a whole struct brings its undeclared data along. A struct assembled from parts of several source structs takes none: undeclared data keeps matching by path. | As C1–C5 at the new path. | yes |
| C7 | Inside list elements | Carried element by element, by index. Where the lens changes the list's length, undeclared fields on the indices that survive are kept, and only those on elements past the new length are set aside. | `DroppedField` for what is set aside. | yes |

Wherever undeclared data has no place in the target, because the target has no struct at its parent path, it is set aside with a `DroppedField`. Undeclared fields inside a struct that is dropped whole are part of the struct's value, which its own `DroppedField` reports ([E2](#structs-and-presence)).

C4 has a remedy for an author who wants to adopt a field that consumers already put in an open struct informally. Declare it optional first, so that carried values that fit are promoted (C2) and the rest are reported (C3), then make it required in a later version. Writing the new field with a lens value in the same step that introduces it discards what instances carried, since the field had no meaning its author defined until then.

For example, with 0.0 as `{a!: string, ...}` and 1.0 as `{a!: string, b?: bool, ...}`, and lenses that map only `a`:

| Step | Instance | Result | Lacuna |
|---|---|---|---|
| 0.0 → 1.0 | `{a: "x", b: true, z: 1}` | `{a: "x", b: true, z: 1}`: `b` promoted, `z` carried | none |
| 0.0 → 1.0 | `{a: "x", b: "s"}` | `{a: "x"}` | `LossyFieldMapping` on `b` (C3) |
| 1.0 → 0.0 | `{a: "x", b: false}` | `{a: "x", b: false}`: `b` carried as undeclared data (B4) | none |

## Fields only the target declares

Nothing in the source corresponds to them.

| Rule | Case | Outcome | Lacuna | Main |
|---|---|---|---|---|
| D1 | The lens writes a constant | That value. | Only one the lens lists. `Placeholder` is never raised by itself. | yes |
| D2 | The target has a default, and nothing writes the field | The default fills it, unless undeclared data is promoted over it ([C2](#undeclared-data)). | Only one the lens lists. `Defaulted` is never raised by itself. | yes |
| D3 | The target requires it, has no default, and nothing writes it | Refused at bind. | n/a | yes |
| D4 | Optional in the target, and nothing writes it | Absent. | None. | yes |

## Structs and presence

When a struct exists in the result, and how dropping one is reported.

| Rule | Case | Outcome | Lacuna | Main |
|---|---|---|---|---|
| E1 | An optional struct absent from the source | Absent from the target, never `{}`. A struct or list keeps the form the input had: absent stays absent, and empty stays empty. | None. | yes |
| E2 | A struct the target lacks, present in the source | Dropped whole. | One `DroppedField`, on the struct, whose value includes its contents. It replaces lacunas for the fields beneath it. An empty struct raises none (E4), nor does one that contains only what the source fills by itself. | yes |
| E3 | A target struct filled from inside and outside an optional source struct | Present when any of its content is written, under E3a. | As E3a. | yes |
| E3a | An optional target struct assembled from several sources | Written when at least one of its contents is written, *and* every field it requires is satisfied, written or filled by its default. Otherwise it is not written. | None by itself: the lens refers to every value that would have gone into the struct. Only a lacuna the lens lists. | yes |
| E4 | The target requires a struct that the source has as optional | `{}` is written when the source is absent, with whatever the struct's own defaults fill. An empty container and an absent one are not distinct information. Where that can't produce the struct for some instance, because it has a required field of its own that nothing fills when the source is absent, the lens is refused at bind, as for any required field it doesn't produce ([D3](#fields-only-the-target-declares)). The remedy is `_coalesce` with a struct fallback. | None. Dropping an empty struct or list never raises a lacuna. | yes |

**E3a**, a target struct exists when there is enough data for it to exist. For example, with 0.0 as `q?: {a!: int, b?: int}`, and 1.0 as `q?: {a!: int}` and `b?: int` (`b` moved out of `q`), the step back from 1.0 to 0.0 gives:

| 1.0 instance | 0.0 result | Lacuna |
|---|---|---|
| `{b: 2}` | no `q`: nothing supplies the required `q.a` | none |
| `{q: {a: 1}, b: 2}` | `q: {a: 1, b: 2}` | none |
| `{q: {a: 1}}` | `q: {a: 1}` | none |
| `{}` | no `q` | none |

`b` is not in the result, and raises no lacuna by itself: the lens refers to it, so it has an effect on the target. A lens that wants to report it lists a `DroppedField` with a `when` of its own, here `b` present and `q` absent, since 1.0's `q` being present implies its `a`. The derived backward lens lists none.

E3a applies to every optional target struct assembled from several sources, not only to a struct a field was moved out of. A lens expresses the guarded struct with `when`; a derived lens must produce it, and a written one must write it, or the lens is not total.

## When lacunas fire

### Lacunas the lens lists

| Rule | Case | Fires | Main |
|---|---|---|---|
| F1 | A move, computed value or constant from a required source, with no `when` | Always. | yes |
| F2 | A move or computed value from an optional source, with no `when` | Only when the source is present, so that the mapping wrote its field. | yes |
| F3 | `_coalesce`; `_match`; `_drop` | When the fallback was used; when the wildcard arm applied; when the dropped field was present and not an empty container ([E4](#structs-and-presence)). | yes, except F5 |
| F4 | A written `when` | The `when` replaces the implied condition entirely, so the lacuna can fire where the mapping wrote nothing. It then names no target field. | yes |
| F5 | `_match` on an absent optional source | Writes nothing, and raises no lacuna (B3, F2). | no: bug [#187](https://github.com/sdboyer/thema/issues/187) |

### Lacunas translation raises by itself

These are not listed by any lens. Translation raises them whatever lens the step applies, or with no lens.

| Lacuna | Raised for | Rule |
|---|---|---|
| `DroppedField` | a declared source field the lens doesn't map and translation can't carry, when present and containing more than the source fills by itself, unless the lens lists a `DroppedField` for it; including one the target declares and the lens writes its own value for | [B5, B6](#fields-the-source-declares) |
| `LossyFieldMapping` | undeclared data that a declared target field doesn't accept | [C3](#undeclared-data) |
| `DroppedField` | undeclared data discarded for the value the lens wrote | [C4](#undeclared-data) |
| `DroppedField` | undeclared data set aside: a closed target struct, no struct to carry it in, or a list element past the new length | [C5, C7](#undeclared-data) |

Go's `Translate` raises all of these ([G4](#which-implementation-defines-translation)). A value the lens refers to is never among them, whether or not anything that refers to it is written for this instance.

Today on main:

- **F5.** `{}` translates to the wildcard arm's constant, and raises the wildcard's lacuna.

### How a lacuna is written

Every implementation writes a lacuna's field references the same way, so that two implementations that raise the same lacuna produce the same bytes.

| Rule | Case | Outcome | Main |
|---|---|---|---|
| F6 | A field reference's `value` | JSON-shaped data: `null`, a boolean, a number, a string, a list or an object. An object's keys are ordered by the Unicode code points of their labels (`{"10": 1, "9": 2, "Z": 3, "a": 4, "a-b": 5, "b": 6, "é": 7}`), whatever order the instance had them in. A list's elements keep their order. | yes |
| F7 | A field reference's `path` | A CUE path, in the form CUE prints one. Labels are joined by `.` (`meta.owner`). A list index is `[i]`, written right after the list (`items[0].name`). A label that is not a CUE identifier, or that starts with `_` or `#`, is a double-quoted CUE string, with `"` and `\` escaped: `"a-b".c`, `"1a"`, `"_x"`, `""`, `"x\"y"`. An identifier is letters, including any Unicode letter, digits, `_` and `$`, not starting with a digit; it is never quoted, a keyword included: `é`, `$a`, `for`. | for the paths the authoring form derives, yes, except inside `_each`; for a path a lens lists, no |

`TestLacunaEncoding` checks Go against F6 and against the forms of F7.

Today on main:

- **F6.** Go decodes a value into Go data and encodes it with `encoding/json`, which orders an object's keys this way.
- **F7.** A derived `DroppedField` outside `_each` names its field as CUE prints the path. A path a lens lists is reported as the lens writes it, and [E0405](errors/E0405.md) requires only that it parse as a CUE path, so `"a".b` is reported as written, not as `a.b`. A derived drop inside an `_each` body, of a label that is not an identifier, fails to build: the authoring compiler writes the quoted label into the path's string literal unescaped.

## Steps and direction

| Rule | Case | Outcome | Main |
|---|---|---|---|
| G1 | A step forward to the next minor version | No lens: the instance is already an instance of the successor. Undeclared data follows [C](#undeclared-data), so a closed struct of the successor sets aside what it can't contain. | yes |
| G2 | Defaults in the input | Before the first step, the data is unified with its own schema, so non-optional fields with defaults are filled, and they appear in the output. | yes |
| G3 | Direction | The same rules apply forward and backward. Nothing depends on which way a step goes. | yes, for each rule main implements |

Forward and backward lenses differ only in what the authoring form derives for them. Its rule that a forward lens must account for every field the newer version removes ([E0347](errors/E0347.md)) guards against a forgotten rename. It is an authoring rule, not a translation rule.

### Lenses go in both directions

Every pair of adjacent versions has a lens in each direction, and a lineage cannot declare that it is translated only one way. thema will never add that.

Some consumers do translate only one way. An HTTP API might translate requests only forward, to the version its service implements, and responses only backward, to the version a client asked for. But which direction is needed is not a stable fact about a lineage. A staged rollout, for one, can suddenly flip it. A universal invariant that lenses go both ways keeps thema cleaner, safer and simpler to implement than one that varies with how a lineage is used.

The cost is that some lenses are written and never run. Type checkers have always rejected useful programs for the sake of consistency, clarity and simplicity, and this is the same trade. Forced guidance always carries at least a hint of paternalism. But even when one direction of a lens is never used, the best moment to work out how it would go is while writing the other direction. That is when the author is most likely to have the relevant context in mind.

## Which implementation defines translation

| Rule | Case | Outcome | Main |
|---|---|---|---|
| G4 | Which implementation defines this page | Go's `Instance.Translate`. The CUE `thema.Translate` pseudofunction in `translate.cue` translates declared fields only; bringing it to parity is a subordinate goal. | the gap is tracked in [#198](https://github.com/sdboyer/thema/issues/198) |

Go's `Translate` evaluates the CUE pseudofunction for the lenses, then carries, promotes and sets aside undeclared data around each step, and raises the automatic lacunas; the pseudofunction does neither.
