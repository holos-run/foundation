package convert

import (
	"bytes"
	"io/fs"
	"maps"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"cuelabs.dev/go/oci/ociregistry/ocimem"
	"cuelabs.dev/go/oci/ociregistry/ociserver"
	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"
	"cuelang.org/go/cue/load"
	"cuelang.org/go/mod/modregistry"
	"cuelang.org/go/mod/module"
	"cuelang.org/go/mod/modzip"
)

const shapeDir = "../packages/package"

// serveShape puts the shared module of the working tree in a registry of its own, and
// makes CUE use it. The module comes from a registry, as in a site, since CUE hides
// some fields only from another module.
func serveShape(t *testing.T) *modregistry.Client {
	t.Helper()
	registry := ocimem.New()
	client := modregistry.NewClient(registry)
	for _, version := range []string{"v0.0.1", fullNames} {
		putModule(t, client, shapeModule, version, shapeDir)
	}
	srv := httptest.NewServer(ociserver.New(registry, nil))
	t.Cleanup(srv.Close)

	cache := t.TempDir()
	t.Cleanup(func() { makeWritable(cache) })
	t.Setenv("CUE_CACHE_DIR", cache)
	t.Setenv("CUE_REGISTRY", strings.TrimPrefix(srv.URL, "http://")+"+insecure")
	return client
}

// makeWritable lets a test remove the cache of CUE, which CUE makes read-only.
func makeWritable(dir string) {
	filepath.WalkDir(dir, func(name string, _ fs.DirEntry, _ error) error { return os.Chmod(name, 0o700) })
}

// putModule releases the module in dir.
func putModule(t *testing.T, client *modregistry.Client, path, version, dir string) {
	t.Helper()
	mv := module.MustNewVersion(path+"@v0", version)
	var zip bytes.Buffer
	if err := modzip.CreateFromDir(&zip, mv, dir); err != nil {
		t.Fatal(err)
	}
	if err := client.PutModule(t.Context(), mv, bytes.NewReader(zip.Bytes()), int64(zip.Len())); err != nil {
		t.Fatal(err)
	}
}

// shaped copies a package and lets each component import the shared module. Only the
// objects and #Config stay.
func shaped(t *testing.T, name string) string {
	t.Helper()
	return withComponent(t, name, shapedCUE, "deps: \""+shapeModule+"@v0\": v: \"v0.0.1\"\n")
}

// fullKind is the full kind of an object in _resources.
var fullKind = regexp.MustCompile(`(?m)^(\t\t|\t_resources: )"[^" ]+/([A-Za-z]+)": `)

// copied copies a package and gives each component a copy of component.cue, which takes
// the objects by the kind alone.
func copied(t *testing.T, name string) string {
	t.Helper()
	dir := withComponent(t, name, componentCUE, "")
	for _, component := range componentDirs(t, dir) {
		files, err := filepath.Glob(component + "/*.cue")
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			b, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if i := bytes.Index(b, []byte("\t_resources: ")); i >= 0 {
				b = append(b[:i:i], fullKind.ReplaceAll(b[i:], []byte("$1$2: "))...)
				writeFile(t, component, filepath.Base(file), string(b))
			}
		}
	}
	return dir
}

// withComponent copies a package and replaces component.cue or component.gen.cue in each
// component, whether it has the copy or imports the shared module. A component whose file
// has another form stays as it is.
func withComponent(t *testing.T, name, content, deps string) string {
	t.Helper()
	const header = "package component\n"
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../packages/"+name)); err != nil {
		t.Fatal(err)
	}
	for _, component := range componentDirs(t, dir) {
		for _, file := range []string{"component.cue", "component.gen.cue"} {
			b, err := os.ReadFile(filepath.Join(component, file))
			if err != nil {
				continue
			}
			for _, form := range []string{componentCUE, shapedCUE} {
				if head, ok := strings.CutSuffix(string(b), strings.TrimPrefix(form[strings.Index(form, header):], header)); ok {
					writeFile(t, component, file, strings.Replace(content, header, head[strings.LastIndex(head, "package "):], 1))
				}
			}
		}
	}
	writeFile(t, dir, "cue.mod/module.cue", `module: "packages.holos.run/`+name+`@v0"
language: version: "v0.17.1"
`+deps)
	return dir
}

