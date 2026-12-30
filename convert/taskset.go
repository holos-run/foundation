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

var fileNameTemplate = template.Must(template.New("file name").Funcs(slicetemplate.Functions).Parse(slice.DefaultTemplateName))

// fileName returns the name that kubectl-slice gives to the file of an object.
func fileName(o map[string]any) (string, error) {
	var b strings.Builder
	err := fileNameTemplate.Execute(&b, o)
	return b.String(), err
}

// checkFileNames refuses two objects that need the same file name. kubectl-slice
// puts both in one file, so no package can have them in one component.
func checkFileNames(objs objects) error {
	seen := map[string]string{}
	for kind, name := range objs.all() {
		file, err := fileName(objs[kind][name])
		if err != nil {
			return err
		}
		id := kind + " " + name
		if other, ok := seen[file]; ok {
			return fmt.Errorf("%s and %s need the same file name, %s: a component can have only one of them", other, id, file)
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
	return nil
}

// taskSetObjects returns the objects of a TaskSet in JSON. It refuses a TaskSet
// that does not write one file for each object, as kubectl-slice names them, or
// that needs any other task to do so. It also refuses an image without a digest.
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
			refuse("the task %s writes %s, and kubectl-slice names it %s", name, task.Artifact.Path, want)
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
