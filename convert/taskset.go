package convert

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"text/template"

	"cuelang.org/go/cue"
	"github.com/patrickdappollonio/kubectl-slice/slice"
	slicetemplate "github.com/patrickdappollonio/kubectl-slice/slice/template"
	utiljson "k8s.io/apimachinery/pkg/util/json"
)

// fixTaskSet ends every error of taskSetObjects.
const fixTaskSet = "with its defaults, a package writes one file for each object, without Kustomize or kubectl-slice: " +
	`use the shared shape, and see "One file for each object" in README.md`

// fullNames is the first version of the shared module that names a file by the full keys
// of its object, and that takes the objects of a package by these keys.
const fullNames = "v0.2.0"

// A fileName returns the name of the file of an object.
type fileName func(o map[string]any) (string, error)

var sliceTemplate = template.Must(template.New("file name").Funcs(slicetemplate.Functions).Parse(slice.DefaultTemplateName))

// sliceName is the name that kubectl-slice gives by default, such as
// deployment-coredns.yaml. A package without the shared module has it, and one with a
// version before fullNames.
func sliceName(o map[string]any) (string, error) {
	var b strings.Builder
	err := sliceTemplate.Execute(&b, o)
	return b.String(), err
}

// fullName is the name by the full keys, such as apps_v1_Deployment_kube-system_coredns.yaml.
func fullName(o map[string]any) (string, error) {
	kind, name, err := objectKeys(o)
	return strings.ReplaceAll(kind+"_"+name, "/", "_") + ".yaml", err
}

// fileNameOf returns how a component names its files. A site can have a newer version of
// the shared module than the package asks for, so it goes by the field constraints, which
// came with the full names.
func fileNameOf(component cue.Value) fileName {
	if component.LookupPath(cue.ParsePath("constraints")).Exists() {
		return fullName
	}
	return sliceName
}

// checkSliceNames refuses two objects that need the same file name from sliceName. It puts
// both in one file, so no package can have them in one component.
func checkSliceNames(objs objects) error {
	seen := map[string]string{}
	for kind, name := range objs.all() {
		file, err := sliceName(objs[kind][name])
		if err != nil {
			return err
		}
		id := kind + " " + name
		if other, ok := seen[file]; ok {
			return fmt.Errorf("%s and %s need the same file name, %s: a component can have only one of them, unless it uses the shared shape %s or later", other, id, file, fullNames)
		}
		seen[file] = id
	}
	return nil
}

// checkSiteFields refuses a component that sets a field by default that is for a site
// alone. No task shows most of them until a site adds a patch. A component has slice, or
// the other three when it imports the shared module.
func checkSiteFields(component cue.Value) error {
	for _, name := range []string{"slice", "noSlice"} {
		v := component.LookupPath(cue.ParsePath(name))
		if !v.Exists() {
			continue
		}
		if on, err := v.Bool(); err != nil || on {
			return fmt.Errorf("%s is not false by default, and only a site sets it", name)
		}
	}
	if v := component.LookupPath(cue.ParsePath("artifactProducer")); v.Exists() {
		if producer, err := v.String(); err != nil || producer != "Package" {
			return errors.New(`artifactProducer is not "Package" by default, and only a site sets it`)
		}
	}
	if v := component.LookupPath(cue.ParsePath("sliceArgs")); v.Exists() {
		var args []string
		if err := v.Decode(&args); err != nil || len(args) > 0 {
			return errors.New("sliceArgs is not empty by default, and only a site sets it")
		}
	}
	if v := component.LookupPath(cue.ParsePath("constraints")); v.Exists() && !unconstrained(v, 2) {
		return errors.New("constraints is not empty by default, and only a site sets it")
	}
	return nil
}

