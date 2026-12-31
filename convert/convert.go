// Package convert makes the CUE module of a Holos package from an upstream
// Helm chart or manifest.
//
// The functions take plain data. They read no flags and no environment
// variables, and only PullRequest knows GitHub, so that a command, a job or a
// workflow engine can call them.
package convert

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"
	cueerrors "cuelang.org/go/cue/errors"
	"cuelang.org/go/cue/load"
	"cuelang.org/go/mod/modconfig"
	"helm.sh/helm/v4/pkg/chart/v2/loader"
	utiljson "k8s.io/apimachinery/pkg/util/json"
	"sigs.k8s.io/yaml"
)

// Options says what to convert.
type Options struct {
	// Dir is the directory of the package, which has a package.yaml.
	Dir string
	// Version is the upstream version. Empty means the one in package.yaml.
	Version string
	// SHA256 is the digest of the upstream file. It may be empty when Version
	// is the one in package.yaml.
	SHA256 string
	// ResolveImage returns the digest that the tag of an image has now. Nil means to
	// ask the image's registry.
	ResolveImage func(ctx context.Context, image string) (string, error)
}

// Result says what a conversion made.
type Result struct {
	Name       string // of the package
	Upstream   Upstream
	Objects    int
	Parameters []string // the chart values that a site can set
	Required   []string // those of them that a site must set
	Options    []string // the options that a site can turn on
	Patched    []string // the objects that package.yaml changes
	Extra      []string // the objects that package.yaml adds
	Hooks      []string // the Helm hooks, which the package leaves out
	Images     []string // the images that upstream has no digest for, with the one of the package
}

// Run converts the upstream file and writes the package, once the package
// renders the same objects as upstream. It pins each image to the digest that its tag
// has now. It leaves the package as it was when it returns an error.
func Run(ctx context.Context, o Options) (Result, error) {
	s, err := loadSpec(o.Dir)
	if err != nil {
		return Result{}, err
	}
	if o.Version != "" && o.Version != s.Upstream.Version {
		urls := []string{s.Upstream.URL, s.Upstream.License.URL}
		if s.Upstream.Notice != nil {
			urls = append(urls, s.Upstream.Notice.URL)
		}
		for _, f := range s.Upstream.Files {
			urls = append(urls, f.URL)
		}
		for _, url := range urls {
			if !strings.Contains(url, "{version}") {
				return Result{}, fmt.Errorf("the url %s in %s has no {version}, so it always names the same file", url, specFile)
			}
		}
		s.Upstream.Version, s.Upstream.SHA256 = o.Version, ""
	}
	if o.SHA256 != "" {
		s.Upstream.SHA256 = o.SHA256
	}
	resolve := o.ResolveImage
	if resolve == nil {
		resolve = resolveImage
	}
	r, files, err := convert(ctx, s, nil, func(images []string) (digests, error) {
		d := digests{}
		for _, image := range images {
			var err error
			if d[image], err = resolve(ctx, image); err != nil {
				return nil, err
			}
		}
		return d, nil
	})
	if err != nil {
		return r, err
	}
	specPath := filepath.Join(o.Dir, specFile)
	b, err := os.ReadFile(specPath)
	if err != nil {
		return r, err
	}
	if files[specFile], err = pin(b, s.Upstream.Version, s.Upstream.SHA256); err != nil {
		return r, fmt.Errorf("%s: %w", specPath, err)
	}

	old, err := generated(o.Dir)
	if err != nil {
		return r, err
	}
	for name := range old {
		if files[name] == nil {
			if err := os.Remove(filepath.Join(o.Dir, name)); err != nil {
				return r, err
			}
		}
	}
	return r, writeFiles(o.Dir, files)
}

