package convert

import (
	"bytes"
	"io/fs"
	"maps"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cuelabs.dev/go/oci/ociregistry/ocimem"
	"cuelabs.dev/go/oci/ociregistry/ociserver"
	"cuelang.org/go/cue"
	"cuelang.org/go/mod/modregistry"
	"cuelang.org/go/mod/module"
	"cuelang.org/go/mod/modzip"
)

const shapeDir = "../packages/package"

// serveShape puts the shared module of the working tree in a registry of its own, and
// makes CUE use it. The module comes from a registry, as in a site, since CUE hides
// some fields only from another module.
func serveShape(t *testing.T) {
	t.Helper()
	mv := module.MustNewVersion(shapeModule+"@v0", "v0.0.1")
	var zip bytes.Buffer
	if err := modzip.CreateFromDir(&zip, mv, shapeDir); err != nil {
		t.Fatal(err)
	}
	registry := ocimem.New()
	if err := modregistry.NewClient(registry).PutModule(t.Context(), mv, bytes.NewReader(zip.Bytes()), int64(zip.Len())); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(ociserver.New(registry, nil))
	t.Cleanup(srv.Close)

	cache := t.TempDir()
	t.Cleanup(func() { // CUE makes its cache read-only.
		filepath.WalkDir(cache, func(name string, _ fs.DirEntry, _ error) error { return os.Chmod(name, 0o700) })
	})
	t.Setenv("CUE_CACHE_DIR", cache)
	t.Setenv("CUE_REGISTRY", strings.TrimPrefix(srv.URL, "http://")+"+insecure")
}