// componentDirs returns each directory of the package in dir that has a #Component. It
// refuses a CUE package that has neither that nor a #MetaPackage, so that none goes
// untested.
func componentDirs(t *testing.T, dir string) []string {
	t.Helper()
	var dirs []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		if d.Name() == "cue.mod" {
			return fs.SkipDir
		}
		files, err := filepath.Glob(filepath.Join(path, "*.cue"))
		if err != nil || len(files) == 0 {
			return err
		}
		var source []byte
		for _, file := range files {
			b, err := os.ReadFile(file)
			if err != nil {
				return err
			}
			source = append(source, b...)
		}
		switch {
		case bytes.Contains(source, []byte("\n#Component: ")):
			dirs = append(dirs, path)
		case !bytes.Contains(source, []byte("\n#MetaPackage: ")):
			t.Errorf("%s has no #Component and no #MetaPackage", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return dirs
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

const buildContext = `, buildContext: tempDir: "/build"`

// withFullNames gives the files of a component with a copy of component.cue the names that
// the shared module gives them.
func withFullNames(t *testing.T, files map[string][]byte) map[string][]byte {
	t.Helper()
	renamed := map[string][]byte{}
	for path, b := range files {
		if filepath.Base(path) != "resources.yaml" {
			o, err := parseObject(b)
			if err != nil {
				t.Fatal(err)
			}
			name, err := fullName(o)
			if err != nil {
				t.Fatal(err)
			}
			path = filepath.Dir(path) + "/" + name
		}
		renamed[path] = b
	}
	return renamed
}

// TestShapeFiles renders packages with the shared module and with a copy.
func TestShapeFiles(t *testing.T) {
	serveShape(t)
	for _, pkg := range []struct{ name, fields, patch, delete, stays string }{
		{"coredns", `annotations: a: "all", annotationsFor: Service: "kube-system/kube-dns": a: "one"
			config: workloads: "apps/v1/Deployment": "kube-system/coredns": containers: coredns: limits: {cpu: null, memory: "256Mi"}`,
			`patches: Deployment: "kube-system/coredns": spec: template: spec: hostNetwork: true`,
			`patches: Service: "kube-system/kube-dns": "$patch": "delete"`,
			`Deployment: "kube-system/coredns": "config.kubernetes.io/local-config": "false"`},
		{"cluster-ca", `annotationsFor: ClusterIssuer: "cluster-ca": a: "one"`,
			`patches: Certificate: "cert-manager/cluster-ca": spec: duration: "43800h"`,
			`patches: Certificate: "cert-manager/cluster-ca": "$patch": "delete"`,
			`Certificate: "cert-manager/cluster-ca": "config.kubernetes.io/local-config": "false"`},
	} {
		dir, copyDir := shaped(t, pkg.name), copied(t, pkg.name)
		local := strings.Replace(pkg.delete, `"$patch": "delete"`, `metadata: annotations: "config.kubernetes.io/local-config": "true"`, 1)
		for _, test := range []struct{ name, now, copy string }{
			{"defaults", `{}`, `{}`},
			{"annotations and parameters", pkg.fields, pkg.fields},
			{"a patch", pkg.patch + buildContext, pkg.patch + `, slice: true` + buildContext},
			{"a patch and noSlice", pkg.patch + `, noSlice: true`, pkg.patch},
			{"noSlice alone", `noSlice: true`, `{}`},
			{"sliceArgs alone", `sliceArgs: ["--template=x"]`, `{}`},
			{"a patch that deletes an object", pkg.delete + buildContext, pkg.delete + `, slice: true` + buildContext},
			{"a patch that makes an object local", local + buildContext, local + `, slice: true` + buildContext},
			{"an annotation that makes an object local", pkg.patch + `, annotations: "config.kubernetes.io/local-config": "true", annotationsFor: ` + pkg.stays + buildContext,
				pkg.patch + `, slice: true, annotations: "config.kubernetes.io/local-config": "true", annotationsFor: ` + pkg.stays + buildContext},
			{"local objects without a patch", `annotations: "config.kubernetes.io/local-config": "true"`, `annotations: "config.kubernetes.io/local-config": "true"`},
			{"a patch that deletes an object and noSlice", pkg.delete + `, noSlice: true`, pkg.delete},
		} {
			t.Run(pkg.name+" with "+test.name, func(t *testing.T) {
				got, err := renderFiles(t, dir, test.now)
				if err != nil {
					t.Fatal(err)
				}
				want, err := renderFiles(t, copyDir, test.copy)
				if err != nil {
					t.Fatal(err)
				}
				if want = withFullNames(t, want); len(want) == 0 || !maps.EqualFunc(got, want, bytes.Equal) {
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
			"patches: apps/v1/Deployment kube-system/coredns has no container gone"},
		{"a patch of no init container", coredns, `patches: Deployment: "kube-system/coredns": spec: template: spec: initContainers: [{name: "gone"}]` + buildContext,
			"patches: apps/v1/Deployment kube-system/coredns has no container gone"},
		{"annotations of no object", coredns, `annotationsFor: Service: gone: a: "b"`, "annotationsFor: the package has no Service gone"},
		{"a patch without the buildContext", coredns, patch, "patches need buildContext, or noSlice: true"},
		{"a task of the site", coredns, `taskSet: spec: tasks: more: kind: "Command"`, "more: field not allowed"},
		{"a task of the site with a patch", coredns, patch + buildContext + `, taskSet: spec: tasks: more: kind: "Command"`, "more: field not allowed"},
		{"an artifact of the site", coredns, `artifacts: "coredns/more.yaml": {task: "more", intermediate: "more"}`, "field not allowed"},
		{"a producer that is not there", coredns, `artifactProducer: "Site"`, "artifactProducer"},
		{"inputs of the site", coredns, `taskSet: spec: tasks: "artifact-v1-service-kube-system-kube-dns-a7d1c35c": inputs: ["more"]`, "conflicting values"},
		{"sliceArgs that leave a file out", coredns, patch + buildContext + `, sliceArgs: ["--exclude-kind=Service"]`,
			"missing input intermediate/coredns/v1_Service_kube-system_kube-dns.yaml"},
		{"sliceArgs with a template", coredns, patch + buildContext + `, sliceArgs: ["--template", "../{{.kind}}"]`, `sliceArgs: --template can change where the files go`},
		{"a caller without a producer", coredns, `artifactProducer: "Caller", artifacts: _, taskSet: spec: tasks: {
			for A in artifacts if A.task != "artifact-v1-service-kube-system-kube-dns-a7d1c35c" {(A.task): inputs: ["a"]}
		}`, `"artifact-v1-service-kube-system-kube-dns-a7d1c35c".inputs: field is required but not present`},
		{"a caller with two inputs", coredns, `artifactProducer: "Caller", taskSet: spec: tasks: "artifact-v1-service-kube-system-kube-dns-a7d1c35c": inputs: ["a", "b"]`, "incompatible list lengths"},
		{"a caller that changes a path", coredns, `artifactProducer: "Caller", taskSet: spec: tasks: "artifact-v1-service-kube-system-kube-dns-a7d1c35c": artifact: path: "more"`, "conflicting values"},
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
	component, err := loadComponent(coredns, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, fields := range []string{patch, patch + `, buildContext: {}`, `artifactProducer: "Caller"`, patch + `, artifactProducer: "Caller"`} {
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
	for _, test := range []struct{ name, resources, want string }{
		{"a certificate without a key", `Certificate: more: {apiVersion: "cert-manager.io/v1", kind: "Certificate", metadata: name: "more", spec: secretName: "more"}`, "algorithm: field is required but not present"},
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
	component, err := loadComponent(shaped(t, "coredns"), nil)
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
	want := []string{"/bin/holos", "kubectl-slice", "--quiet",
		"--template={{.apiVersion | replace \"/\" \"_\"}}_{{.kind}}_{{with .metadata.namespace}}{{.}}_{{end}}{{.metadata.name}}.yaml", "--exclude-kind=Service", "-f", "/build/customized.yaml", "-o", "/build/intermediate/coredns"}
	if !slices.Equal(got, want) {
		t.Errorf("the command is %q, want %q", got, want)
	}
}

// TestShapePathFlag has each way to make kubectl-slice read or write other files.
func TestShapePathFlag(t *testing.T) {
	serveShape(t)
	component, err := loadComponent(shaped(t, "coredns"), nil)
	if err != nil {
		t.Fatal(err)
	}
	refused := func(arg, producer string) error {
		v := component.Unify(component.Context().CompileString(`
			patches: Service: "kube-system/kube-dns": metadata: labels: a: "b"
			buildContext: tempDir: "/build"
			sliceArgs: ["--sort-by-kind", "` + arg + `"]
			artifactProducer: "` + producer + `"
		`))
		return v.LookupPath(cue.ParsePath("taskSet.spec.tasks.slice")).Err()
	}
	for _, arg := range []string{"--template", "--template=x", "-t", "-tx", "-t=x", "-qt", "-rqtx", "--config", "--config=x", "-c", "-cx",
		"--", "-o", "-ox", "--output-dir", "--output-dir=x", "-f", "-qfx", "--input-file=x", "-d", "--input-folder"} {
		wantError(t, refused(arg, "Package"), "sliceArgs: "+arg+" can change where the files go")
		if err := refused(arg, "Caller"); err != nil {
			t.Errorf("a caller cannot set %s: %v", arg, err)
		}
	}
	for _, arg := range []string{"--include-triple-dash", "--remove-comments", "--skip-non-k8s", "-s", "--exclude-kind=test"} {
		if err := refused(arg, "Package"); err != nil {
			t.Errorf("a site cannot set %s: %v", arg, err)
		}
	}
}

// callerCopies is a caller of a component that can have a patch.
const callerCopies = takeIntermediate + `buildContext: tempDir: "/build"
`

// TestShapeCaller adds a step that changes every file, as a site does.
func TestShapeCaller(t *testing.T) {
	serveShape(t)
	dir := shaped(t, "coredns")
	writeFile(t, dir, "mark.sh", `set -eu
cd "$1"
find . -type f | while read -r f; do
	mkdir -p "$2/$(dirname "$f")"
	{ cat "$f"; echo "# marked"; } > "$2/$f"
done
`)
	const (
		step = `
			artifactProducer: "Caller"
			artifacts:        _
			buildContext: tempDir: "/build"
			taskSet: spec: tasks: {
				mark: {
					kind: "Command"
					inputs: ["intermediate/coredns"]
					output: "marked"
					command: args: ["bash", "mark.sh", "/build/intermediate", "/build/marked"]
				}
				for Path, A in artifacts {(A.task): inputs: ["marked/\(Path)"]}
			}
		`
		patch  = `patches: Deployment: "kube-system/coredns": spec: template: spec: hostNetwork: true` + "\n"
		remove = `patches: Service: "kube-system/kube-dns": "$patch": "delete"` + "\n"
	)
	for _, test := range []struct{ name, fields string }{
		{"no patch", ""},
		{"a patch", patch},
		{"a patch and noSlice", patch + "noSlice: true\n"},
		{"a patch that deletes an object", remove},
	} {
		t.Run(test.name, func(t *testing.T) {
			want, err := renderFiles(t, dir, test.fields+"buildContext: tempDir: \"/build\"")
			if err != nil {
				t.Fatal(err)
			}
			got, err := renderFiles(t, dir, test.fields+callerCopies)
			if err != nil {
				t.Fatal(err)
			}
			if len(want) == 0 || !maps.EqualFunc(got, want, bytes.Equal) {
				t.Errorf("a caller that takes each intermediate file gets %q, want %q with the same content",
					slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want)))
			}
			for name := range want {
				want[name] = append(want[name], "# marked\n"...)
			}
			got, err = renderFiles(t, dir, test.fields+step)
			if err != nil {
				t.Fatal(err)
			}
			if !maps.EqualFunc(got, want, bytes.Equal) {
				t.Errorf("a caller with a step gets %q, want %q with a mark at the end",
					slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want)))
			}
		})
	}

	// A caller may give the intermediate files other names, and still owes each artifact.
	got, err := renderFiles(t, dir, patch+`
		artifactProducer: "Caller"
		artifacts:        _
		buildContext: tempDir: "/build"
		sliceArgs: ["--template={{.kind}}.yaml"]
		taskSet: spec: tasks: {for Path, A in artifacts {(A.task): inputs: [
			if Path == "coredns/v1_Service_kube-system_kube-dns.yaml" {"intermediate/coredns/Service.yaml"},
			"intermediate/coredns/Deployment.yaml",
		][0:1]}}
	`)
	if err != nil {
		t.Fatal(err)
	}
	if service := string(got["coredns/v1_Service_kube-system_kube-dns.yaml"]); !strings.Contains(service, "kind: Service\n") {
		t.Errorf("the service is %q", service)
	}
}

// TestReadmeCaller renders the two sites of "Add a step of your own" in README.md, with
// the script there. It needs bash and kubectl.
func TestReadmeCaller(t *testing.T) {
	readme, err := os.ReadFile("../README.md")
	if err != nil {
		t.Fatal(err)
	}
	_, section, _ := strings.Cut(string(readme), "\n### Add a step of your own\n")
	block := func(language string) string {
		t.Helper()
		_, rest, ok := strings.Cut(section, "\n```"+language+"\n")
		text, after, end := strings.Cut(rest, "\n```\n")
		if !ok || !end {
			t.Fatalf("README.md has no %s block in the section", language)
		}
		section = after
		return text + "\n"
	}
	direct, script, meta := block("cue"), block("bash"), block("cue")

	client := serveShape(t)
	putModule(t, client, "packages.holos.run/coredns", "v0.0.1", shaped(t, "coredns"))
	// The meta-package has the form of packages/foundation-shoal, with one component.
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "cue.mod"), 0o755); err != nil {
		t.Fatal(err)
	}
	const deps = `language: version: "v0.17.1"
deps: {
	"packages.holos.run/package@v0": v: "v0.0.1"
	"packages.holos.run/coredns@v0": v: "v0.0.1"
`
	writeFile(t, dir, "cue.mod/module.cue", `module: "packages.holos.run/foundation-shoal@v0"
`+deps+"}\n")
	writeFile(t, dir, "foundation-shoal.cue", `package foundation_shoal

import "packages.holos.run/coredns"

#Config: components: "coredns": coredns.#Component & {annotations: a: *"meta" | string}

#MetaPackage: {
	config: #Config
	config: components: [string]: "buildContext": buildContext
	buildContext: {...}
	taskSets: {for Name, C in config.components {(Name): C.taskSet}}
}
`)
	putModule(t, client, "packages.holos.run/foundation-shoal", "v0.0.1", dir)

	for _, test := range []struct{ name, site, taskSet string }{
		{"direct", direct, "components.coredns.taskSet"},
		{"through a meta-package", meta, "_foundation.taskSets.coredns"},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, "cue.mod"), 0o755); err != nil {
				t.Fatal(err)
			}
			writeFile(t, dir, "cue.mod/module.cue", `module: "example.com/site@v0"
`+deps+`	"packages.holos.run/foundation-shoal@v0": v: "v0.0.1"
}
`)
			writeFile(t, dir, "site.cue", test.site)
			writeFile(t, dir, "taskset.cue", "package holos\n\ntaskSet: "+test.taskSet+"\n")
			writeFile(t, dir, "label.sh", script)

			// holos first loads the site without its tags.
			if _, err := loadPackage(dir, nil); err != nil {
				t.Errorf("the site stops holos before it gives the buildContext: %v", err)
			}
			inst := load.Instances([]string{"."}, &load.Config{Dir: dir, Tags: []string{`holos_build_context={"tempDir":"/build"}`}})[0]
			if inst.Err != nil {
				t.Fatal(cueError(inst.Err))
			}
			site := cuecontext.New().BuildInstance(inst)
			files, err := runTasks(t, dir, site.LookupPath(cue.ParsePath("taskSet")))
			if err != nil {
				t.Fatal(err)
			}
			if len(files) != 6 {
				t.Errorf("the files are %q, want 6", slices.Sorted(maps.Keys(files)))
			}
			for name, b := range files {
				if !strings.Contains(string(b), "example.com/step: \"yes\"") {
					t.Errorf("%s has no label:\n%s", name, b)
				}
			}
		})
	}
}

