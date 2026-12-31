package convert

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"cuelabs.dev/go/oci/ociregistry/ocimem"
	"cuelabs.dev/go/oci/ociregistry/ociserver"
	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"
	"cuelang.org/go/cue/load"
	"cuelang.org/go/mod/modconfig"
	"cuelang.org/go/mod/modfile"
	"cuelang.org/go/mod/modregistry"
	"cuelang.org/go/mod/module"
	"github.com/pmezard/go-difflib/difflib"
	"golang.org/x/mod/semver"
	"sigs.k8s.io/yaml"
)

// nextShapeDir has the shared module under its new name. It has no release yet, so for its first
// one the tests compare it with the newest release of shapeModule, whose place it takes.
const nextShapeDir = "../packages/shape"

// The tests TestRelease... compare the shared module of the working tree with its newest
// release. "What may change in v0" in README.md has the rule. The jobs test and release
// run them.

var update = flag.Bool("update", false, "write the file that records how the output differs from the newest release of the shared module")

// TestReleaseInterface finds a change of the shared module that can stop a package or a site
// that works with the newest release. In v0 it has to be in the record, and from v1 on it is
// refused.
func TestReleaseInterface(t *testing.T) {
	version, released := newestRelease(t)
	t.Logf("compare %s with %s %s", nextShapeModule, shapeModule, version)
	changes, err := interfaceChanges(released, nextShapeDir)
	if err != nil {
		t.Fatal(err)
	}
	record := interfaceRecord("testdata", version)
	if *update {
		if err := writeRecord(record, strings.Join(changes, "")); err != nil {
			t.Fatal(err)
		}
	}
	if err := checkInterface(record, version, changes); err != nil {
		t.Error(err)
	}
}

// checkInterface refuses changes that can stop a caller of the release version: in v0 those
// that are not exactly in the record, and from v1 on every one.
func checkInterface(record, version string, changes []string) error {
	if semver.Major(version) != "v0" && len(changes) > 0 {
		return fmt.Errorf("only a new major version may break a caller of %s:\n%s", version, strings.Join(changes, ""))
	}
	return checkRecord(record, strings.Join(changes, ""))
}

// TestReleaseOutput renders every component with the working tree and with the newest
// release. A difference has to be in the record.
func TestReleaseOutput(t *testing.T) {
	version, released := newestRelease(t)
	packages, err := filepath.Glob("../packages/*")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, dir := range packages {
		if name := filepath.Base(dir); name != filepath.Base(shapeDir) && name != filepath.Base(nextShapeDir) {
			names = append(names, name)
		}
	}
	t.Logf("compare %s with %s %s", nextShapeModule, shapeModule, version)
	changes := outputChanges(outputs(t, released, names, true), outputs(t, nextShapeDir, names, false))
	record := outputRecord("testdata", version)
	if *update {
		if err := writeRecord(record, changes); err != nil {
			t.Fatal(err)
		}
	}
	if err := checkRecord(record, changes); err != nil {
		t.Error(err)
	}
}

// newestRelease returns the newest release of the shared module with the major version of
// the working tree, and a directory with its files. It asks the registry, since a site
// takes the module from there. No release fails the test, since a skipped one would hide
// that nothing was compared.
func newestRelease(t *testing.T) (version, dir string) {
	t.Helper()
	registry := cmp.Or(os.Getenv("CUE_REGISTRY"), "packages.holos.run=quay.io/holos-run")
	version, dir, err := fetchNewest(t.Context(), registry, t.TempDir())
	if err != nil {
		t.Fatalf("find the newest release of %s: %v", shapeModule, err)
	}
	return version, dir
}

func fetchNewest(ctx context.Context, registry, dir string) (string, string, error) {
	config := &modconfig.Config{CUERegistry: registry, ClientType: "holospkg"}
	reg, err := modconfig.NewRegistry(config)
	if err != nil {
		return "", "", err
	}
	file, err := readShapeModule(shapeDir)
	if err != nil {
		return "", "", err
	}
	// ModuleVersions finds no versions when the registry answers 403 or 404. So ask for the
	// tags first, which gives an error that says why.
	resolver, err := modconfig.NewResolver(config)
	if err != nil {
		return "", "", err
	}
	loc, err := resolver.ResolveToRegistry(shapeModule, "")
	if err != nil {
		return "", "", err
	}
	for _, err := range loc.Registry.Tags(ctx, loc.Repository, "") {
		if err != nil {
			return "", "", fmt.Errorf("list the tags of %s/%s: %w", loc.Host, loc.Repository, err)
		}
	}
	versions, err := reg.ModuleVersions(ctx, file.QualifiedModule())
	if err != nil {
		return "", "", err
	}
	if len(versions) == 0 {
		// Whoever makes a new major version decides what its first release is compared with.
		return "", "", fmt.Errorf("%s/%s has no release of %s", loc.Host, loc.Repository, file.QualifiedModule())
	}
	version := versions[len(versions)-1] // They are in order.
	mv, err := module.NewVersion(file.QualifiedModule(), version)
	if err != nil {
		return "", "", err
	}
	source, err := reg.Fetch(ctx, mv)
	if err != nil {
		return "", "", err
	}
	files, err := fs.Sub(source.FS, source.Dir)
	if err != nil {
		return "", "", err
	}
	return version, dir, os.CopyFS(dir, files)
}