// Check converts the package again, and refuses one whose generated files are
// not what the converter writes. It takes the digests of the images from the package,
// so a tag that upstream moves later changes nothing. The shared module comes from the
// registry, or without one from that of $CUE_REGISTRY.
func Check(ctx context.Context, dir string, registry modconfig.Registry) (Result, error) {
	s, err := loadSpec(dir)
	if err != nil {
		return Result{}, err
	}
	got, err := generated(dir)
	if err != nil {
		return Result{}, err
	}
	r, want, err := convert(ctx, s, registry, func([]string) (digests, error) {
		var d digests
		err := yaml.UnmarshalStrict(got[imagesFile], &d)
		return d, err
	})
	if err != nil {
		return r, err
	}
	var errs []error
	for _, name := range slices.Sorted(maps.Keys(want)) {
		if !bytes.Equal(want[name], got[name]) {
			errs = append(errs, fmt.Errorf("%s is not what holospkg convert writes", filepath.Join(dir, name)))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(got)) {
		if want[name] == nil {
			errs = append(errs, fmt.Errorf("%s is not a file of the package", filepath.Join(dir, name)))
		}
	}
	return r, errors.Join(errs...)
}

// convert returns the generated files of the package, by path. digestsOf returns the
// digests of images that upstream names by a tag alone.
func convert(ctx context.Context, s Spec, registry modconfig.Registry, digestsOf func(images []string) (digests, error)) (Result, map[string][]byte, error) {
	r := Result{Name: s.Name(), Upstream: s.Upstream}
	s.expandValues()
	upstream, err := s.Upstream.fetch(ctx)
	if err != nil {
		return r, nil, err
	}
	vs, err := s.variants()
	if err != nil {
		return r, nil, err
	}
	refs := map[string]bool{} // the images without a digest
	for _, v := range vs {
		var hooks []string
		if v.objs, hooks, err = renderUpstream(ctx, v.helm, upstream); err != nil {
			return r, nil, v.error(err)
		}
		if err := s.customize(v.objs); err != nil {
			return r, nil, v.error(err)
		}
		if err := refuseSecrets(v.objs); err != nil {
			return r, nil, v.error(err)
		}
		for _, ref := range unpinned(v.objs) {
			refs[ref] = true
		}
		r.Hooks = append(r.Hooks, hooks...)
		if v == vs[0] {
			r.Objects = v.objs.len()
		}
	}
	// Those of all combinations of the options.
	slices.Sort(r.Hooks)
	r.Hooks = slices.Compact(r.Hooks)
	var images digests // the ones that the package uses
	if len(refs) > 0 {
		known, err := digestsOf(slices.Sorted(maps.Keys(refs)))
		if err != nil {
			return r, nil, err
		}
		images = digests{}
		for _, ref := range slices.Sorted(maps.Keys(refs)) {
			if known[ref] != "" {
				images[ref] = known[ref]
				r.Images = append(r.Images, ref+"@"+known[ref])
			}
		}
	}
	for _, v := range vs {
		pinImages(v.objs, images)
		if err := checkImages(v.objs); err != nil {
			return r, nil, v.error(err)
		}
		if v.want, err = v.objs.clone(); err != nil {
			return r, nil, err
		}
	}
	for kind, byName := range s.Patches {
		for name := range byName {
			r.Patched = append(r.Patched, kind+" "+name)
		}
	}
	slices.Sort(r.Patched)
	for _, x := range s.Extra {
		one := objects{}
		if err := one.add(x); err != nil {
			return r, nil, err
		}
		for kind, name := range one.all() {
			r.Extra = append(r.Extra, kind+" "+name)
		}
	}
	if s.Helm != nil {
		r.Options = slices.Sorted(maps.Keys(s.Helm.Options))
	}
	if err := checkOptions(vs, r.Options); err != nil {
		return r, nil, err
	}

	var params []*parameter
	probes := map[string]any{} // the config with the probes in the parameters of the package
	if s.Helm.hasParameters() {
		chart, err := loader.LoadArchive(bytes.NewReader(upstream))
		if err != nil {
			return r, nil, err
		}
		defaults, err := normalize(chart.Values)
		if err != nil {
			return r, nil, err
		}
		if params, err = newParameters(s.Helm, defaults); err != nil {
			return r, nil, err
		}
		for _, p := range params {
			if p.option != "" {
				r.Parameters = append(r.Parameters, p.path+" with the option "+p.option)
				continue
			}
			r.Parameters = append(r.Parameters, p.path)
			if p.required {
				r.Required = append(r.Required, p.path)
			}
			set(probes, "values."+p.path, p.probe)
		}
		for _, v := range vs {
			values, err := normalize(v.helm.Values)
			if err != nil {
				return r, nil, err
			}
			params := v.parameters(params)
			for _, p := range params {
				set(values, p.path, p.probe)
			}
			if v.probes, _, err = render(ctx, v.helm, upstream, values); err != nil {
				return r, nil, v.error(fmt.Errorf("render with the probes: %w", err))
			}
			if err := s.customize(v.probes); err != nil {
				return r, nil, v.error(err)
			}
			pinImages(v.probes, images)
			f := finder{params: params}
			if err := f.find(v.objs, v.probes); err != nil {
				return r, nil, v.error(err)
			}
			v.checksums = f.checksums
		}
		if err := checkParameters(params); err != nil {
			return r, nil, err
		}
	}

	if s.Webhooks != nil {
		for _, v := range vs {
			if err := s.Webhooks.apply(v.objs); err != nil {
				return r, nil, v.error(err)
			}
		}
	}

	files, err := packageFiles(s, vs, params)
	if err != nil {
		return r, nil, err
	}
	licenses, err := licenseFiles(ctx, s.Upstream)
	if err != nil {
		return r, nil, err
	}
	maps.Copy(files, licenses)
	if len(images) > 0 {
		if files[imagesFile], err = images.file(s.Upstream.url()); err != nil {
			return r, nil, err
		}
	}

	// Compare the package with upstream for each combination of the options, first with
	// the defaults and then with the probes in the parameters.
	dir, err := os.MkdirTemp("", "holospkg-")
	if err != nil {
		return r, nil, err
	}
	defer os.RemoveAll(dir)
	if err := writeFiles(dir, files); err != nil {
		return r, nil, err
	}
	for _, v := range vs {
		if err := compare(dir, registry, v.config(s.examples(), params, func(p *parameter) any { return p.def }), v.want, nil); err != nil {
			return r, nil, v.error(err)
		}
		if v.probes != nil {
			if err := compare(dir, registry, v.config(probes, params, func(p *parameter) any { return p.probe }), v.probes, v.checksums); err != nil {
				return r, nil, v.error(fmt.Errorf("with the probes: %w", err))
			}
		}
	}
	return r, files, nil
}

// compare fails when the package in dir does not give the wanted objects.
func compare(dir string, registry modconfig.Registry, config map[string]any, want objects, checksums map[string]string) error {
	components, err := loadComponents(dir, registry, config)
	if err != nil {
		return err
	}
	got := objects{}
	for _, c := range components {
		objs, err := resources(c)
		if err != nil {
			return err
		}
		for kind, name := range objs.all() {
			if err := got.add(objs[kind][name]); err != nil {
				return err
			}
		}
	}
	d := diff(want, got, checksums)
	if len(d) == 0 {
		return nil
	}
	n := len(d)
	return fmt.Errorf("the package differs from upstream in %d places:\n  %s", n, strings.Join(d[:min(n, 20)], "\n  "))
}

// IsConverted reports whether holospkg made the package in dir. A person wrote
// the others. A generated file is enough, so that a package without its
// package.yaml fails the check.
func IsConverted(dir string) bool {
	entries, _ := os.ReadDir(dir)
	return slices.ContainsFunc(entries, func(e os.DirEntry) bool {
		return e.Name() == specFile || strings.HasSuffix(e.Name(), ".gen.cue")
	})
}

// Render renders every component of the package in dir with its defaults, as a
// site would, and refuses one that does not write one file for each object, or that
// names an image without a digest. A required parameter has the example of
// package.yaml, or that of #Example in a package that a person wrote. It is for any
// package, also one that a person wrote. The dependencies of a package come from the
// registry. The shared module with the shape has no objects, so it only has to
// compile.
func Render(dir string, registry modconfig.Registry) error {
	pkg, err := loadPackage(dir, registry)
	if err != nil {
		return err
	}
	if meta := pkg.LookupPath(cue.ParsePath("#MetaPackage")); meta.Exists() {
		return renderMetaPackage(meta, pkg.LookupPath(cue.ParsePath("#Example")))
	}

	var config map[string]any
	if _, err := os.Stat(filepath.Join(dir, specFile)); err == nil {
		s, err := loadSpec(dir)
		if err != nil {
			return err
		}
		config = s.examples()
	}
	components, err := loadComponents(dir, registry, config)
	if err != nil {
		return err
	}
	if isShape(pkg) {
		components = components[1:] // It has no objects until a package fills it.
	}
	for _, c := range components {
		if err := checkSiteFields(c); err != nil {
			return err
		}
		if err := checkNoConstraints(c); err != nil {
			return err
		}
		if _, err := resources(c); err != nil {
			return err
		}
	}
	return nil
}

// shapeModule is the module that has the shape of every package.
const shapeModule = "packages.holos.run/package"

// nextShapeModule is the new name of shapeModule. The packages move to it after its first release.
const nextShapeModule = "packages.holos.run/shape"

// isShape reports whether the CUE package is the root of shapeModule or nextShapeModule. It goes
// by the exact path, so that no other package gets around the checks.
func isShape(pkg cue.Value) bool {
	path, _, _ := strings.Cut(pkg.BuildInstance().Module, "@")
	return path == shapeModule || path == nextShapeModule
}

// renderMetaPackage renders the TaskSet of each component of a meta-package. The
// components are in its config, or beside it when the config has another shape.
func renderMetaPackage(meta, example cue.Value) error {
	if example.Exists() {
		meta = meta.FillPath(cue.ParsePath("config"), example)
	}
	at := meta.LookupPath(cue.ParsePath("config.components"))
	if !at.Exists() {
		at = meta.LookupPath(cue.ParsePath("components"))
	}
	components, err := at.Fields()
	if err != nil {
		return cueError(err)
	}
	for components.Next() {
		if err := checkSiteFields(components.Value()); err != nil {
			return fmt.Errorf("%s: %w", components.Selector(), err)
		}
		if err := checkDefaultConstraints(components.Value()); err != nil {
			return fmt.Errorf("%s: %w", components.Selector(), err)
		}
		if err := checkCaller(components.Value()); err != nil {
			return fmt.Errorf("%s: %w", components.Selector(), err)
		}
	}
	b, err := meta.LookupPath(cue.ParsePath("taskSets")).MarshalJSON()
	if err != nil {
		return cueError(err)
	}
	var taskSets map[string]json.RawMessage
	if err := json.Unmarshal(b, &taskSets); err != nil {
		return err
	}
	if len(taskSets) == 0 {
		return errors.New("#MetaPackage has no taskSets")
	}
	var errs []error
	for _, name := range slices.Sorted(maps.Keys(taskSets)) {
		if _, err := taskSetObjects(taskSets[name]); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// loadComponents returns the #Component of each CUE package of the module in dir.
// The first is that of dir itself, and it gets the config. A package without a
// #Component is an error, so that no component goes unchecked.
func loadComponents(dir string, registry modconfig.Registry, config map[string]any) ([]cue.Value, error) {
	var components []cue.Value
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		if d.Name() == "cue.mod" {
			return fs.SkipDir
		}
		if files, _ := filepath.Glob(filepath.Join(path, "*.cue")); path != dir && len(files) == 0 {
			return nil
		}
		c, err := loadComponent(path, registry)
		if err != nil {
			return err
		}
		if path == dir && config != nil {
			c = c.FillPath(cue.ParsePath("config"), config)
		}
		components = append(components, c)
		return nil
	})
	return components, err
}

// loadComponent returns the #Component of the CUE package in dir, with the config of
// #Example when the package has one.
func loadComponent(dir string, registry modconfig.Registry) (cue.Value, error) {
	pkg, err := loadPackage(dir, registry)
	if err != nil {
		return cue.Value{}, err
	}
	v := pkg.LookupPath(cue.ParsePath("#Component"))
	if example := pkg.LookupPath(cue.ParsePath("#Example")); example.Exists() {
		v = v.FillPath(cue.ParsePath("config"), example)
	}
	return v, cueError(v.Err())
}

// loadPackage returns the CUE package in dir. Without a registry it uses the one
// of $CUE_REGISTRY.
func loadPackage(dir string, registry modconfig.Registry) (cue.Value, error) {
	inst := load.Instances([]string{"."}, &load.Config{Dir: dir, Registry: registry})[0]
	if inst.Err != nil {
		return cue.Value{}, cueError(inst.Err)
	}
	pkg := cuecontext.New().BuildInstance(inst)
	return pkg, cueError(pkg.Validate())
}

// resources returns the objects that a component writes, after checkCaller.
func resources(component cue.Value) (objects, error) {
	if err := checkCaller(component); err != nil {
		return nil, err
	}
	return componentObjects(component)
}

// checkCaller refuses a component that does not write the same objects when a caller
// produces the artifacts. A component without the field artifactProducer, such as one in a
// test, is not checked.
func checkCaller(component cue.Value) error {
	if !component.LookupPath(cue.ParsePath("artifactProducer")).Exists() {
		return nil
	}
	want, err := componentObjects(component)
	if err != nil {
		return err
	}
	got, err := componentObjects(component.Unify(component.Context().CompileString(takeIntermediate)))
	if err != nil {
		return fmt.Errorf("with artifactProducer: \"Caller\": %w", err)
	}
	if d := diff(want, got, nil); len(d) > 0 {
		return fmt.Errorf("with artifactProducer: \"Caller\", the objects differ:\n  %s", strings.Join(d, "\n  "))
	}
	return nil
}

// takeIntermediate is a caller that takes each intermediate file as it is.
const takeIntermediate = `
	artifactProducer: "Caller"
	artifacts:        _
	taskSet: spec: tasks: {for A in artifacts {(A.task): inputs: [A.intermediate]}}
`

func componentObjects(component cue.Value) (objects, error) {
	b, err := component.LookupPath(cue.ParsePath("taskSet")).MarshalJSON()
	if err != nil {
		return nil, cueError(err)
	}
	return taskSetObjects(b)
}

// cueError returns every error that CUE found, with its place.
func cueError(err error) error {
	if err == nil {
		return nil
	}
	return errors.New(strings.TrimSpace(cueerrors.Details(err, nil)))
}

func (objs objects) clone() (objects, error) {
	b, err := json.Marshal(objs)
	if err != nil {
		return nil, err
	}
	return decodeObjects(b)
}

func decodeObjects(b []byte) (objects, error) {
	var m map[string]any
	if err := utiljson.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	objs := objects{}
	for kind, byName := range m {
		objs[kind] = map[string]map[string]any{}
		for name, o := range byName.(map[string]any) {
			objs[kind][name] = o.(map[string]any)
		}
	}
	return objs, nil
}

// generated returns the files in dir that only the converter writes: every CUE
// file, the images, the CRDs and the license files.
func generated(dir string) (map[string][]byte, error) {
	files := map[string][]byte{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		name, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		name = filepath.ToSlash(name)
		switch {
		case strings.HasSuffix(name, ".cue"), strings.HasPrefix(name, "crds/"),
			strings.HasPrefix(name, "upstream/"), name == "LICENSE", name == "NOTICE", name == imagesFile:
		default:
			return nil
		}
		files[name], err = os.ReadFile(path)
		return err
	})
	return files, err
}

func writeFiles(dir string, files map[string][]byte) error {
	for _, name := range slices.Sorted(maps.Keys(files)) {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, files[name], 0o644); err != nil {
			return err
		}
	}
	return nil
}
