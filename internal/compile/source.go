package compile

import (
	"errors"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"cuelang.org/go/cue/ast"
	cerrors "cuelang.org/go/cue/errors"
	"cuelang.org/go/cue/literal"
	"cuelang.org/go/cue/parser"
	"cuelang.org/go/cue/token"

	"github.com/sdboyer/thema"
	"github.com/sdboyer/thema/diag"
	"github.com/sdboyer/thema/internal/compat"
	"github.com/sdboyer/thema/internal/embedreg"
)

// Ext is the extension of authoring files.
const Ext = ".thema"

// The fields of a version file.
const (
	fieldSchema   = "Schema"
	fieldForward  = "ForwardLens"
	fieldBackward = "BackwardLens"
)

// File is one authoring file: its path relative to the lineage's directory,
// and its text.
type File struct {
	Path string
	Text []byte
}

// The layout of a lineage's directory: the tip at its top, and the frozen
// versions under history/.
const (
	// TipFile is the tip: the version being worked on. Its version is never
	// written; it is derived against the newest frozen version.
	TipFile = "tip" + Ext
	// HistoryDir contains the frozen versions, one <major>.<minor>.thema each.
	HistoryDir = "history"
	// TipName is the tip's name where a version's number would be: in
	// messages, and in output that names versions. The tip has no number
	// until it is cut.
	TipName = "tip"
)

// The names a lens gives its two instances. In every version file, self is an
// instance of the file's own version and prev one of the version before it: a
// ForwardLens takes prev and produces self, and a BackwardLens takes self and
// produces prev.
const (
	paramSelf = "self"
	paramPrev = "prev"
)

// Load reads the authoring files of the lineage in dir: every file with [Ext]
// in dir and in dir/history. The lineage's name is dir's base name. Whether
// the files are laid out as a lineage is for the compiler to say, so that
// every misplaced file is reported with the others.
//
// With [HistoryAt] another directory, the files under history/ are read
// from its history/ in place of dir's, and given the same File.Path,
// history/<major>.<minor>.thema. A file with [Ext] in dir/history as well is
// then an error (E0629): the lineage would have two histories. The options
// are checked as compiling checks them, so that what Load accepts compiles
// with the same options.
func Load(fsys fs.FS, dir string, opts ...Option) (name string, files []File, err error) {
	o, err := apply(opts)
	if err != nil {
		return "", nil, err
	}
	top, err := themaFiles(fsys, dir, false)
	if err != nil {
		return "", nil, err
	}
	own := path.Join(dir, HistoryDir)
	hist := own
	if o.setHistory {
		hist = path.Join(o.history, HistoryDir)
	}
	if hist != own {
		var stray []string
		switch stray, err = themaFiles(fsys, own, true); {
		case err != nil:
			return "", nil, err
		case len(stray) > 0:
			return "", nil, diag.New(diag.E0629).
				Headlinef("%s contains %s files, but the lineage's history is %s", own, Ext, hist).
				Notef(token.NoPos, "it contains %s", strings.Join(stray, ", ")).
				Helpf("keep the lineage's history in one directory, %s", hist).
				Err()
		}
	}
	versions, err := themaFiles(fsys, hist, true)
	if err != nil {
		return "", nil, err
	}
	for _, d := range []struct {
		dir, as string
		names   []string
	}{{dir, "", top}, {hist, HistoryDir, versions}} {
		for _, n := range d.names {
			p := path.Join(d.dir, n)
			b, err := fs.ReadFile(fsys, p)
			if err != nil {
				return "", nil, diag.New(diag.E0601).Headlinef("%s cannot be read", p).Detail(diag.OSReason(err)).Err()
			}
			files = append(files, File{Path: path.Join(d.as, n), Text: b})
		}
	}
	if err := o.check(files); err != nil {
		return "", nil, err
	}
	return path.Base(dir), files, nil
}

