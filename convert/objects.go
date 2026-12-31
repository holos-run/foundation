package convert

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"iter"
	"maps"
	"reflect"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/runtime/schema"
	utiljson "k8s.io/apimachinery/pkg/util/json"
	utilyaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/kustomize/kyaml/openapi"
	kyaml "sigs.k8s.io/kustomize/kyaml/yaml"
	"sigs.k8s.io/yaml"
)

// objects holds Kubernetes objects by kind, such as apps/v1/Deployment or v1/Service,
// and then by name, or by namespace/name for an object that has a namespace. "Select an
// object" in README.md has these keys.
type objects map[string]map[string]map[string]any

// all yields the kind and the name of each object, in order.
func (objs objects) all() iter.Seq2[string, string] {
	return func(yield func(string, string) bool) {
		for _, kind := range slices.Sorted(maps.Keys(objs)) {
			for _, name := range slices.Sorted(maps.Keys(objs[kind])) {
				if !yield(kind, name) {
					return
				}
			}
		}
	}
}

func (objs objects) len() int {
	n := 0
	for _, m := range objs {
		n += len(m)
	}
	return n
}

// objectKeys returns the kind and the name of an object, as the type objects has them.
func objectKeys(o map[string]any) (kind, name string, err error) {
	apiVersion, _ := o["apiVersion"].(string)
	kind, _ = o["kind"].(string)
	meta, _ := o["metadata"].(map[string]any)
	name, _ = meta["name"].(string)
	if apiVersion == "" || kind == "" || name == "" {
		return "", "", fmt.Errorf("an object has no apiVersion, no kind or no name: apiVersion %q, kind %q, name %q", apiVersion, kind, name)
	}
	if ns, _ := meta["namespace"].(string); ns != "" {
		name = ns + "/" + name
	}
	return apiVersion + "/" + kind, name, nil
}

// groupKind returns the group and the kind of a key such as apps/v1/Deployment.
func groupKind(key string) schema.GroupKind {
	i := strings.LastIndex(key, "/")
	return schema.FromAPIVersionAndKind(key[:max(i, 0)], key[i+1:]).GroupKind()
}

func isCRD(kind string) bool {
	return groupKind(kind) == schema.GroupKind{Group: "apiextensions.k8s.io", Kind: "CustomResourceDefinition"}
}

// kinds returns each key that has the kind alone, such as apps/v1/Deployment for
// Deployment, and an object with the name.
func (objs objects) kinds(kind, name string) []string {
	var found []string
	for _, key := range slices.Sorted(maps.Keys(objs)) {
		if groupKind(key).Kind == kind && objs[key][name] != nil {
			found = append(found, key)
		}
	}
	return found
}

func (objs objects) add(o map[string]any) error {
	kind, name, err := objectKeys(o)
	if err != nil {
		return err
	}
	if objs[kind][name] != nil {
		return fmt.Errorf("two objects are %s %s", kind, name)
	}
	for other := range objs {
		if objs[other][name] != nil && groupKind(other) == groupKind(kind) {
			return fmt.Errorf("%s %s and %s %s are one object in two versions", min(kind, other), name, max(kind, other), name)
		}
	}
	if objs[kind] == nil {
		objs[kind] = map[string]map[string]any{}
	}
	objs[kind][name] = o
	return nil
}

// splitCRDs returns the CRDs and the other objects.
func (objs objects) splitCRDs() (crds, rest objects) {
	crds, rest = objects{}, objects{}
	for kind, byName := range objs {
		if isCRD(kind) {
			crds[kind] = byName
		} else {
			rest[kind] = byName
		}
	}
	return crds, rest
}

// parseObjects reads the documents of a manifest as Kubernetes does.
func parseObjects(manifest []byte) (objects, error) {
	objs := objects{}
	r := utilyaml.NewYAMLReader(bufio.NewReader(bytes.NewReader(manifest)))
	for {
		doc, err := r.Read()
		if errors.Is(err, io.EOF) {
			return objs, nil
		}
		if err != nil {
			return nil, err
		}
		o, err := parseObject(doc)
		if err != nil {
			return nil, err
		}
		if len(o) == 0 {
			continue // only comments
		}
		if err := objs.add(o); err != nil {
			return nil, err
		}
	}
}

func parseObject(doc []byte) (map[string]any, error) {
	b, err := yaml.YAMLToJSONStrict(doc)
	if err != nil {
		return nil, err
	}
	var o map[string]any
	return o, utiljson.Unmarshal(b, &o)
}

// setNamespace gives the namespace to each object that needs one and has none, and to the
// service accounts in the subjects of the bindings, as Kustomize does.
func (objs objects) setNamespace(namespace string) error {
	for kind, byName := range objs {
		for _, name := range slices.Collect(maps.Keys(byName)) {
			o := byName[name]
			if subjects, ok := o["subjects"].([]any); ok {
				for _, x := range subjects {
					if s, _ := x.(map[string]any); s["kind"] == "ServiceAccount" && s["namespace"] == nil {
						s["namespace"] = namespace
					}
				}
			}
			meta := o["metadata"].(map[string]any)
			if meta["namespace"] != nil {
				continue
			}
			i := strings.LastIndex(kind, "/")
			namespaced, known := openapi.IsNamespaceScoped(kyaml.TypeMeta{APIVersion: kind[:i], Kind: kind[i+1:]})
			if !known {
				return fmt.Errorf("namespace: %s %s has none, and only Kubernetes' own kinds get one", kind, name)
			}
			if !namespaced {
				continue
			}
			meta["namespace"] = namespace
			delete(byName, name)
			if err := objs.add(o); err != nil {
				return err
			}
		}
	}
	return nil
}