func readShapeModule(dir string) (*modfile.File, error) {
	name := filepath.Join(dir, "cue.mod", "module.cue")
	b, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	return modfile.Parse(b, name)
}

// shapeOutputs are the fields that the shared module fills. TestReleaseOutput compares
// what is in them.
var shapeOutputs = []string{"#Component.taskSet", "#Component.artifacts", "#KubectlSlice.task", "#ContainerResources.out"}

// interfaceChanges returns the changes of the definitions of the shared module between two
// directories that can stop a caller, one line for each: a field that is gone, a field that a caller has to
// set now, a field that takes less than before, and another default.
//
// It goes through the fields itself, since CUE finds that #Component does not even accept
// itself. When CUE can't tell whether a field takes less, that counts as a change. It does
// not see a rule in an expression, such as an error() for some value.
func interfaceChanges(oldDir, newDir string) ([]string, error) {
	ctx := cuecontext.New() // One context, since CUE compares no values of two.
	var values []cue.Value
	for _, dir := range []string{oldDir, newDir} {
		v := ctx.BuildInstance(load.Instances([]string{"."}, &load.Config{Dir: dir})[0])
		if err := v.Validate(); err != nil {
			return nil, fmt.Errorf("%s: %w", dir, cueError(err))
		}
		values = append(values, v)
	}
	before, err := shapeFields("", values[0])
	if err != nil {
		return nil, err
	}
	after, err := shapeFields("", values[1])
	if err != nil {
		return nil, err
	}
	var changes []string
	for _, path := range slices.Sorted(maps.Keys(before)) {
		n, ok := after[path]
		if !ok {
			changes = append(changes, path+" is gone")
			continue
		}
		more, err := compareFields(path, before[path], n)
		if err != nil {
			return nil, err
		}
		changes = append(changes, more...)
	}
	for i := range changes {
		changes[i] += "\n"
	}
	return changes, nil // A new definition changes nothing for a caller.
}

// shapeField is a field that a caller of the shared module can set.
type shapeField struct {
	cue.Value
	constraint cue.SelectorType // whether it has a ? or a !, or is a pattern
}

// needed reports whether a caller has to set the field.
func (f shapeField) needed() bool {
	switch f.constraint {
	case cue.OptionalConstraint, cue.PatternConstraint:
		return false
	case cue.RequiredConstraint:
		return true
	}
	// Without a ! too, a caller has to set what has no value and no default.
	return !f.isStruct() && f.Validate(cue.Concrete(true)) != nil
}

// isConstraint reports whether the field is there only when a caller sets it.
func (f shapeField) isConstraint() bool {
	return f.constraint&(cue.OptionalConstraint|cue.RequiredConstraint|cue.PatternConstraint) != 0
}

// isStruct reports whether the field is one struct, whose fields are compared one by one.
func (f shapeField) isStruct() bool {
	op, _ := cue.Dereference(f.Value).Expr()
	return f.IncompleteKind() == cue.StructKind && op != cue.OrOp
}

// rules returns the calls that limit the value, such as struct.MaxFields(3).
func rules(v cue.Value) []string {
	v = cue.Dereference(v)
	op, args := v.Expr()
	switch op {
	case cue.CallOp:
		return []string{fmt.Sprint(v)}
	case cue.AndOp:
		var all []string
		for _, arg := range args {
			all = append(all, rules(arg)...)
		}
		return all
	}
	return nil
}

// shapeFields returns the fields in v by their paths, such as #Component.patches.[string].
func shapeFields(path string, v cue.Value) (map[string]shapeField, error) {
	fields := map[string]shapeField{}
	iter, err := v.Fields(cue.Optional(true), cue.Patterns(true), cue.Definitions(true))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, cueError(err))
	}
	for iter.Next() {
		sel, f := iter.Selector(), shapeField{iter.Value(), iter.Selector().ConstraintType()}
		label := strings.TrimRight(sel.String(), "?!")
		if f.constraint == cue.PatternConstraint {
			label = fmt.Sprintf("[%v]", sel.Pattern())
		}
		if path != "" {
			label = path + "." + label
		}
		if other, ok := fields[label]; ok { // The same pattern twice.
			f.Value = f.Unify(other.Value)
		}
		fields[label] = f
	}
	return fields, nil
}