// shaped copies a package and puts the shared module in the place of its copy of
// component.cue. Only the objects and #Config stay.
func shaped(t *testing.T, name string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../packages/"+name)); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(dir, "component.gen.cue")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "component.cue", `package `+strings.ReplaceAll(name, "-", "_")+`

import "packages.holos.run/package:shape"

#Component: {
	shape.#Component
	config: #Config
	parts: {name: _name, schema: #Config, resources: _resources}

	_config: config
	_name:   string
	_resources: [string]: [string]: {...}
}

_#ContainerResources: shape.#ContainerResources
`)
	writeFile(t, dir, "cue.mod/module.cue", `module: "packages.holos.run/`+name+`@v0"
language: version: "v0.17.1"
deps: "`+shapeModule+`@v0": v: "v0.0.1"
`)
	return dir
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

const buildContext = `, buildContext: tempDir: "/build"`

// TestShapeFiles renders packages with the shared module and as they are today.
func TestShapeFiles(t *testing.T) {
	serveShape(t)
	for _, pkg := range []struct{ name, fields, patch string }{
		{"coredns", `annotations: a: "all", annotationsFor: Service: "kube-system/kube-dns": a: "one"
			config: workloads: "Deployment/coredns": containers: coredns: limits: {cpu: null, memory: "256Mi"}`,
			`patches: Deployment: "kube-system/coredns": spec: template: spec: hostNetwork: true`},
		{"cluster-ca", `annotationsFor: ClusterIssuer: "cluster-ca": a: "one"`,
			`patches: Certificate: "cert-manager/cluster-ca": spec: duration: "43800h"`},
	} {
		dir := shaped(t, pkg.name)
		for _, test := range []struct{ name, now, today string }{
			{"defaults", `{}`, `{}`},
			{"annotations and parameters", pkg.fields, pkg.fields},
			{"a patch", pkg.patch + buildContext, pkg.patch + `, slice: true` + buildContext},
			{"a patch and noSlice", pkg.patch + `, noSlice: true`, pkg.patch},
			{"noSlice alone", `noSlice: true`, `{}`},
			{"sliceArgs alone", `sliceArgs: ["--debug"]`, `{}`},
		} {
			t.Run(pkg.name+" with "+test.name, func(t *testing.T) {
				got, err := renderFiles(t, dir, test.now)
				if err != nil {
					t.Fatal(err)
				}
				want, err := renderFiles(t, "../packages/"+pkg.name, test.today)
				if err != nil {
					t.Fatal(err)
				}
				if len(want) == 0 || !maps.EqualFunc(got, want, bytes.Equal) {
					t.Errorf("got the files %q, want %q with the same content",
						slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want)))
				}
			})
		}
		if err := Render(dir, nil); err != nil {
			t.Errorf("holospkg check refuses %s: %v", pkg.name, err)
		}
	}
}

// TestShapeRefuses has each rule that stops a render.
func TestShapeRefuses(t *testing.T) {
	serveShape(t)
	coredns, clusterCA := shaped(t, "coredns"), shaped(t, "cluster-ca")
	const patch = `patches: Service: "kube-system/kube-dns": metadata: labels: a: "b"`
	for _, test := range []struct{ name, dir, fields, want string }{
		{"a misspelled parameter", coredns, `config: gone: "x"`, "gone: field not allowed"},
		{"a misspelled parameter with a patch", coredns, patch + buildContext + `, config: gone: "x"`, "gone: field not allowed"},
		{"a patch of no object", coredns, `patches: Service: gone: a: "b"` + buildContext, "patches: the package has no Service gone"},
		{"a patch of no container", coredns, `patches: Deployment: "kube-system/coredns": spec: template: spec: containers: [{name: "gone"}]` + buildContext,
			"patches: Deployment kube-system/coredns has no container gone"},
		{"a patch of no init container", coredns, `patches: Deployment: "kube-system/coredns": spec: template: spec: initContainers: [{name: "gone"}]` + buildContext,
			"patches: Deployment kube-system/coredns has no container gone"},
		{"annotations of no object", coredns, `annotationsFor: Service: gone: a: "b"`, "annotationsFor: the package has no Service gone"},
		{"a patch without the buildContext", coredns, patch, "patches need buildContext, or noSlice: true"},
		{"a task of the site", coredns, `taskSet: spec: tasks: more: kind: "Command"`, "more: field not allowed"},
		{"an RSA key", clusterCA, `config: privateKey: algorithm: "RSA"`, "conflicting values"},
		{"a small key", clusterCA, `config: privateKey: size: 256`, "conflicting values"},
		{"a patch with an RSA key", clusterCA, `patches: Certificate: "cert-manager/cluster-ca": spec: privateKey: algorithm: "RSA"` + buildContext, "conflicting values"},
		{"a patch with a small key", clusterCA, `patches: Certificate: "cert-manager/cluster-ca": spec: privateKey: size: 256` + buildContext, "conflicting values"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := renderFiles(t, test.dir, test.fields)
			wantError(t, err, test.want)
			for _, other := range []string{"tempDir", "the package has no"} {
				if err != nil && strings.Contains(err.Error(), other) && !strings.Contains(test.want, other) {
					t.Errorf("the error also says %q: %v", other, err)
				}
			}
		})
	}

	// holos first loads a site without its tags, so a patch without the buildContext is
	// no error until a value is needed.
	component, err := loadComponent(coredns)
	if err != nil {
		t.Fatal(err)
	}
	for _, fields := range []string{patch, patch + `, buildContext: {}`} {
		site := component.Unify(component.Context().CompileString(fields))
		if err := site.Validate(); err != nil {
			t.Errorf("%s stops holos before it gives the buildContext: %v", fields, cueError(err))
		}
	}

	// An error in config does not show as an object that is not there.
	dir := shaped(t, "coredns")
	writeFile(t, dir, "site.cue", "package coredns\n\nsite: #Component & {"+patch+`, noSlice: true, config: gone: "x"}`+"\n")
	_, err = loadPackage(dir, nil)
	wantError(t, err, "gone: field not allowed")
	if err != nil && strings.Contains(err.Error(), "the package has no") {
		t.Errorf("the error names an object too: %v", err)
	}

	// What a package gives can break a rule too.
	const issuer = `{apiVersion: "cert-manager.io/v1", kind: "Issuer", metadata: name: "cluster-ca-bootstrap"}`
	for _, test := range []struct{ name, resources, want string }{
		{"a certificate without a key", `Certificate: more: {kind: "Certificate", metadata: name: "more", spec: secretName: "more"}`, "algorithm: field is required but not present"},
		{"two objects with one file name", `Issuer: "cluster-ca-bootstrap": ` + issuer, `"Issuer cluster-ca-bootstrap"`},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := shaped(t, "cluster-ca")
			writeFile(t, dir, "more.cue", "package cluster_ca\n\n#Component: _resources: "+test.resources+"\n")
			wantError(t, Render(dir, nil), test.want)
		})
	}
}

// TestShapeSliceArgs looks at the command, since the arguments go to kubectl-slice as
// they are.
func TestShapeSliceArgs(t *testing.T) {
	serveShape(t)
	component, err := loadComponent(shaped(t, "coredns"))
	if err != nil {
		t.Fatal(err)
	}
	v := component.Unify(component.Context().CompileString(`
		patches: Service: "kube-system/kube-dns": metadata: labels: a: "b"
		sliceArgs: ["--exclude-kind=Service"]
		buildContext: {tempDir: "/build", holosExecutable: "/bin/holos"}
	`))
	var got []string
	if err := v.LookupPath(cue.ParsePath("taskSet.spec.tasks.slice.command.args")).Decode(&got); err != nil {
		t.Fatal(cueError(err))
	}
	want := []string{"/bin/holos", "kubectl-slice", "--quiet", "--exclude-kind=Service", "-f", "/build/customized.yaml", "-o", "/build/sliced"}
	if !slices.Equal(got, want) {
		t.Errorf("the command is %q, want %q", got, want)
	}
}

// TestKubectlSlice uses the step alone, as a caller does.
func TestKubectlSlice(t *testing.T) {
	serveShape(t)
	dir := shaped(t, "coredns")
	writeFile(t, dir, "caller.cue", `package coredns