// TestKubectlSlice uses the step alone, as a caller does.
func TestKubectlSlice(t *testing.T) {
	serveShape(t)
	dir := shaped(t, "coredns")
	writeFile(t, dir, "caller.cue", `package coredns

import "packages.holos.run/package:shape"

caller: (shape.#KubectlSlice & {input: "all.yaml", output: "files", buildContext: tempDir: "/build"}).task
defaultOutput: (shape.#KubectlSlice & {input: "all.yaml", buildContext: tempDir: "/build"}).task.output
`)
	pkg, err := loadPackage(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if output, err := pkg.LookupPath(cue.ParsePath("defaultOutput")).String(); err != nil || output != "sliced" {
		t.Errorf("the default output is %q, want sliced: %v", output, err)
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
	if got := get(t, objs["v1/Namespace"]["more"], "metadata.annotations.a"); got != "b" {
		t.Errorf("the annotation is %v, want b", got)
	}
}

// TestShapeConcrete exports the whole component of a package with a required parameter, as
// cue vet -c does. No field may stay without a value once the site has set it in config.
func TestShapeConcrete(t *testing.T) {
	serveShape(t)
	component, err := loadComponent(shaped(t, "cilium"), nil)
	if err != nil {
		t.Fatal(err)
	}
	site := component.Unify(component.Context().CompileString(`config: values: k8sServiceHost: "api.example.com"` + buildContext))
	if err := site.Validate(cue.Concrete(true)); err != nil {
		t.Errorf("a value is missing: %v", cueError(err))
	}
	site = component.Unify(component.Context().CompileString(strings.TrimPrefix(strings.TrimSpace(buildContext), ",")))
	wantError(t, site.Validate(cue.Concrete(true)), "k8sServiceHost")
}

// TestShapeSwitch converts the same chart without the shape and with it.
func TestShapeSwitch(t *testing.T) {
	serveShape(t)
	for _, test := range []struct{ name, spec string }{
		{"one component", ""},
		{"separate CRDs", "separateCRDs: true\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := demo(t, nil, "host", "port")
			edit(t, dir, "module:", test.spec+"module:")
			before := map[string]map[string][]byte{}
			for _, shape := range []string{"", "shape: v0.0.1\n"} {
				edit(t, dir, "module:", shape+"module:")
				mustRun(t, dir)
				if _, err := Check(t.Context(), dir, nil); err != nil {
					t.Errorf("check with %q: %v", shape, err)
				}
				if err := Render(dir, nil); err != nil {
					t.Errorf("render with %q: %v", shape, err)
				}
				for _, component := range componentDirs(t, dir) {
					files, err := renderFiles(t, component, `annotations: a: "b"`)
					if err != nil {
						t.Fatal(err)
					}
					if shape == "" {
						before[component] = withFullNames(t, files)
					} else if len(files) == 0 || !maps.EqualFunc(files, before[component], bytes.Equal) {
						t.Errorf("%s changes with the shape", component)
					}
				}
			}
			mod, err := os.ReadFile(filepath.Join(dir, "cue.mod/module.cue"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(mod), `"packages.holos.run/package@v0"`) {
				t.Errorf("the module file does not have the shared module:\n%s", mod)
			}
			writeFile(t, dir, "site.cue", "package demo_app\n\nsite: #Component & {slice: true}\n")
			_, err = loadPackage(dir, nil)
			wantError(t, err, "slice: field not allowed")
			if err := os.Remove(filepath.Join(dir, "site.cue")); err != nil {
				t.Fatal(err)
			}

			// The shared module is a dependency of this package alone, so it goes too.
			edit(t, dir, "shape: v0.0.1\n", "")
			_, err = Check(t.Context(), dir, nil)
			wantError(t, err, "component.gen.cue is not what holospkg convert writes")
			wantError(t, err, "cue.mod/module.cue is not what holospkg convert writes")
		})
	}
}

func TestShapeVersion(t *testing.T) {
	serveShape(t)
	for _, test := range []struct{ shape, want string }{
		{"0.0.1", "shape: "},
		{"v0", "shape: "},
		{"latest", "shape: "},
		{"v0.0.2", "packages.holos.run/package@v0.0.2"},
	} {
		dir := demo(t, nil)
		edit(t, dir, "module:", "shape: "+test.shape+"\nmodule:")
		_, err := Run(t.Context(), Options{ResolveImage: testDigest, Dir: dir})
		wantError(t, err, test.want)
	}
}

// TestShapeSiteFields sets the fields that are for a site alone, as a mistake in a package
// that a person writes.
func TestShapeSiteFields(t *testing.T) {
	serveShape(t)
	dir := shaped(t, "cluster-ca")
	for _, test := range []struct{ fields, want string }{
		{`noSlice: false, artifactProducer: *"Package" | "Caller", sliceArgs: [], constraints: {}`, ""},
		{`noSlice: true`, "noSlice is not false by default"},
		{`noSlice: bool | *true`, "noSlice is not false by default"},
		{`artifactProducer: "Caller"`, `artifactProducer is not "Package" by default`},
		{`sliceArgs: ["--sort-by-kind"]`, "sliceArgs is not empty by default"},
		{`sliceArgs: *["--sort-by-kind"] | [...string]`, "sliceArgs is not empty by default"},
		{`sliceArgs: [string]`, "sliceArgs is not empty by default"},
		{`constraints: "cert-manager.io/v1/Issuer": {}`, "constraints is not empty by default"},
		{`constraints: "v1/Service"?: [_]: spec: {...}`, "constraints is not empty by default"},
		{`constraints: [_]: [_]: metadata: labels: a: "b"`, "constraints is not empty by default"},
		{`constraints: [string]: [string]: kind?: string`, "constraints is not empty by default"},
		// The default is right, and a caller can't produce the artifacts.
		{`artifactProducer: "Package"`, `with artifactProducer: "Caller"`},
	} {
		writeFile(t, dir, "site.cue", "package cluster_ca\n\n#Component: {"+test.fields+"}\n")
		err := Render(dir, nil)
		if test.want == "" {
			if err != nil {
				t.Errorf("%s: %v", test.fields, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: got the error %v, want one with %q", test.fields, err, test.want)
		}
	}
}

// TestShapeMetaPackage has a component of a meta-package that no caller can use.
func TestShapeMetaPackage(t *testing.T) {
	serveShape(t)
	dir := shaped(t, "cluster-ca")
	for _, test := range []struct{ fields, want string }{
		{"", ""},
		{`artifactProducer: "Package"`, `"cluster-ca": with artifactProducer: "Caller"`},
		{`noSlice: true`, `"cluster-ca": noSlice is not false by default`},
	} {
		writeFile(t, dir, "meta.cue", `package cluster_ca

#MetaPackage: {
	config: components: "cluster-ca": #Component & {`+test.fields+`}
	taskSets: {for Name, C in config.components {(Name): C.taskSet}}
}
`)
		err := Render(dir, nil)
		if test.want == "" {
			if err != nil {
				t.Error(err)
			}
			continue
		}
		wantError(t, err, test.want)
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