// compareFields returns the changes from the field o to n, and in the fields below.
func compareFields(path string, o, n shapeField) ([]string, error) {
	if slices.Contains(shapeOutputs, path) {
		return nil, nil
	}
	var changes []string
	change := func(format string, args ...any) {
		changes = append(changes, path+" "+fmt.Sprintf(format, args...))
	}
	if n.needed() && !o.needed() {
		change("has to be set now")
	}
	if o.constraint == cue.OptionalConstraint && !n.isConstraint() && !n.isStruct() && !n.needed() {
		change("is always there now, with %v", n.Value)
	}
	if was, ok := o.Default(); ok {
		if is, _ := n.Default(); fmt.Sprint(is) != fmt.Sprint(was) {
			change("has the default %v, and it had %v", is, was)
		}
	}
	anything := n.Context().CompileString("_")
	if accepts(n.Value, anything) {
		return changes, nil
	}
	// CUE does not compare the rules of a list or a struct.
	for _, rule := range rules(n.Value) {
		if !slices.Contains(rules(o.Value), rule) {
			change("has the new rule %s", rule)
		}
	}
	if !o.isStruct() || !n.isStruct() {
		if !accepts(n.Value, o.Value) {
			change("takes %v, and it took %v", n.Value, o.Value)
		}
		return changes, nil
	}

	open := o.Allows(cue.AnyString)
	if open && !n.Allows(cue.AnyString) {
		change("takes only the fields that it names")
	}
	// This is what an open struct took for a field that it did not name.
	unnamed := shapeField{o.LookupPath(cue.MakePath(cue.AnyString)), cue.OptionalConstraint}
	if !unnamed.Exists() {
		unnamed.Value = anything
	}
	before, err := shapeFields(path, o.Value)
	if err != nil {
		return nil, err
	}
	after, err := shapeFields(path, n.Value)
	if err != nil {
		return nil, err
	}
	for _, p := range slices.Sorted(maps.Keys(before)) {
		if _, ok := after[p]; !ok {
			changes = append(changes, p+" is gone")
		}
	}
	for _, p := range slices.Sorted(maps.Keys(after)) {
		was, ok := before[p]
		if !ok && !open {
			// The struct took no such field, so only what a caller has to set counts.
			more, err := neededFields(p, after[p])
			if err != nil {
				return nil, err
			}
			changes = append(changes, more...)
			continue
		}
		if !ok {
			was = unnamed
		}
		more, err := compareFields(p, was, after[p])
		if err != nil {
			return nil, err
		}
		changes = append(changes, more...)
	}
	return changes, nil
}

// neededFields returns the new field f when a caller has to set it, or else the fields
// below that a caller has to set.
func neededFields(path string, f shapeField) ([]string, error) {
	if f.needed() {
		return []string{path + " has to be set now"}, nil
	}
	if f.constraint == cue.OptionalConstraint || f.constraint == cue.PatternConstraint || !f.isStruct() {
		return nil, nil
	}
	fields, err := shapeFields(path, f.Value)
	if err != nil {
		return nil, err
	}
	var needed []string
	for _, p := range slices.Sorted(maps.Keys(fields)) {
		more, err := neededFields(p, fields[p])
		if err != nil {
			return nil, err
		}
		needed = append(needed, more...)
	}
	return needed, nil
}

// accepts reports whether n takes every value that o takes. CUE does not find that a call
// such as strings.MaxRunes(63) accepts itself, so the same text counts too.
func accepts(n, o cue.Value) bool {
	return n.Subsume(o, cue.Raw()) == nil || fmt.Sprint(n) == fmt.Sprint(o)
}

// outputs renders every component of the packages with the shared module in dir. It
// returns the files by the path of the component, then by case and name. A case that does
// not render fails the test, but not in a release, since the fix of it is a change too.
func outputs(t *testing.T, dir string, packages []string, release bool) map[string]map[string]string {
	t.Helper()
	file, err := readShapeModule(dir)
	if err != nil {
		t.Fatal(err)
	}
	if dir, err = filepath.Abs(dir); err != nil {
		t.Fatal(err)
	}
	registry := shapeRegistry{file: file, dir: dir}
	var mu sync.Mutex
	all := map[string]map[string]string{}
	run := "the working tree"
	if release {
		run = "the release"
	}
	ok := t.Run(run, func(t *testing.T) { // It ends after all components, which run in parallel.
		for _, name := range packages {
			pkg := shaped(t, name)
			for _, component := range componentDirs(t, pkg) {
				sub, err := filepath.Rel(pkg, component)
				if err != nil {
					t.Fatal(err)
				}
				id := filepath.ToSlash(filepath.Join(name, sub))
				t.Run(id, func(t *testing.T) {
					t.Parallel()
					files, err := componentOutput(t, component, id, registry, release)
					if err != nil {
						t.Fatal(err)
					}
					t.Logf("%d files", len(files))
					mu.Lock()
					defer mu.Unlock()
					all[id] = files
				})
			}
		}
	})
	if !ok {
		t.FailNow()
	}
	all[filepath.Base(shapeDir)] = definitionOutput(t, registry)
	return all
}

