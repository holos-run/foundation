package convert

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestFiles renders the three cases of a component.
func TestFiles(t *testing.T) {
	dir := demo(t, nil)
	mustRun(t, dir)
	const patch = `patches: Service: "demo/demo": metadata: labels: a: "b"`
	each := []string{
		"demo-app/configmap-demo.yaml",
		"demo-app/customresourcedefinition-demos.example.com.yaml",
		"demo-app/deployment-demo.yaml",
		"demo-app/service-demo.yaml",
		"demo-app/serviceaccount-demo.yaml",
	}
	for _, test := range []struct {
		fields string
		want   []string
	}{
		{`{}`, each},
		{`annotations: a: "b"`, each},
		{`slice: true`, each},
		{`patches: Service: {}`, each},
		{patch, []string{"demo-app/resources.yaml"}},
		{patch + `, slice: true, buildContext: tempDir: "/build"`, each},
	} {
		files, err := renderFiles(t, dir, test.fields)
		if err != nil {
			t.Errorf("%s: %v", test.fields, err)
			continue
		}
		if got := slices.Sorted(maps.Keys(files)); !slices.Equal(got, test.want) {
			t.Errorf("%s: got the files %q, want %q", test.fields, got, test.want)
		}
	}
	_, err := renderFiles(t, dir, patch+`, slice: true`)
	wantError(t, err, "tempDir")

	// A misspelled parameter stops the render in each case.
	for _, fields := range []string{``, patch + `, `, patch + `, slice: true, buildContext: tempDir: "/build", `} {
		_, err := renderFiles(t, dir, fields+`config: gone: "x"`)
		wantError(t, err, "gone: field not allowed")
	}
}

// TestNullAnnotations is for upstream objects that have annotations: null.
func TestNullAnnotations(t *testing.T) {
	dir := demo(t, nil)
	edit(t, dir, "module:", `extra:
  - {apiVersion: v1, kind: Namespace, metadata: {name: none, annotations: null}}
  - {apiVersion: v1, kind: Namespace, metadata: {name: own, annotations: {a: own, b: own}}}
module:`)
	mustRun(t, dir)
	objs, err := renderPackage(t, dir, `annotations: a: "all", annotationsFor: Namespace: own: b: "one"`)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"none": `{"a":"all"}`, "own": `{"a":"own","b":"one"}`} {
		got, err := json.Marshal(get(t, objs["v1/Namespace"][name], "metadata.annotations"))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Errorf("%s has the annotations %s, want %s", name, got, want)
		}
	}
}

func TestRefusesSameFileName(t *testing.T) {
	const role = `extra:
  - {apiVersion: rbac.authorization.k8s.io/v1, kind: Role, metadata: {name: x, namespace: a}}
  - {apiVersion: rbac.authorization.k8s.io/v1, kind: Role, metadata: {name: x, namespace: b}}
module:`
	dir := demo(t, nil)
	edit(t, dir, "module:", role)
	_, err := Run(context.Background(), Options{ResolveImage: testDigest, Dir: dir})
	wantError(t, err, "rbac.authorization.k8s.io/v1/Role a/x and rbac.authorization.k8s.io/v1/Role b/x need the same file name, role-x.yaml")

	// The names of two files can differ and those of their tasks not.
	dir = demo(t, nil)
	edit(t, dir, "module:", strings.NewReplacer("{name: x, namespace: a}", "{name: x.y}", "{name: x, namespace: b}", "{name: x-y}").Replace(role))
	_, err = Run(context.Background(), Options{ResolveImage: testDigest, Dir: dir})
	wantError(t, err, `"resource-role-x-y"`)

	// A person can write the same into a package without the converter.
	dir = t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../packages/cluster-ca")); err != nil {
		t.Fatal(err)
	}
	same := `package cluster_ca

#Component: _resources: Issuer: "cluster-ca-bootstrap": {
	apiVersion: "cert-manager.io/v1"
	kind:       "Issuer"
	metadata: name: "cluster-ca-bootstrap"
}
`
	if err := os.WriteFile(filepath.Join(dir, "same.cue"), []byte(same), 0o644); err != nil {
		t.Fatal(err)
	}
	err = Render(dir, nil)
	wantError(t, err, `"Issuer cert-manager/cluster-ca-bootstrap"`)
	wantError(t, err, `"Issuer cluster-ca-bootstrap"`)
}