// unconstrained reports whether v has no field, and no pattern but [string] in as many
// levels, as the shared module declares constraints.
func unconstrained(v cue.Value, levels int) bool {
	iter, err := v.Fields(cue.Optional(true), cue.Patterns(true))
	if err != nil {
		return false
	}
	for iter.Next() {
		sel := iter.Selector()
		if levels == 0 || sel.ConstraintType() != cue.PatternConstraint || fmt.Sprint(sel.Pattern()) != "string" ||
			!unconstrained(iter.Value(), levels-1) {
			return false
		}
	}
	return true
}

// taskSetObjects returns the objects of a TaskSet in JSON. It refuses a TaskSet
// that does not write one file for each object, with the name that fileName gives it, or
// that needs any other task to do so. It also refuses an image without a digest.
func taskSetObjects(taskSet []byte, fileName fileName) (objects, error) {
	var ts struct {
		Metadata struct{ Name string }
		Spec     struct {
			Tasks map[string]struct {
				Kind      string
				Inputs    []string
				Output    string
				Resources map[string]map[string]json.RawMessage
				Artifact  struct{ Path string }
			}
		}
	}
	if err := json.Unmarshal(taskSet, &ts); err != nil {
		return nil, err
	}

	var errs []error
	refuse := func(format string, args ...any) {
		errs = append(errs, fmt.Errorf(format, args...))
	}
	objs := objects{}
	producers := map[string]string{} // the Resources task of each output
	files := map[string]string{}     // the file name of each output
	names := slices.Sorted(maps.Keys(ts.Spec.Tasks))
	for _, name := range names {
		task := ts.Spec.Tasks[name]
		switch task.Kind {
		case "Artifact":
			continue
		case "Resources":
		default:
			refuse("the task %s is a %s task, and only a site starts one", name, task.Kind)
			continue
		}
		var found []map[string]any
		for _, byName := range task.Resources {
			for _, raw := range byName {
				var o map[string]any
				if err := utiljson.Unmarshal(raw, &o); err != nil {
					return nil, err
				}
				if err := objs.add(o); err != nil {
					refuse("the task %s: %w", name, err)
				}
				found = append(found, o)
			}
		}
		if len(found) != 1 {
			refuse("the task %s has %d objects, not one", name, len(found))
			continue
		}
		file, err := fileName(found[0])
		if err != nil {
			return nil, err
		}
		if files[task.Output] != "" {
			refuse("two tasks have the output %s", task.Output)
		}
		files[task.Output], producers[task.Output] = file, name
	}

	written := map[string]string{} // the artifact task of each output
	paths := map[string]string{}   // the artifact task of each path
	for _, name := range names {
		task := ts.Spec.Tasks[name]
		if task.Kind != "Artifact" {
			continue
		}
		if len(task.Inputs) != 1 || files[task.Inputs[0]] == "" {
			refuse("the task %s takes %q, not the output of one Resources task", name, task.Inputs)
			continue
		}
		input := task.Inputs[0]
		if want := ts.Metadata.Name + "/" + files[input]; task.Artifact.Path != want {
			refuse("the task %s writes %s, and the name of its object is %s", name, task.Artifact.Path, want)
		}
		if other, ok := written[input]; ok {
			refuse("the tasks %s and %s write the same object", other, name)
		}
		if other, ok := paths[task.Artifact.Path]; ok {
			refuse("the tasks %s and %s write the same file, %s", other, name, task.Artifact.Path)
		}
		written[input], paths[task.Artifact.Path] = name, name
	}
	for _, output := range slices.Sorted(maps.Keys(files)) {
		if written[output] == "" {
			refuse("no Artifact task writes the object of the task %s", producers[output])
		}
	}
	if len(ts.Spec.Tasks) == 0 {
		refuse("it has no tasks")
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf("the TaskSet %s: %w\n%s", ts.Metadata.Name, errors.Join(errs...), fixTaskSet)
	}
	if err := checkImages(objs); err != nil {
		return nil, fmt.Errorf("the TaskSet %s: %w", ts.Metadata.Name, err)
	}
	return objs, nil
}