// definitionOutput returns what the other definitions of the shared module give.
func definitionOutput(t *testing.T, registry modconfig.Registry) map[string]string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "cue.mod"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "cue.mod/module.cue", `module: "example.com/caller@v0"
language: version: "v0.17.1"
deps: "`+shapeModule+`@v0": v: "`+minShape+`"
`)
	writeFile(t, dir, "caller.cue", `package caller

import "packages.holos.run/package:shape"

"the default": "#KubectlSlice": (shape.#KubectlSlice & {input: "all.yaml", buildContext: tempDir: "/build"}).task
"every field": "#KubectlSlice": (shape.#KubectlSlice & {
	input: "all.yaml", output: "files", args: ["--sort-by-kind"]
	buildContext: {tempDir: "/build", holosExecutable: "/bin/holos"}
}).task

let Upstream = {name: "a", requests: {cpu: "1", memory: "1Gi"}}
"the default": "#ContainerResources": (shape.#ContainerResources & {config: {}, upstream: Upstream}).out
"every field": "#ContainerResources": (shape.#ContainerResources & {
	config: {requests: {cpu: null, storage: 2}, limits: memory: "2Gi"}
	upstream: Upstream
}).out
`)
	pkg, err := loadPackage(dir, registry)
	if err != nil {
		t.Fatal(err)
	}
	b, err := pkg.MarshalJSON()
	if err != nil {
		t.Fatal(cueError(err))
	}
	var values map[string]map[string]any
	if err := json.Unmarshal(b, &values); err != nil {
		t.Fatal(err)
	}
	texts := map[string]string{}
	for name, definitions := range values {
		for definition, value := range definitions {
			b, err := yaml.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			texts[name+"\x00"+definition] = string(b)
		}
	}
	return texts
}

// shapeRegistry has the shared module in dir, at every version. No component needs
// another module.
type shapeRegistry struct {
	modconfig.Registry
	file *modfile.File
	dir  string
}

func (r shapeRegistry) ModFile(_ context.Context, mv module.Version) (*modfile.File, error) {
	if mv.BasePath() != shapeModule {
		return nil, fmt.Errorf("a component needs the module %s", mv)
	}
	return r.file, nil
}

func (r shapeRegistry) Fetch(_ context.Context, mv module.Version) (module.SourceLoc, error) {
	if mv.BasePath() != shapeModule {
		return module.SourceLoc{}, fmt.Errorf("a component needs the module %s", mv)
	}
	return module.SourceLoc{FS: module.OSDirFS(r.dir), Dir: "."}, nil
}

// moreConfig is for a component that has only one object by default.
var moreConfig = map[string]string{
	"network-cilium/resources": `config: loadBalancerIPPools: {one: blocks: [{cidr: "192.0.2.32/28"}], two: blocks: [{cidr: "192.0.2.48/28"}]}`,
}

// callerTask is a task that a caller adds. No task of the shape has such a name.
const callerTask = "caller-more"

// componentOutput renders the component in dir in every case of the interface.
func componentOutput(t *testing.T, dir, id string, registry modconfig.Registry, release bool) (map[string]string, error) {
	t.Helper()
	var config map[string]any
	if _, err := os.Stat(filepath.Join(dir, specFile)); err == nil {
		spec, err := loadSpec(dir)
		if err != nil {
			return nil, err
		}
		config = spec.examples()
	}
	components, err := loadComponents(dir, registry, config)
	if err != nil {
		return nil, err
	}
	component := components[0]
	component = component.Unify(component.Context().CompileString(moreConfig[id]))

	// The objects by kind and name, in the order of the package.
	var objs [][2]string
	kinds, err := component.LookupPath(cue.ParsePath("parts.resources")).Fields()
	if err != nil {
		return nil, cueError(err)
	}
	for kinds.Next() {
		names, err := kinds.Value().Fields()
		if err != nil {
			return nil, cueError(err)
		}
		for names.Next() {
			objs = append(objs, [2]string{kinds.Selector().Unquoted(), names.Selector().Unquoted()})
		}
	}
	if len(objs) == 0 {
		return nil, fmt.Errorf("it has no objects")
	}
	// on returns a field that sets value on some objects.
	on := func(field, value string, objs ...[2]string) string {
		var b strings.Builder
		for _, o := range objs {
			fmt.Fprintf(&b, "%s: %q: %q: %s\n", field, o[0], o[1], value)
		}
		return b.String()
	}
	const (
		context = "buildContext: tempDir: \"/build\"\n"
		label   = `metadata: labels: "example.com/a": "b"`
	)
	patch := on("patches", label, objs...)
	caller := callerCopies + `taskSet: spec: tasks: "` + callerTask + `": {kind: "Command", inputs: [], output: "more", command: args: ["mkdir", "/build/more"]}`
	cases := []struct{ name, fields string }{
		{"the defaults", ""},
		{"annotations", `annotations: "example.com/a": "all"` + "\n" + on("constraints", `metadata: annotations: "example.com/b": "one"`, objs[0])},
		{"a patch", patch + context},
		{"a patch and noSlice", patch + "noSlice: true\n"},
		{"a patch and sliceArgs", patch + context + `sliceArgs: ["--exclude-kind=None"]`},
		{"a caller", caller},
		{"a caller and a patch", patch + caller},
		{"a caller, a patch and noSlice", patch + "noSlice: true\n" + caller},
	}
	if len(objs) > 1 { // Kustomize refuses to write nothing.
		remove := on("patches", `"$patch": "delete"`, objs[0])
		local := on("patches", `metadata: annotations: "config.kubernetes.io/local-config": "true"`, objs[len(objs)-1])
		cases = append(cases, []struct{ name, fields string }{
			{"a patch that deletes an object", remove + context},
			{"a patch that makes an object local", local + context},
			{"a caller and a patch that deletes an object", remove + caller},
			{"a caller and a patch that makes an object local", local + caller},
		}...)
	}
	all := map[string]string{}
	for _, c := range cases {
		files, err := caseOutput(t, dir, component.Unify(component.Context().CompileString(c.fields)))
		if err != nil && release {
			t.Logf("the release fails with %s: %v", c.name, err)
			files = map[string]string{"error": "The release does not render.\n"}
		} else if err != nil {
			return nil, fmt.Errorf("with %s: %w", c.name, err)
		}
		for name, content := range files {
			all[c.name+"\x00"+name] = content
		}
	}
	return all, nil
}

