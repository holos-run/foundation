package convert

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"cuelang.org/go/cue"
	utiljson "k8s.io/apimachinery/pkg/util/json"
)

// fixTaskSet ends every error of taskSetObjects.
const fixTaskSet = "with its defaults, a package writes one file for each object, without Kustomize or kubectl-slice: " +
	"use the shared shape, " + minShape + ` or later, and see "One file for each object" in README.md`

// fileName is the name of the file of an object, by its two keys, such as
// apps_v1_Deployment_kube-system_coredns.yaml.
func fileName(o map[string]any) (string, error) {
	kind, name, err := objectKeys(o)
	return strings.ReplaceAll(kind+"_"+name, "/", "_") + ".yaml", err
}

// checkSiteFields refuses a component, of a package or of a meta-package, that sets a field
// by default that is for a site alone. No task shows most of them until a site adds a patch.
func checkSiteFields(component cue.Value) error {
	if v := component.LookupPath(cue.ParsePath("noSlice")); v.Exists() {
		if on, err := v.Bool(); err != nil || on {
			return errors.New("noSlice is not false by default, and only a site sets it")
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
	// A site could not take a rule of a package away.
	if component.LookupPath(cue.ParsePath("taskSet.spec.policy")).Exists() {
		return errors.New("taskSet.spec.policy is set, and only a site sets it")
	}
	return nil
}

// checkNoConstraints refuses a component of a package that sets constraints.
func checkNoConstraints(component cue.Value) error {
	if v := component.LookupPath(cue.ParsePath("constraints")); v.Exists() && !unconstrained(v, 2) {
		return errors.New("constraints is not empty by default, and only a site or a meta-package sets it")
	}
	return nil
}

// checkDefaultConstraints refuses a component of a meta-package whose constraints have more
// than defaults, since a site could not take the rest back. Each struct has to be open, or
// a site could not add to it.
func checkDefaultConstraints(component cue.Value) error {
	v := component.LookupPath(cue.ParsePath("constraints"))
	if !v.Exists() {
		return nil
	}
	return onlyDefaults("constraints", v)
}

func onlyDefaults(path string, v cue.Value) error {
	if op, _ := cue.Dereference(v).Expr(); v.IncompleteKind() != cue.StructKind || op == cue.OrOp {
		if !overridable(v) {
			return fmt.Errorf(`%s is %v, and a meta-package sets only a default that takes any other value, such as string | *"-10"`, path, v)
		}
		return nil
	}
	if !v.Allows(cue.AnyString) {
		return fmt.Errorf("%s is closed, so a site cannot add a constraint: add ... to it", path)
	}
	iter, err := v.Fields(cue.Optional(true), cue.Patterns(true))
	if err != nil {
		return cueError(err)
	}
	for iter.Next() {
		sel := iter.Selector()
		label := strings.TrimRight(sel.String(), "?!")
		switch sel.ConstraintType() {
		case cue.PatternConstraint:
			label = fmt.Sprintf("[%v]", sel.Pattern())
		case cue.RequiredConstraint:
			return fmt.Errorf("%s.%s is required, and a meta-package sets only a default", path, label)
		}
		if err := onlyDefaults(path+"."+label, iter.Value()); err != nil {
			return err
		}
	}
	return nil
}

// overridable reports whether v has a default, and takes any other value of the same type,
// such as string | *"-10".
func overridable(v cue.Value) bool {
	d, ok := v.Default()
	if !ok || v.IsConcrete() {
		return false
	}
	var others []any
	switch d.Kind() {
	case cue.StringKind:
		others = []any{"", "a value that no package has"}
	case cue.IntKind, cue.FloatKind, cue.NumberKind:
		others = []any{-987654321, 987654321}
	case cue.BoolKind:
		others = []any{true, false}
	default:
		return false
	}
	for _, other := range others {
		if v.Unify(v.Context().Encode(other)).Err() != nil {
			return false
		}
	}
	return true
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
// that does not write one file for each object, with the name of fileName, or that
// needs any other task to do so. It also refuses an image without a digest.
func taskSetObjects(taskSet []byte) (objects, error) {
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