// themaFiles lists the names of the files with [Ext] in d, a directory of
// fsys. A missing d lists none when optional: a lineage with no history/ has
// no versions to read.
func themaFiles(fsys fs.FS, d string, optional bool) ([]string, error) {
	ents, err := fs.ReadDir(fsys, d)
	if err != nil {
		if optional && errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, diag.New(diag.E0601).Headlinef("%s cannot be read", d).Detail(diag.OSReason(err)).Err()
	}
	var names []string
	for _, e := range ents {
		if !e.IsDir() && strings.HasSuffix(e.Name(), Ext) {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

// An Option configures how a lineage's files are compiled.
type Option func(*options)

type options struct {
	// at is the directory the files are positioned under, when setAt.
	at    string
	setAt bool
	// history is the directory the files under history/ are positioned
	// under instead, when setHistory.
	history    string
	setHistory bool
}

// At positions the lineage's files under dir: each is parsed under
// path.Join(dir, File.Path), which every position in the normal form, and in
// the diagnostics of evaluating and binding it, then names. dir is a path of
// an fs.FS (fs.ValidPath): relative and slash-separated, never a filepath
// path. Without At, a file is positioned at its File.Path, relative to the
// lineage's directory. The layout checks, and the headlines that name a
// file, use File.Path either way.
func At(dir string) Option {
	return func(o *options) { o.at, o.setAt = dir, true }
}

// HistoryAt keeps the lineage's history, its frozen versions, in dir/history
// in place of the lineage's own directory's, for a tool that keeps history
// apart from the tip, in a tree of its own. [Load] reads the versions from
// there. Compiling, each file under history/ is positioned under dir in place
// of the directory [At] gives: it is parsed under path.Join(dir, File.Path),
// so history/0.0.thema is positioned as dir/history/0.0.thema. dir is a path
// of an fs.FS, as At's is. The other files are positioned as At, or its
// absence, says.
func HistoryAt(dir string) Option {
	return func(o *options) { o.history, o.setHistory = dir, true }
}

// resolve applies opts and checks them against the lineage's files.
func resolve(opts []Option, files []File) (options, error) {
	o, err := apply(opts)
	if err != nil {
		return o, err
	}
	return o, o.check(files)
}

// apply applies opts and checks the directories they give.
func apply(opts []Option) (options, error) {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	if o.setAt {
		if err := checkDir(o.at, atWhat, atHelp); err != nil {
			return o, err
		}
	}
	if o.setHistory {
		if err := checkDir(o.history, historyWhat, historyHelp); err != nil {
			return o, err
		}
	}
	return o, nil
}

// check checks o against the lineage's files.
func (o options) check(files []File) error {
	// thema tells its own CUE from an author's by the file a position names
	// (embedreg.IsKernelFile). Its roots are absolute, so no valid path falls
	// under them; were one to, every position in the lineage would read as
	// thema's, and none could be a diagnostic's primary.
	for _, f := range files {
		name := o.name(f)
		if !embedreg.IsKernelFile(name) {
			continue
		}
		dir, what, help := o.at, atWhat, atHelp
		if o.inHistory(f) {
			dir, what, help = o.history, historyWhat, historyHelp
		}
		return diag.New(diag.E0625).
			Headlinef("%q would position %s in thema's own CUE", dir, what).
			Notef(token.NoPos, "%s is a file of thema's own CUE module", name).
			Help(help).
			Err()
	}
	return nil
}

// What At's and HistoryAt's directories position, and what to pass in place
// of one that can't.
const (
	atWhat      = "the lineage's files"
	atHelp      = "pass the lineage's directory as a path of its fs.FS, such as operations/get/query"
	historyWhat = "the lineage's history"
	historyHelp = "pass the directory its history/ is in as a path of its fs.FS, such as .history/operations/get/query"
)

// checkDir refuses dir, the directory to position what under, when it isn't
// a path of an fs.FS; help says what to pass.
func checkDir(dir, what, help string) error {
	if fs.ValidPath(dir) && !strings.Contains(dir, `\`) {
		return nil
	}
	return diag.New(diag.E0625).
		Headlinef("%q is not a directory to position %s under", dir, what).
		Note(token.NoPos, "the directory is a path of an fs.FS: relative and separated by /, with no . or .. elements").
		Help(help).
		Err()
}

// inHistory reports whether f is positioned by HistoryAt: it is under
// history/, and HistoryAt was given.
func (o options) inHistory(f File) bool {
	return o.setHistory && strings.HasPrefix(f.Path, HistoryDir+"/")
}

// name is the name f is parsed under, which its positions carry.
func (o options) name(f File) string {
	switch {
	case o.inHistory(f):
		return path.Join(o.history, f.Path)
	case o.setAt:
		return path.Join(o.at, f.Path)
	default:
		return f.Path
	}
}

// versionFile matches a frozen version's path: history/<major>.<minor>.thema.
var versionFile = regexp.MustCompile(`^` + HistoryDir + `/(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\` + Ext + `$`)

// misplacedVersion matches a version file at the top of the lineage's
// directory, where only the tip belongs.
var misplacedVersion = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\` + Ext + `$`)

// splitLayout sorts a lineage's files into its history and its tip, which is nil
// when there is no tip.thema. Every file that is neither is an error.
func splitLayout(files []File) (history []File, tip *File, err error) {
	var errs cerrors.Error
	for _, f := range files {
		switch {
		case f.Path == TipFile:
			if tip != nil {
				errs = cerrors.Append(errs, diag.New(diag.E0204).
					Headlinef("the lineage has two %s", TipFile).
					Help("a lineage has one tip").
					Err())
				continue
			}
			tip = &f
		case versionFile.MatchString(f.Path):
			history = append(history, f)
		case misplacedVersion.MatchString(f.Path):
			errs = cerrors.Append(errs, diag.New(diag.E0148).
				Headlinef("%s is a numbered version at the top of the lineage's directory", f.Path).
				Note(token.NoPos, "the top of the lineage's directory contains only the tip, "+TipFile+"; numbered versions are frozen, and live under "+HistoryDir+"/").
				Helpf("move it to %s/%s", HistoryDir, f.Path).
				Err())
		default:
			errs = cerrors.Append(errs, diag.New(diag.E0101).
				Headlinef("%s is not a version file", f.Path).
				Helpf("a lineage's directory contains its tip, %s, and its frozen versions under %s/, each named <major>.<minor>%s", TipFile, HistoryDir, Ext).
				Err())
		}
	}
	if errs != nil {
		return nil, nil, errs
	}
	return history, tip, nil
}

// A version is one parsed version file.
type version struct {
	// v is the version's number: from its file name for a frozen version,
	// and derived for the tip.
	v thema.SyntacticVersion
	// tip marks the tip, whose version is derived.
	tip  bool
	path string
	file *ast.File
	tf   *token.File
	// The file's three fields. forward and backward may be nil.
	schema, forward, backward *ast.Field
	// imports are the file's imports, each of one of CUE's builtin packages.
	imports []*ast.ImportSpec
}

// header is the position of the start of the file, where constructs the file
// implies but does not spell out are positioned.
func (v *version) header() token.Pos {
	return v.tf.Pos(0, token.NoRelPos)
}

// end is the position of the last character of the file's last declaration,
// after which a block the file lacks, such as a lens, would be written. It is
// on that character, not past it, so that an editor has something on the
// line to mark.
func (v *version) end() token.Pos {
	if n := len(v.file.Decls); n > 0 {
		p := v.file.Decls[n-1].End()
		return p.File().Pos(p.Offset()-1, token.NoRelPos)
	}
	return v.header()
}

// usedImports returns the import specs that references within f resolve to.
func usedImports(f *ast.Field) map[*ast.ImportSpec]bool {
	used := make(map[*ast.ImportSpec]bool)
	ast.Walk(f, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok {
			if spec, ok := id.Node.(*ast.ImportSpec); ok {
				used[spec] = true
			}
		}
		return true
	}, nil)
	return used
}

// importDecls is the version file's imports, as a declaration, or none.
func (v *version) importDecls() []ast.Decl {
	if len(v.imports) == 0 {
		return nil
	}
	return []ast.Decl{&ast.ImportDecl{Specs: v.imports}}
}

// schemaField is the version's Schema field under the normal form's name,
// schema, at the authored field's position, with its comments.
func (v *version) schemaField() *ast.Field {
	f := *v.schema
	f.Label = at(v.schema.Label.Pos(), ast.NewIdent(normalSchema))
	return &f
}

// parseVersion parses one version file: a frozen version, whose name gives
// its version, or the tip, whose version is derived later. Its contents are at
// most a schema, a forward block and a backward block.
//
// The file is parsed under name, which every position in it carries. A
// node's token.File also carries its language version and experiments
// (#64), so the name is chosen here, once, and never rewritten.
func parseVersion(f File, name string, tip bool) (*version, error) {
	af, err := parser.ParseFile(name, f.Text, parser.ParseComments)
	if err != nil {
		return nil, diag.Convert(err, diag.Context{Op: diag.OpCompile, Generic: diag.E0102})
	}
	v := &version{path: f.Path, tip: tip, file: af, tf: af.Pos().File()}
	if m := versionFile.FindStringSubmatch(f.Path); m != nil {
		major, _ := strconv.ParseUint(m[1], 10, 64)
		minor, _ := strconv.ParseUint(m[2], 10, 64)
		v.v = thema.SV(uint(major), uint(minor))
	}

	const only = "a version file has only Schema, ForwardLens and BackwardLens"
	fields := []string{fieldSchema, fieldForward, fieldBackward}
	var errs cerrors.Error
	report := func(code diag.Code, p token.Pos, format string, args ...any) *diag.B {
		b := diag.New(code).At(p).Headlinef(format, args...)
		errs = cerrors.Append(errs, b.Err())
		return b
	}
	for _, d := range af.Decls {
		switch d := d.(type) {
		case *ast.Package:
			report(diag.E0103, d.Pos(), "%s has a package clause", f.Path).Help("a version file is not a CUE package; remove the clause")
		case *ast.ImportDecl:
			for _, spec := range d.Specs {
				path, _ := literal.Unquote(spec.Path.Value)
				switch {
				case !compat.IsBuiltinPackage(path):
					report(diag.E0143, spec.Pos(), "%s imports %s, which is not one of CUE's builtin packages", f.Path, path).
						Help("a version file imports only CUE's builtin packages, such as strings, list or time")
				case spec.Name != nil:
					report(diag.E0105, spec.Pos(), "%s imports %s under another name, %s", f.Path, path, spec.Name.Name).
						Help("import a package by its own name")
				default:
					v.imports = append(v.imports, spec)
				}
			}
		case *ast.CommentGroup:
		case *ast.Field:
			name, _, err := ast.LabelName(d.Label)
			if err != nil {
				report(diag.E0105, d.Pos(), "%s has a field whose label is not a name", f.Path).Help(only)
				continue
			}
			var slot **ast.Field
			switch name {
			case fieldSchema:
				slot = &v.schema
			case fieldForward:
				slot = &v.forward
			case fieldBackward:
				slot = &v.backward
			default:
				b := report(diag.E0105, d.Pos(), "%s is not a field of a version file", name)
				if want, ok := diag.Suggest(name, fields); ok {
					b.Helpf("did you mean %s?", want)
				} else {
					b.Help(only)
				}
				continue
			}
			if *slot != nil {
				report(diag.E0106, d.Pos(), "%s declares %s twice", f.Path, name).Note((*slot).Pos(), "first declared here")
				continue
			}
			if name != fieldSchema {
				if _, ok := d.Value.(*ast.StructLit); !ok {
					report(diag.E0107, d.Value.Pos(), "%s is not a struct", name).Helpf("write %s", lensShape(name))
					continue
				}
			}
			errs = cerrors.Append(errs, noShorthand(d))
			*slot = d
		default:
			report(diag.E0105, d.Pos(), "%s has a declaration that is not a field", f.Path).Help(only)
		}
	}
	if v.schema != nil {
		// An import serves the schema: a lens calls the strings functions
		// without one, so an import the schema does not use has no purpose.
		used := usedImports(v.schema)
		var keep []*ast.ImportSpec
		for _, spec := range v.imports {
			if used[spec] {
				keep = append(keep, spec)
				continue
			}
			path, _ := literal.Unquote(spec.Path.Value)
			report(diag.E0147, spec.Pos(), "%s imports %s, which its Schema does not use", f.Path, path).
				Help("remove the import: a lens calls the strings functions without one")
		}
		v.imports = keep
	}
	if v.schema == nil {
		report(diag.E0108, v.header(), "%s declares no Schema", f.Path).Help("every version file declares Schema: {...}")
	}
	if errs != nil {
		return nil, errs
	}
	return v, nil
}

// noShorthand rejects CUE's struct shorthand on a version file's top-level
// field: Schema: a: int collapses the field into one line, and the file's
// three fields are written with their braces so that each reads as the block
// it is. A lens block is written as its parameter, ForwardLens: (prev): {...},
// which is CUE's shorthand for a struct containing one field labeled (prev);
// the braces it keeps are its parameter's. Beneath them the shorthand is
// accepted; Format expands it. The parser leaves a shorthand's struct without
// a brace position.
func noShorthand(f *ast.Field) cerrors.Error {
	outer, _, _ := ast.LabelName(f.Label)
	if outer == fieldSchema {
		inner := shorthand(f)
		if inner == nil {
			return nil
		}
		label, _, _ := ast.LabelName(inner.Label)
		return shorthandErr(inner, outer, label, outer, "a version file's three fields keep their braces, so that each reads as the block it is")
	}
	// A lens block's own shorthand is its parameter's, and the braces it
	// keeps are the ones after the parameter, whether or not the block's own
	// are written. A block whose parameter is missing or not alone is
	// lensBlock's to report.
	s, ok := f.Value.(*ast.StructLit)
	if !ok {
		return nil
	}
	var param *ast.Field
	for _, d := range s.Elts {
		switch d := d.(type) {
		case *ast.CommentGroup:
		case *ast.Field:
			if _, ok := d.Label.(*ast.ParenExpr); !ok || param != nil {
				return nil
			}
			param = d
		default:
			return nil
		}
	}
	if param == nil {
		return nil
	}
	body := shorthand(param)
	if body == nil {
		return nil
	}
	label, _, _ := ast.LabelName(body.Label)
	return shorthandErr(body, outer+": "+exprText(param.Label.(*ast.ParenExpr)), label, outer, "a lens keeps the braces after its parameter, so that it reads as a function of it")
}

// shorthand is the one field of f's value when that is CUE's shorthand,
// a: b: c, and nil otherwise.
func shorthand(f *ast.Field) *ast.Field {
	s, ok := f.Value.(*ast.StructLit)
	if !ok || s.Lbrace.IsValid() || len(s.Elts) != 1 {
		return nil
	}
	inner, _ := s.Elts[0].(*ast.Field)
	return inner
}

// shorthandErr is the E0109 for inner, written as prefix: inner: ..., in the
// version file's field block, with why as its note.
func shorthandErr(inner *ast.Field, prefix, label, block, why string) cerrors.Error {
	return diag.New(diag.E0109).At(inner.Pos()).
		Headlinef("%s: %s: ... is CUE's struct shorthand, which a version file's %s does not use", prefix, label, block).
		Note(token.NoPos, why).
		Helpf("write %s: {%s: ...}", prefix, label).
		Err()
}

// parseVersions parses the frozen versions and orders them, which must be
// contiguous: each the next minor version of its predecessor, or the first
// version of the next major. There may be none.
func parseVersions(files []File, o options) ([]*version, error) {
	var errs cerrors.Error
	var vs []*version
	for _, f := range files {
		v, err := parseVersion(f, o.name(f), false)
		if err != nil {
			errs = cerrors.Append(errs, cerrors.Promote(err, ""))
			continue
		}
		vs = append(vs, v)
	}
	if errs != nil {
		return nil, errs
	}
	sort.Slice(vs, func(i, j int) bool { return vs[i].v.Less(vs[j].v) })
	for i, v := range vs {
		var want thema.SyntacticVersion
		if i > 0 {
			prev := vs[i-1].v
			if v.v == prev {
				return nil, diag.New(diag.E0204).At(v.header()).
					Headlinef("%s and %s both declare %s", vs[i-1].path, v.path, vname(v.v)).
					Note(vs[i-1].header(), "the other is here").
					Helpf("a version has one file, under %s/", HistoryDir).
					Err()
			}
			if v.v[0] == prev[0] {
				want = thema.SV(prev[0], prev[1]+1)
			} else {
				want = thema.SV(prev[0]+1, 0)
			}
		}
		if v.v != want {
			b := diag.New(diag.E0205).At(v.header()).
				Headlinef("%s skips a version: after %s comes %s", v.path, vname(vs[max(i-1, 0)].v), vname(want))
			if i == 0 {
				b.Headlinef("%s is not the first version: a lineage starts at v0.0", v.path)
			}
			return nil, b.Helpf("rename the file %s/%s%s, or add the versions between", HistoryDir, want, Ext).Err()
		}
	}
	return vs, nil
}

// noHistory is the error for a lineage with no frozen versions, on a path
// that reads only history/.
func noHistory() error {
	return diag.New(diag.E0110).
		Headlinef("the lineage has no versions under %s/", HistoryDir).
		Notef(token.NoPos, "binding reads the frozen versions under %s/ and ignores the tip; a lineage whose only version is its tip binds only on the development path", HistoryDir).
		Helpf("cut the tip to %s/0.0%s", HistoryDir, Ext).
		Err()
}

// noTip is the error for a lineage with no tip, on a path that needs it.
func noTip() error {
	return diag.New(diag.E0149).
		Headlinef("the lineage has no %s", TipFile).
		Notef(token.NoPos, "the tip is the version being worked on, and is always present: after a cut it equals the newest version in %s/", HistoryDir).
		Helpf("add %s, starting from a copy of the newest version's Schema", TipFile).
		Err()
}