// TestRenderChecksEveryComponent hides a component in a CUE package of its own.
func TestRenderChecksEveryComponent(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../packages/cluster-ca")); err != nil {
		t.Fatal(err)
	}
	if err := Render(dir, nil); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, "deep", "other")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	const component = `package other

#Component: taskSet: {metadata: name: "other", spec: tasks: customize: kind: "Kustomize"}
`
	if err := os.WriteFile(filepath.Join(other, "other.cue"), []byte(component), 0o644); err != nil {
		t.Fatal(err)
	}
	wantError(t, Render(dir, nil), "the TaskSet other: the task customize is a Kustomize task")
}

func TestRenderExample(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../packages/cluster-ca")); err != nil {
		t.Fatal(err)
	}
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("required.cue", "package cluster_ca\n\n#Config: site!: string\n")
	wantError(t, Render(dir, nil), "site")
	write("example.cue", "package cluster_ca\n\n#Example: #Config & {site: \"example\"}\n")
	if err := Render(dir, nil); err != nil {
		t.Error(err)
	}
	write("example.cue", "package cluster_ca\n\n#Example: #Config & {site: 1}\n")
	wantError(t, Render(dir, nil), "conflicting values")
}

func TestTaskSetObjects(t *testing.T) {
	const (
		a         = `{"apiVersion": "v1", "kind": "ConfigMap", "metadata": {"name": "a"}}`
		b         = `{"apiVersion": "v1", "kind": "ConfigMap", "metadata": {"name": "b"}}`
		resourceA = `"r-a": {"kind": "Resources", "output": "a", "resources": {"ConfigMap": {"a": ` + a + `}}}`
		artifactA = `"a-a": {"kind": "Artifact", "inputs": ["a"], "artifact": {"path": "demo/configmap-a.yaml"}}`
	)
	for _, test := range []struct{ name, tasks, want string }{
		{"one file for each object", resourceA + "," + artifactA, ""},
		{"no tasks", ``, "it has no tasks"},
		{"two objects in one file", strings.Replace(resourceA, `"a": {`, `"b": `+b+`, "a": {`, 1) + "," + artifactA, "the task r-a has 2 objects, not one"},
		{"another file name", resourceA + "," + strings.Replace(artifactA, "configmap-a", "cm-a", 1), "the task a-a writes demo/cm-a.yaml, and the name of its object is demo/configmap-a.yaml"},
		{"another directory", resourceA + "," + strings.Replace(artifactA, "demo/", "other/", 1), "the name of its object is demo/configmap-a.yaml"},
		{"no artifact", resourceA, "no Artifact task writes the object of the task r-a"},
		{"two artifacts", resourceA + "," + artifactA + "," + strings.Replace(artifactA, "a-a", "a-b", 1), "the tasks a-a and a-b write the same object"},
		{"an artifact of something else", resourceA + "," + artifactA + `, "x": {"kind": "Artifact", "inputs": ["b"]}`, `the task x takes ["b"]`},
		{"the same file from two objects",
			strings.ReplaceAll(resourceA+","+artifactA, `{"name": "a"}`, `{"name": "a", "namespace": "x"}`) + "," +
				strings.NewReplacer("r-a", "r-b", "a-a", "a-b", `"output": "a"`, `"output": "b"`, `["a"]`, `["b"]`, `{"name": "a"}`, `{"name": "a", "namespace": "y"}`).Replace(resourceA+","+artifactA),
			"the tasks a-a and a-b write the same file, demo/configmap-a.yaml"},
		{"kustomize", resourceA + "," + artifactA + `, "k": {"kind": "Kustomize", "inputs": ["a"], "output": "c"}`, "the task k is a Kustomize task"},
		{"kubectl-slice", resourceA + "," + artifactA + `, "s": {"kind": "Command"}`, "the task s is a Command task"},
	} {
		t.Run(test.name, func(t *testing.T) {
			objs, err := taskSetObjects([]byte(`{"metadata": {"name": "demo"}, "spec": {"tasks": {`+test.tasks+`}}}`), sliceName)
			if test.want != "" {
				wantError(t, err, test.want)
				wantError(t, err, fixTaskSet)
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if objs.len() != 1 || objs["v1/ConfigMap"]["a"] == nil {
				t.Errorf("got the objects %v", objs)
			}
		})
	}
}