// caseOutput returns the files that a component writes, and what a caller reads: the field
// artifacts, and the metadata of the taskSet.
func caseOutput(t *testing.T, dir string, component cue.Value) (map[string]string, error) {
	t.Helper()
	var tasks map[string]any
	b, err := component.LookupPath(cue.ParsePath("taskSet.spec.tasks")).MarshalJSON()
	if err != nil {
		return nil, cueError(err)
	}
	if err := json.Unmarshal(b, &tasks); err != nil {
		return nil, err
	}
	for name := range tasks {
		if strings.HasPrefix(name, "caller-") && name != callerTask {
			return nil, fmt.Errorf("the task %s has a name that is for callers", name)
		}
	}
	files, err := runTasks(t, dir, component.LookupPath(cue.ParsePath("taskSet")))
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("it writes no files")
	}
	for _, field := range []string{"artifacts", "taskSet.metadata"} {
		if files["the field "+field], err = component.LookupPath(cue.ParsePath(field)).MarshalJSON(); err != nil {
			return nil, cueError(err)
		}
	}
	texts := map[string]string{}
	for name, b := range files {
		if bytes.HasPrefix(b, []byte("{")) { // One line of JSON shows no difference.
			if b, err = yaml.JSONToYAML(b); err != nil {
				return nil, err
			}
		}
		texts[name] = string(b)
	}
	return texts, nil
}

// outputChanges returns the differences between two results of outputs, as text for a
// person. Cases with the same difference in a file share one entry.
func outputChanges(before, after map[string]map[string]string) string {
	cases := map[string][]string{} // by entry
	for component, files := range after {
		was := before[component]
		renamed := renames(was, files)
		for _, key := range slices.Compact(slices.Sorted(slices.Values(slices.Concat(slices.Collect(maps.Keys(was)), slices.Collect(maps.Keys(files)))))) {
			if was[key] == files[key] {
				continue
			}
			name, file, _ := strings.Cut(key, "\x00")
			if other, ok := renamed[key]; ok {
				if _, now := files[key]; !now { // The old name has the entry.
					_, other, _ = strings.Cut(other, "\x00")
					entry := fmt.Sprintf("--- %s: %s\n+++ %s: %s\n(the same content)\n", component, file, component, other)
					cases[entry] = append(cases[entry], name)
				}
				continue
			}
			diff, _ := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{ // A string takes every write.
				A: lines(was[key]), B: lines(files[key]), Context: 3,
				FromFile: component + ": " + file, ToFile: component + ": " + file,
			})
			cases[diff] = append(cases[diff], name)
		}
	}
	var b strings.Builder
	for _, diff := range slices.Sorted(maps.Keys(cases)) {
		fmt.Fprintf(&b, "With %s:\n%s\n", strings.Join(cases[diff], "; "), diff)
	}
	return b.String()
}

// renames returns the files of a case that have only another name, by the old name and by
// the new one. No two files of a case have the same content, since each has other objects.
func renames(was, files map[string]string) map[string]string {
	type content struct{ name, text string }
	added := map[content]string{}
	for key, text := range files {
		if _, ok := was[key]; !ok {
			name, _, _ := strings.Cut(key, "\x00")
			added[content{name, text}] = key
		}
	}
	renamed := map[string]string{}
	for key, text := range was {
		name, _, _ := strings.Cut(key, "\x00")
		if other, ok := added[content{name, text}]; ok {
			if _, still := files[key]; !still {
				renamed[key], renamed[other] = other, key
			}
		}
	}
	return renamed
}

func lines(s string) []string {
	return slices.Collect(strings.Lines(s))
}

// outputRecord and interfaceRecord are the files in dir that have the reviewed changes since
// a release. After the next release they have no use, and nothing reads them.
func outputRecord(dir, version string) string {
	return filepath.Join(dir, "output-since-"+version+".diff")
}

func interfaceRecord(dir, version string) string {
	return filepath.Join(dir, "interface-since-"+version+".txt")
}

