// Package contenthash computes the identity of a schema version in a lineage
// from its content: two SHA-256 digests, of its schema and of the lenses on
// the edge into it, each taken over a canonical form of that content.
//
// A version's ID is written <schema>:<lens>, each digest as its tag, a dot and
// 64 lowercase hex characters: g2.<hex> in generation 2. The tag names the generation of the
// canonical form the digest was taken over, and marks a digest computed with a
// CUE other than the one that generation was certified against (g2u.<hex>);
// see Generation and CertifiedCUE. Neither the tag nor hex contains the
// separators, so the ID splits unambiguously, and the hash is bare, with no
// algorithm prefix (sha256:...) whose colon would collide with the separator.
// A digest equals another only when generation, certification and hash all
// match.
//
// The schema digest covers what the schema means for the instances validated
// against it: the schema unified with the lineage's joinSchema. Not the
// version number (a version's position, which cutting a tip may change), nor
// the version's examples (documentation). Promoting an instance validated
// against a tip compares only this digest.
//
// The lens digest covers the lenses on the edge into the version: forward,
// from its predecessor, and backward, to it. It covers each lens's input,
// result and lacunas, not its from and to, which are again position. Of a
// lacuna, it covers what translation does with it, its type, its condition
// and the fields it reports, and not its message, which is prose: a derived
// lacuna's message names the version it drops a field from, so hashing it
// would make renumbering a predecessor change the lens, and rewording a
// message is not a fix to a published lens. Fixing a published lens changes
// the lens digest and leaves the schema digest alone.
// Only lenses that exist are hashed: a minor version's forward lens is
// implicit, so its edge has only the backward lens. The first version has no
// predecessor and no lenses; its lens digest is that of the empty edge, whose
// canonical form is {}: the constant sha256("{}"), computed like any other.
//
// Lenses are hashed from their syntax, not their evaluated value: lenses
// aren't concrete, and what they mean is the expressions they map input with.
// A lineage whose lenses are written in Go has no lens syntax to hash; this
// package sees only its CUE.
//
// The lineage is hashed as its author wrote it, not unified with
// thema.Lineage, whose kernel constraints would otherwise be hashed with every
// lens. Whether the author unified it in, embedded it, re-exported a lineage
// that does, or left it to thema is how the lineage was written or loaded, so
// what thema contributes is set aside before hashing (authored, in
// normalform.go), and a lineage has the same ID however it reached the hash.
// Only normalform.go knows where in it a version's schema and lenses are.
//
// What the canonical form is, and what it does and doesn't make equal, is
// described in canonical.go and pinned by the tests and the golden digests in
// testdata. Changing it changes stored identities: see the contenthash seam.
package contenthash

import (
	"crypto/sha256"
	"encoding/hex"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/ast"
	"cuelang.org/go/cue/ast/astutil"

	"github.com/sdboyer/thema/internal/cuetil"
)

// Digest is a SHA-256 digest of a canonical form, with the generation of that
// form and whether it was computed with the CUE the generation is certified
// against.
type Digest struct {
	Generation int
	Certified  bool
	Sum        [sha256.Size]byte
}

// digest returns the digest of the canonical form form, computed by the
// running binary.
func digest(form string) Digest {
	return Digest{Generation: Generation, Certified: certified(), Sum: sha256.Sum256([]byte(form))}
}

// String returns d as its tag, a dot and 64 lowercase hex characters.
func (d Digest) String() string {
	return tag(d.Generation, d.Certified) + "." + hex.EncodeToString(d.Sum[:])
}

// ID is the identity of a schema version: the digests of its schema and of the
// lenses on the edge into it.
type ID struct {
	Schema, Lens Digest
}

// String returns id as <schema>:<lens>.
func (id ID) String() string {
	return id.Schema.String() + ":" + id.Lens.String()
}

// VersionID returns the identity of version v of the lineage lin.
func VersionID(lin cue.Value, v Version) (ID, error) {
	var id ID
	sch, err := SchemaForm(lin, v)
	if err != nil {
		return id, err
	}
	lens, err := LensForm(lin, v)
	if err != nil {
		return id, err
	}
	return ID{Schema: digest(sch), Lens: digest(lens)}, nil
}

// SchemaForm returns the canonical form of version v's schema in the lineage
// lin, whose digest is the schema part of v's ID.
func SchemaForm(lin cue.Value, v Version) (string, error) {
	sch, err := versionSchema(authored(lin), v)
	if err != nil {
		return "", err
	}
	return Form(sch)
}