// customize sets the namespace, merges the patches of the package into the objects, and adds
// the extra ones.
func (s Spec) customize(objs objects) error {
	if s.Namespace != "" {
		if err := objs.setNamespace(s.Namespace); err != nil {
			return err
		}
	}
	for kind, byName := range s.Patches {
		for name, patch := range byName {
			o := objs[kind][name]
			if o == nil {
				err := fmt.Errorf("patches: upstream has no %s %s", kind, name)
				if others := objs.kinds(groupKind(kind).Kind, name); len(others) > 0 {
					err = fmt.Errorf("%w: it has %s", err, strings.Join(others, " and "))
				}
				return err
			}
			p, err := normalize(patch)
			if err != nil {
				return err
			}
			if err := remove(o, p); err != nil {
				return fmt.Errorf("patches: %s %s: %w", kind, name, err)
			}
			if hasDirective(p) {
				return fmt.Errorf("patches: %s %s: a $patch is where it does nothing: only an item of a list that upstream has can be deleted", kind, name)
			}
			merge(o, p)
		}
	}
	for _, x := range s.Extra {
		o, err := normalize(x)
		if err != nil {
			return err
		}
		if err := objs.add(o); err != nil {
			return fmt.Errorf("extra: %w", err)
		}
	}
	return nil
}

// normalize copies a map, with the types of parseObjects.
func normalize(o map[string]any) (map[string]any, error) {
	if len(o) == 0 {
		return map[string]any{}, nil
	}
	b, err := yaml.Marshal(o)
	if err != nil {
		return nil, err
	}
	return parseObject(b)
}

// remove takes out of the lists in o what the patch deletes, and takes that out of the
// patch. As in a strategic merge patch, a list has {name: <name>, $patch: delete}, such as
// for a container that no chart value turns off.
func remove(o, patch map[string]any) error {
	for _, k := range slices.Sorted(maps.Keys(patch)) {
		switch v := patch[k].(type) {
		case map[string]any:
			if next, ok := o[k].(map[string]any); ok {
				if err := remove(next, v); err != nil {
					return err
				}
			}
		case []any:
			names := map[string]bool{}
			for _, x := range v {
				if m, _ := x.(map[string]any); m["$patch"] == "delete" {
					name, _ := m["name"].(string)
					if name == "" {
						return fmt.Errorf("%s: $patch: delete needs the name of the item", k)
					}
					names[name] = true
				}
			}
			if len(names) == 0 {
				continue
			}
			if len(names) != len(v) {
				return fmt.Errorf("%s: a list with $patch: delete has nothing else, and each name once", k)
			}
			list, _ := o[k].([]any)
			kept := slices.DeleteFunc(slices.Clone(list), func(x any) bool {
				m, _ := x.(map[string]any)
				name, _ := m["name"].(string)
				return names[name]
			})
			if len(list)-len(kept) != len(names) {
				return fmt.Errorf("%s: upstream does not have every item that $patch: delete names", k)
			}
			o[k] = kept
			delete(patch, k)
		}
	}
	return nil
}

// hasDirective says whether a $patch is left, which merge would write into the object.
func hasDirective(v any) bool {
	switch v := v.(type) {
	case map[string]any:
		if _, ok := v["$patch"]; ok {
			return true
		}
		for _, x := range v {
			if hasDirective(x) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(v, hasDirective)
	}
	return false
}

func merge(dst, src map[string]any) {
	for k, v := range src {
		d, ok := dst[k].(map[string]any)
		s, isMap := v.(map[string]any)
		if ok && isMap {
			merge(d, s)
			continue
		}
		dst[k] = v
	}
}

// diff returns the places where two sets of objects differ. checksums has the
// default of each checksum in want: any other checksum is right there, since
// the package cannot make the one that Helm makes.
func diff(want, got objects, checksums map[string]string) []string {
	var out []string
	for kind, name := range want.all() {
		if got[kind][name] == nil {
			out = append(out, kind+" "+name)
			continue
		}
		out = append(out, diffValue(kind+" "+name, want[kind][name], got[kind][name], checksums)...)
	}
	for kind, name := range got.all() {
		if want[kind][name] == nil {
			out = append(out, kind+" "+name)
		}
	}
	return out
}

func diffValue(at string, want, got any, checksums map[string]string) []string {
	var out []string
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			return []string{at}
		}
		for _, k := range slices.Sorted(maps.Keys(w)) {
			if _, ok := g[k]; !ok {
				if w[k] != nil { // Kubernetes reads null as no field
					out = append(out, at+"."+k)
				}
				continue
			}
			out = append(out, diffValue(at+"."+k, w[k], g[k], checksums)...)
		}
		for _, k := range slices.Sorted(maps.Keys(g)) {
			if _, ok := w[k]; !ok {
				out = append(out, at+"."+k)
			}
		}
		return out
	case []any:
		g, ok := got.([]any)
		if !ok || len(w) != len(g) {
			return []string{at}
		}
		for i := range w {
			out = append(out, diffValue(fmt.Sprintf("%s[%d]", at, i), w[i], g[i], checksums)...)
		}
		return out
	case string:
		if def, ok := checksums[w]; ok {
			if g, _ := got.(string); isChecksum(g) && g != def {
				return nil
			}
			return []string{at}
		}
	}
	if !reflect.DeepEqual(want, got) {
		return []string{at}
	}
	return nil
}