func writeRecord(name, changes string) error {
	if changes == "" {
		if err := os.Remove(name); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return os.WriteFile(name, []byte(changes), 0o644)
}

// checkRecord refuses changes that are not exactly those of the record.
func checkRecord(name, changes string) error {
	b, err := os.ReadFile(name)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if string(b) == changes {
		return nil
	}
	diff, err := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
		A: lines(string(b)), B: lines(changes), FromFile: "recorded", ToFile: "found", Context: 3})
	if err != nil {
		return err
	}
	return fmt.Errorf("the shared module changes for its callers, and convert/%s does not have exactly these changes. "+
		"See \"What may change in v0\" in README.md, and run\n"+
		"go test ./convert -run TestRelease -update\n%s", name, diff)
}

// changedShape copies the shared module of the working tree, with other text in the place
// of some. Each pair is the old text and the new.
func changedShape(t *testing.T, pairs ...string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(shapeDir)); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "shape.cue"))
	if err != nil {
		t.Fatal(err)
	}
	source := string(b)
	for ; len(pairs) > 0; pairs = pairs[2:] {
		if !strings.Contains(source, pairs[0]) {
			t.Fatalf("shape.cue has no %q", pairs[0])
		}
		source = strings.Replace(source, pairs[0], pairs[1], 1)
	}
	writeFile(t, dir, "shape.cue", source)
	return dir
}

// TestInterfaceChanges takes the working tree as the release, and changes it.
func TestInterfaceChanges(t *testing.T) {
	const noSlice = "\tnoSlice: bool | *false\n"
	// The shared module has no optional struct, so a test that changes one starts from this.
	const optional = noSlice + "\tmore?: {size?: 384, ...}\n"
	for _, test := range []struct{ name, old, new, want string }{
		{"nothing", noSlice, noSlice, ""},
		{"a new optional field", noSlice, noSlice + "more?: string\n", ""},
		{"a new boolean", noSlice, noSlice + "more: bool | *false\n", ""},
		{"a new optional struct with a required field", noSlice, noSlice + "more?: {a!: string}\n", ""},
		{"a new definition", "#KubectlSlice: {", "#More: {a!: string}\n#KubectlSlice: {", ""},
		{"one more value", `*"Package" | "Caller"`, `*"Package" | "Caller" | "Site"`, ""},
		{"a wider type", "\tsliceArgs: [...string]\n", "\tsliceArgs: [...string | int]\n", ""},
		{"a required field that is optional now", "input:  string", "input?: string", ""},
		{"a default for a required field", "\tinput:  string\n", "\tinput:  string | *\"all.yaml\"\n", ""},
		{"an optional struct that is always there", optional, noSlice + "\tmore: {size?: 384, ...}\n", ""},
		{"any value", optional, noSlice + "\tmore?: {size?: _, ...}\n", ""},

		{"a removed field", noSlice, "\tlet noSlice = false\n", "#Component.noSlice is gone"},
		{"a renamed field", noSlice, "\tnotSliced: bool | *false\n\tlet noSlice = notSliced\n", "#Component.noSlice is gone"},
		{"a removed field of the build context", "\ttempDir!:        string\n", "", "#Component.buildContext.tempDir is gone"},
		{"a removed definition", "#ContainerResources: {", "#MoreResources: {", "#ContainerResources is gone"},
		{"a removed output", "\ttask: {\n\t\tkind: \"Command\"", "\tstep: {\n\t\tkind: \"Command\"", "#KubectlSlice.task is gone"},
		{"another default", noSlice, "\tnoSlice: bool | *true\n", "#Component.noSlice has the default true, and it had false"},
		{"another default of a string", `*"Package" | "Caller"`, `"Package" | *"Caller"`, `#Component.artifactProducer has the default "Caller", and it had "Package"`},
		{"another default of a list", "\tsliceArgs: [...string]\n", "\tsliceArgs: [...string] | *[\"-s\"]\n", `#Component.sliceArgs has the default ["-s"], and it had []`},
		{"another default below", `holosExecutable: string | *"holos"`, `holosExecutable: string | *"holos2"`, `#Component.buildContext.holosExecutable has the default "holos2", and it had "holos"`},
		{"no default any more", noSlice, "\tnoSlice: bool\n", "#Component.noSlice has to be set now"},
		{"a new required field", noSlice, noSlice + "more!: string\n", "#Component.more has to be set now"},
		{"a new field without a value", noSlice, noSlice + "more: string\n", "#Component.more has to be set now"},
		{"a new struct with a required field", noSlice, noSlice + "more: {a?: string, b: {c!: string}}\n", "#Component.more.b.c has to be set now"},
		{"a new required field of a package", "\t\tname: string\n", "\t\tname: string\n\t\ttitle!: string\n", "#Component.parts.title has to be set now"},
		{"a new required field in a definition of a package", "#Schema: {...}", "#Schema: {more!: string, ...}", "#Component.parts.#Schema.more has to be set now"},
		{"a narrower type", "annotations: [string]: string\n", "annotations: [string]: =~\"^a\"\n", "#Component.annotations.[string] takes"},
		{"a narrower list", "\tsliceArgs: [...string]\n", "\tsliceArgs: [...=~\"^-\"]\n", "#Component.sliceArgs takes"},
		{"one value less", `*"Package" | "Caller"`, `"Package"`, `#Component.artifactProducer takes "Package", and it took`},
		{"a closed struct", "\tconfig: {...}\n", "\tconfig: close({name?: string})\n", "#Component.config takes only the fields that it names"},
		{"a limit on a struct", "\tconfig: {...}\n", "\tconfig: {...} & struct.MaxFields(3)\n", "#Component.config has the new rule struct.MaxFields(3)"},
		{"a limit with a name", "\tconfig: {...}\n", "\tconfig: {...} & _limit\n\t_limit: struct.MaxFields(3)\n", "#Component.config has the new rule struct.MaxFields(3)"},
		{"a limit on a list", "\tsliceArgs: [...string]\n", "\tsliceArgs: [...string] & list.MaxItems(1)\n", "#Component.sliceArgs has the new rule list.MaxItems(1)"},
		{"an optional field that is always there", optional, noSlice + "\tmore?: {size: 384, ...}\n", "#Component.more.size is always there now, with 384"},
		{"a name in an open struct", "\tconfig: {...}\n", "\tconfig: {name?: string, ...}\n", "#Component.config.name takes string, and it took _"},
		{"a pattern in an open struct", "\tconstraints: [string]: [string]: {...}\n",
			"\tconstraints: [string]: [string]: {...}\n\tconstraints: [=~\"^S\"]: [=~\"a\"]: {kind?: \"x\", ...}\n", `#Component.constraints.[=~"^S"].[=~"a"].kind takes "x", and it took _`},
		{"the same pattern twice", "\tannotations: [string]: string\n", "\tannotations: [string]: string\n\tannotations: [string]: \"x\"\n", "#Component.annotations.[string] takes"},
	} {
		t.Run(test.name, func(t *testing.T) {
			pairs := []string{test.old, test.new}
			if strings.Contains(test.new, "struct.") {
				pairs = append(pairs, "\t\"strings\"\n)", "\t\"strings\"\n\t\"struct\"\n)")
			}
			before := shapeDir
			if test.old == optional {
				before, pairs[0] = changedShape(t, noSlice, optional), noSlice
			}
			dir := changedShape(t, pairs...)
			changes, err := interfaceChanges(before, dir)
			if err != nil {
				t.Fatal(err)
			}
			got := strings.Join(changes, "")
			if test.want == "" && got != "" || !strings.Contains(got, test.want) {
				t.Errorf("the changes are %q, want %q", got, test.want)
			}
		})
	}
}