// Form returns the canonical form of v, the value as it is given: the form a
// schema's digest is taken over, of any value. Nothing is set aside first, as
// SchemaForm sets aside what thema contributes to a lineage.
func Form(v cue.Value) (string, error) {
	x, err := export(v)
	if err != nil {
		return "", err
	}
	return canonicalize(x)
}

// Sum returns the digest of the canonical form form, computed by the running
// binary.
func Sum(form string) Digest { return digest(form) }

// LensForm returns the canonical form of the lenses on the edge into version v
// of the lineage lin, whose digest is the lens part of v's ID: a struct with a
// forward and a backward field for the lenses there are, each containing the
// lens's source, result and lacunas fields.
func LensForm(lin cue.Value, v Version) (string, error) {
	fwd, back, err := versionLenses(authored(lin), v)
	if err != nil {
		return "", err
	}
	edge := &ast.StructLit{}
	for _, l := range []struct {
		name string
		edgeLens
	}{{"forward", fwd}, {"backward", back}} {
		if !l.lens.Exists() {
			continue
		}
		x, err := lensSyntax(l.lens, l.from, l.to)
		if err != nil {
			return "", err
		}
		edge.Elts = append(edge.Elts, &ast.Field{Label: ast.NewIdent(l.name), Value: x})
	}
	return canonicalize(edge)
}

// LensForms returns the canonical form of each lens on the edge into version
// v of the lineage lin on its own: forward, from v's predecessor, and
// backward, to it, each "" when the edge has no such lens. They tell which of
// an edge's lenses differs between two lineages whose lens digests differ.
// The digest is of [LensForm], not of these.
func LensForms(lin cue.Value, v Version) (forward, backward string, err error) {
	fwd, back, err := versionLenses(authored(lin), v)
	if err != nil {
		return "", "", err
	}
	var forms [2]string
	for i, l := range []edgeLens{fwd, back} {
		if !l.lens.Exists() {
			continue
		}
		x, err := lensSyntax(l.lens, l.from, l.to)
		if err != nil {
			return "", "", err
		}
		if forms[i], err = canonicalize(x); err != nil {
			return "", "", err
		}
	}
	return forms[0], forms[1], nil
}

// lensSyntax returns the exported content fields of the lens from version from
// to version to, as a struct: its source field, its result field (both named
// by their version, cuetil.LensParam) and its lacunas. The edge is the lens's
// position, which, like a schema's version, is not hashed. Each field is
// exported on its own, so a reference to the source is one that leaves the
// field, bound in a let CUE generates (let V0_0 = _).
func lensSyntax(lens cue.Value, from, to Version) (ast.Expr, error) {
	s := &ast.StructLit{}
	// The fields are named after the edge's versions, which is the lens's
	// position; the canonical form labels them by role instead.
	for _, f := range []struct{ name, label string }{
		{cuetil.LensParam(from[0], from[1]), "takes"},
		{cuetil.LensParam(to[0], to[1]), "returns"},
		{"lacunas", "lacunas"},
	} {
		fv := lens.LookupPath(cue.MakePath(cue.Str(f.name)))
		if !fv.Exists() {
			continue
		}
		x, err := export(fv)
		if err != nil {
			return nil, err
		}
		if f.name == "lacunas" {
			x = withoutMessages(x)
		}
		s.Elts = append(s.Elts, &ast.Field{Label: ast.NewIdent(f.label), Value: x})
	}
	return s, nil
}

// withoutMessages returns the exported lacunas x without each lacuna's
// message: what a lacuna does is its type, its condition and the fields it
// reports, and its message is prose about them. A derived lacuna's message
// names the version it drops a field from, which is position; and rewording a
// message is not a change to a published lens.
//
// A message is a field labeled message anywhere in the lacunas, wherever the
// lacuna is written: a struct in the list, under a comprehension, combined
// with thema.Lacuna, or bound in a let. The one place a field of that name is
// not a lacuna's is inside a reported field's value, the instance data a
// LacunaFieldRef points at, which is not descended into.
func withoutMessages(x ast.Expr) ast.Expr {
	return astutil.Apply(x, func(c astutil.Cursor) bool {
		f, ok := c.Node().(*ast.Field)
		if !ok {
			return true
		}
		switch name, _, _ := ast.LabelName(f.Label); name {
		case "message":
			c.Delete()
			return false
		case "value":
			return false
		}
		return true
	}, nil).(ast.Expr)
}