import "packages.holos.run/package:shape"

caller: (shape.#KubectlSlice & {input: "all.yaml", output: "files", buildContext: tempDir: "/build"}).task
`)
	pkg, err := loadPackage(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pkg.LookupPath(cue.ParsePath("caller")).MarshalJSON()
	if err != nil {
		t.Fatal(cueError(err))
	}
	const want = `{"kind":"Command","inputs":["all.yaml"],"output":"files",` +
		`"command":{"args":["holos","kubectl-slice","--quiet","-f","/build/all.yaml","-o","/build/files"]}}`
	if string(got) != want {
		t.Errorf("the task is %s, want %s", got, want)
	}
}

// TestShapeNullAnnotations is for upstream objects that have annotations: null.
func TestShapeNullAnnotations(t *testing.T) {
	serveShape(t)
	dir := shaped(t, "cluster-ca")
	writeFile(t, dir, "more.cue", `package cluster_ca

#Component: _resources: Namespace: more: {apiVersion: "v1", kind: "Namespace", metadata: {name: "more", annotations: null}}
`)
	objs, err := renderPackage(t, dir, `annotations: a: "b"`)
	if err != nil {
		t.Fatal(err)
	}
	if got := get(t, objs["Namespace"]["more"], "metadata.annotations.a"); got != "b" {
		t.Errorf("the annotation is %v, want b", got)
	}
}

// TestRenderShape checks the shared module itself, which has no objects. No other module
// may go without them.
func TestRenderShape(t *testing.T) {
	if err := Render(shapeDir, nil); err != nil {
		t.Error(err)
	}

	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(shapeDir)); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"packages.holos.run/package-two", "packages.holos.run/other/package", "example.com/package"} {
		writeFile(t, dir, "cue.mod/module.cue", "module: \""+name+"@v0\"\nlanguage: version: \"v0.17.1\"\n")
		if err := Render(dir, nil); err == nil {
			t.Errorf("%s passes without an object", name)
		}
	}

	// A mistake in the shared module still counts, and so does a component beside the shape.
	writeFile(t, dir, "cue.mod/module.cue", "module: \""+shapeModule+"@v0\"\nlanguage: version: \"v0.17.1\"\n")
	if err := os.Mkdir(filepath.Join(dir, "other"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "other/other.cue", "package other\n\n#Component: taskSet: {metadata: name: \"other\", spec: tasks: {}}\n")
	wantError(t, Render(dir, nil), "it has no tasks")
	writeFile(t, dir, "more.cue", "package shape\n\n#Component: noSlice: string\n")
	wantError(t, Render(dir, nil), "noSlice")
}