// TestCheckInterface has a change that breaks a caller, in v0 and in v1.
func TestCheckInterface(t *testing.T) {
	changes := []string{"#Component.noSlice is gone\n"}
	recorded := filepath.Join(t.TempDir(), "recorded")
	if err := writeRecord(recorded, changes[0]); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "missing")
	for _, test := range []struct {
		name, record, version string
		changes               []string
		want                  string // a part of the error
	}{
		{"recorded in v0", recorded, "v0.2.0", changes, ""},
		{"not recorded in v0", missing, "v0.2.0", changes, "+#Component.noSlice is gone"},
		{"one more than the record", recorded, "v0.2.0", append(changes, "#Component.patches is gone\n"), "+#Component.patches is gone"},
		{"a record of no change", recorded, "v0.2.0", nil, "-#Component.noSlice is gone"},
		{"no change", missing, "v0.2.0", nil, ""},
		{"recorded in v1", recorded, "v1.0.0", changes, "only a new major version may break a caller of v1.0.0"},
		{"no change in v1", missing, "v1.0.0", nil, ""},
	} {
		err := checkInterface(test.record, test.version, test.changes)
		if test.want == "" {
			if err != nil {
				t.Errorf("%s: %v", test.name, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: got the error %v, want one with %q", test.name, err, test.want)
		}
	}
}

// TestShapeBooleans holds the rule that every boolean is false by default.
func TestShapeBooleans(t *testing.T) {
	booleans := 0
	var check func(path string, v cue.Value)
	check = func(path string, v cue.Value) {
		fields, err := shapeFields(path, v)
		if err != nil {
			t.Fatal(err)
		}
		for path, f := range fields {
			switch {
			case slices.Contains(shapeOutputs, path):
			case f.isStruct():
				check(path, f.Value)
			case f.IncompleteKind() == cue.BoolKind:
				booleans++
				if v, _ := f.Default(); fmt.Sprint(v) != "false" {
					t.Errorf("%s is %v by default, want false", path, v)
				}
			}
		}
	}
	shape, err := loadPackage(shapeDir, nil)
	if err != nil {
		t.Fatal(err)
	}
	check("", shape)
	if booleans == 0 {
		t.Error("the test finds no boolean, and noSlice is one")
	}
}

// TestOutputChanges takes the working tree as the release, and changes it.
func TestOutputChanges(t *testing.T) {
	packages := []string{"coredns"}
	released := outputs(t, shapeDir, packages, true)
	leftOut := []string{`(*patch["$patch"] | "") == "delete",`, `false,`}
	for _, test := range []struct {
		name  string
		pairs []string // of changedShape
		want  []string // in the changes
	}{
		{"a comment", []string{"// noSlice leaves", "// It leaves"}, nil},
		{"an annotation", []string{"let Added = {\n", "let Added = {\n\"example.com/new\": \"yes\"\n"},
			[]string{"--- coredns: coredns/v1_Service_kube-system_kube-dns.yaml\n", "+    example.com/new: \"yes\"\n", "With annotations:\n--- coredns: "}},
		{"another name of a task", []string{`task:         "artifact-\(F.task)"`, `task:         "file-\(F.task)"`},
			[]string{"--- coredns: the field artifacts\n", "+  task: file-v1-service-kube-system-kube-dns-a7d1c35c\n"}},
		{"another name of a file", []string{`_fileName: #"`, `_fileName: #"x_`, `(strings.Replace("`, `(strings.Replace("x_`},
			[]string{"--- coredns: coredns/v1_Service_kube-system_kube-dns.yaml\n+++ coredns: coredns/x_v1_Service_kube-system_kube-dns.yaml\n(the same content)\n"}},
		{"another intermediate directory", []string{`_intermediate: "intermediate/" + _dir`, `_intermediate: "middle/" + _dir`},
			[]string{"+  intermediate: middle/coredns/v1_Service_kube-system_kube-dns.yaml\n"}},
		{"another directory of a definition", []string{`*"sliced"`, `*"slices"`}, []string{"--- package: #KubectlSlice\n", "+output: slices\n"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			changes := outputChanges(released, outputs(t, changedShape(t, test.pairs...), packages, false))
			if (changes == "") != (test.want == nil) {
				t.Errorf("the changes are %q", changes)
			}
			for _, want := range test.want {
				if !strings.Contains(changes, want) {
					t.Errorf("the changes have no %q:\n%s", want, changes)
				}
			}

			// Only the exact changes pass.
			record := outputRecord(t.TempDir(), "v0.1.0")
			if err := checkRecord(record, changes); (err == nil) != (changes == "") {
				t.Errorf("without a record: %v", err)
			}
			if err := writeRecord(record, changes); err != nil {
				t.Fatal(err)
			}
			if err := checkRecord(record, changes); err != nil {
				t.Errorf("with its record: %v", err)
			}
			if err := checkRecord(record, changes+"more\n"); err == nil {
				t.Error("a change passes that the record does not have")
			}
			if err := writeRecord(record, changes+"more\n"); err != nil {
				t.Fatal(err)
			}
			if err := checkRecord(record, changes); err == nil {
				t.Error("a record passes with a change that is not there")
			}
		})
	}

	// The fix of a case that a release does not render is a change to record.
	broken := outputs(t, changedShape(t, leftOut...), packages, true)
	if changes := outputChanges(broken, released); !strings.Contains(changes, "-The release does not render.\n") {
		t.Errorf("the changes of a fix are %q", changes)
	}
}

// TestNewestRelease looks for the release in registries of its own.
func TestNewestRelease(t *testing.T) {
	serve := func(handler http.Handler) string {
		srv := httptest.NewServer(handler)
		t.Cleanup(srv.Close)
		return strings.TrimPrefix(srv.URL, "http://") + "+insecure"
	}
	cache := t.TempDir()
	t.Cleanup(func() { makeWritable(cache) })
	t.Setenv("CUE_CACHE_DIR", cache)

	registry := ocimem.New()
	address := serve(ociserver.New(registry, nil))
	empty := serve(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { // as Quay.io answers
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"name":"`+shapeModule+`","tags":[]}`)
	}))
	if version, _, err := fetchNewest(t.Context(), empty, t.TempDir()); err == nil || !strings.Contains(err.Error(), "has no release of "+shapeModule+"@v0") {
		t.Errorf("without a release got %q, %v", version, err)
	}
	client := modregistry.NewClient(registry)
	for _, version := range []string{"v0.2.0", "v0.10.0", "v0.9.0"} {
		putModule(t, client, shapeModule, version, changedShape(t, "// noSlice leaves", "// "+version+" leaves"))
	}
	version, dir, err := fetchNewest(t.Context(), address, t.TempDir())
	if err != nil || version != "v0.10.0" {
		t.Fatalf("got %q, %v, want v0.10.0", version, err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "shape.cue")); err != nil || !strings.Contains(string(b), "// v0.10.0 leaves") {
		t.Errorf("the files are not those of v0.10.0: %v", err)
	}

	// Any other answer is an error too.
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusBadRequest} {
		refuses := serve(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "no", status) }))
		if version, _, err := fetchNewest(t.Context(), refuses, t.TempDir()); err == nil {
			t.Errorf("got %q and no error from a registry that answers %d", version, status)
		}
	}
}
