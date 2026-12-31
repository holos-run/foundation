package convert

import (
	"bytes"
	"fmt"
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
	"cuelang.org/go/cue/cuecontext"
	"cuelang.org/go/cue/load"
	"cuelang.org/go/mod/modfile"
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
	putModule(t, client, shapeModule, minShape, shapeDir)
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

// shaped copies a package that imports the shared module of the working tree, and no other
// package.
func shaped(t *testing.T, name string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../packages/"+name)); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "cue.mod/module.cue", `module: "packages.holos.run/`+name+`@v0"
language: version: "v0.17.1"
deps: "`+shapeModule+`@v0": v: "`+minShape+`"
`)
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

// TestShapeFiles has the files in each case, and what does not change them.
func TestShapeFiles(t *testing.T) {
	serveShape(t)
	for _, pkg := range []struct {
		name, patch, object, stays string
		removed, kept              string   // the file of the object that a patch removes, and that of the one that stays
		others                     []string // the other files
	}{
		{"coredns", `patches: "apps/v1/Deployment": "kube-system/coredns": spec: template: spec: hostNetwork: true`,
			`"v1/Service": "kube-system/kube-dns"`, `"apps/v1/Deployment": "kube-system/coredns"`,
			"v1_Service_kube-system_kube-dns.yaml", "apps_v1_Deployment_kube-system_coredns.yaml", []string{
				"rbac.authorization.k8s.io_v1_ClusterRoleBinding_coredns.yaml",
				"rbac.authorization.k8s.io_v1_ClusterRole_coredns.yaml",
				"v1_ConfigMap_kube-system_coredns.yaml",
				"v1_ServiceAccount_kube-system_coredns.yaml",
			}},
		{"cluster-ca", `patches: "cert-manager.io/v1/Certificate": "cert-manager/cluster-ca": spec: duration: "43800h"`,
			`"cert-manager.io/v1/Certificate": "cert-manager/cluster-ca"`, `"cert-manager.io/v1/ClusterIssuer": "cluster-ca"`,
			"cert-manager.io_v1_Certificate_cert-manager_cluster-ca.yaml", "cert-manager.io_v1_ClusterIssuer_cluster-ca.yaml",
			[]string{"cert-manager.io_v1_Issuer_cert-manager_cluster-ca-bootstrap.yaml"}},
	} {
		dir := shaped(t, pkg.name)
		all := append([]string{pkg.removed, pkg.kept}, pkg.others...)
		const local = `"config.kubernetes.io/local-config": `
		remove := `patches: ` + pkg.object + `: "$patch": "delete"`
		for _, test := range []struct {
			name, fields string
			want         []string
			same         string // fields that give the same content
		}{
			{"defaults", `{}`, all, ""},
			{"noSlice alone", `noSlice: true`, all, `{}`},
			{"sliceArgs alone", `sliceArgs: ["--template=x"]`, all, `{}`},
			{"local objects without a patch", `annotations: {` + local + `"true"}`, all, ""},
			{"a patch", pkg.patch + buildContext, all, ""},
			{"a patch and noSlice", pkg.patch + `, noSlice: true`, []string{"resources.yaml"}, ""},
			{"a patch that deletes an object", remove + buildContext, all[1:], ""},
			{"a patch that makes an object local", `patches: ` + pkg.object + `: metadata: annotations: {` + local + `"true"}` + buildContext, all[1:], remove + buildContext},
			{"an annotation that makes all objects but one local",
				pkg.patch + `, annotations: {` + local + `"true"}, constraints: ` + pkg.stays + `: metadata: annotations: {` + local + `"false"}` + buildContext, []string{pkg.kept}, ""},
			{"a patch that deletes an object and noSlice", remove + `, noSlice: true`, []string{"resources.yaml"}, ""},
		} {
			t.Run(pkg.name+" with "+test.name, func(t *testing.T) {
				got, err := renderFiles(t, dir, test.fields)
				if err != nil {
					t.Fatal(err)
				}
				var want []string
				for _, file := range test.want {
					want = append(want, pkg.name+"/"+file)
				}
				slices.Sort(want)
				if names := slices.Sorted(maps.Keys(got)); !slices.Equal(names, want) {
					t.Errorf("got the files %q, want %q", names, want)
				}
				if test.same == "" {
					return
				}
				same, err := renderFiles(t, dir, test.same)
				if err != nil {
					t.Fatal(err)
				}
				if !maps.EqualFunc(got, same, bytes.Equal) {
					t.Errorf("the content is not that with %s", test.same)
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
	const patch = `patches: "v1/Service": "kube-system/kube-dns": metadata: labels: a: "b"`
	for _, test := range []struct{ name, dir, fields, want string }{
		{"a misspelled parameter", coredns, `config: gone: "x"`, "gone: field not allowed"},
		{"a misspelled parameter with a patch", coredns, patch + buildContext + `, config: gone: "x"`, "gone: field not allowed"},
		{"a patch of no object", coredns, `patches: "v1/Service": gone: a: "b"` + buildContext, "patches: the package has no v1/Service gone"},
		{"a patch of no container", coredns, `patches: "apps/v1/Deployment": "kube-system/coredns": spec: template: spec: containers: [{name: "gone"}]` + buildContext,
			"patches: apps/v1/Deployment kube-system/coredns has no container gone"},
		{"a patch of no init container", coredns, `patches: "apps/v1/Deployment": "kube-system/coredns": spec: template: spec: initContainers: [{name: "gone"}]` + buildContext,
			"patches: apps/v1/Deployment kube-system/coredns has no container gone"},
		{"a constraint of no object", coredns, `constraints: "v1/Service": gone: a: "b"`, "constraints: the package has no v1/Service gone"},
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
		{"a patch with an RSA key", clusterCA, `patches: "cert-manager.io/v1/Certificate": "cert-manager/cluster-ca": spec: privateKey: algorithm: "RSA"` + buildContext, "conflicting values"},
		{"a patch with a small key", clusterCA, `patches: "cert-manager.io/v1/Certificate": "cert-manager/cluster-ca": spec: privateKey: size: 256` + buildContext, "conflicting values"},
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

	// This field is gone. No task shows it, but holos validates the whole site first.
	site := component.Unify(component.Context().CompileString(`annotationsFor: "v1/Service": "kube-system/kube-dns": a: "b"`))
	wantError(t, site.Validate(), "annotationsFor: field not allowed")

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
		{"a certificate without a key", `"cert-manager.io/v1/Certificate": more: {apiVersion: "cert-manager.io/v1", kind: "Certificate", metadata: name: "more", spec: secretName: "more"}`, "algorithm: field is required but not present"},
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
		patches: "v1/Service": "kube-system/kube-dns": metadata: labels: a: "b"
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
			patches: "v1/Service": "kube-system/kube-dns": metadata: labels: a: "b"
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

// markFiles is a script that adds a line to every file.
const markFiles = `set -eu
cd "$1"
find . -type f | while read -r f; do
	mkdir -p "$2/$(dirname "$f")"
	{ cat "$f"; echo "# marked"; } > "$2/$f"
done
`

// TestShapeCaller adds a step that changes every file, as a site does.
func TestShapeCaller(t *testing.T) {
	serveShape(t)
	dir := shaped(t, "coredns")
	writeFile(t, dir, "mark.sh", markFiles)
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
		patch  = `patches: "apps/v1/Deployment": "kube-system/coredns": spec: template: spec: hostNetwork: true` + "\n"
		remove = `patches: "v1/Service": "kube-system/kube-dns": "$patch": "delete"` + "\n"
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

// serveMetaPackage puts foundation-shoal and every package that it pulls in, all of the
// working tree, in a registry, and makes CUE use it. It returns the module file of a site
// that uses them.
func serveMetaPackage(t *testing.T) string {
	t.Helper()
	client := serveShape(t)
	const name = "packages.holos.run/foundation-shoal"
	b, err := os.ReadFile("../packages/foundation-shoal/cue.mod/module.cue")
	if err != nil {
		t.Fatal(err)
	}
	file, err := modfile.Parse(b, "module.cue")
	if err != nil {
		t.Fatal(err)
	}
	versions := map[string]string{name + "@v0": "v0.99.0"} // Any version that no package asks for.
	for path, dep := range file.Deps {
		versions[path] = dep.Version
	}
	site := "module: \"example.com/site@v0\"\nlanguage: version: \"v0.17.1\"\n"
	for path, version := range versions {
		base := strings.TrimSuffix(path, "@v0")
		putModule(t, client, base, version, "../packages/"+strings.TrimPrefix(base, "packages.holos.run/"))
		site += fmt.Sprintf("deps: %q: v: %q\n", path, version)
	}
	return site
}

// TestMetaPackageSite sets fields of the components through foundation-shoal, as a site does.
func TestMetaPackageSite(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "cue.mod"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "cue.mod/module.cue", serveMetaPackage(t))
	writeFile(t, dir, "site.cue", `package holos

import "packages.holos.run/foundation-shoal:foundation_shoal"

#Site: foundation_shoal.#MetaPackage & {
	buildContext: tempDir: "/build"
	config: components: cilium: config: values: k8sServiceHost: "api.example.com"
	config: components: "cilium-resources": config: {
		loadBalancerIPPools: two: blocks: [{cidr: "192.0.2.32/28"}]
		l2AnnouncementPolicies: two: {}
	}
}
`)
	pkg, err := loadPackage(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	// render returns the files of each component.
	render := func(fields string) map[string]map[string][]byte {
		t.Helper()
		site := pkg.LookupPath(cue.ParsePath("#Site")).Unify(pkg.Context().CompileString(fields))
		taskSets, err := site.LookupPath(cue.ParsePath("taskSets")).Fields()
		if err != nil {
			t.Fatal(cueError(err))
		}
		all := map[string]map[string][]byte{}
		for taskSets.Next() {
			name := taskSets.Selector().Unquoted()
			if all[name], err = runTasks(t, dir, taskSets.Value()); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}
		if len(all) != 11 {
			t.Fatalf("the components are %q, want 11", slices.Sorted(maps.Keys(all)))
		}
		return all
	}
	objectsOf := func(files map[string][]byte) objects {
		t.Helper()
		objs := objects{}
		for path, b := range files {
			o, err := parseObject(b)
			if err != nil {
				t.Fatal(err)
			}
			if name, err := fileName(o); err != nil || filepath.Base(path) != name {
				t.Errorf("the file %s has the object of %s: %v", path, name, err)
			}
			if err := objs.add(o); err != nil {
				t.Fatal(err)
			}
		}
		return objs
	}
	defaults := render(`{}`)
	for name, wave := range map[string]string{
		"cilium_apps/v1/Deployment_kube-system/hubble-relay":                                    "-10",
		"cilium_cert-manager.io/v1/Certificate_kube-system/hubble-server-certs":                 "-10",
		"cilium_cert-manager.io/v1/Certificate_kube-system/hubble-relay-client-certs":           "-10",
		"cilium_apps/v1/DaemonSet_kube-system/cilium":                                           "-30",
		"cilium-resources_cilium.io/v2/CiliumLoadBalancerIPPool_two":                            "-20",
		"cilium-resources_cilium.io/v2alpha1/CiliumL2AnnouncementPolicy_two":                    "-20",
		"cilium-resources_cilium.io/v2/CiliumClusterwideNetworkPolicy_allow-ambient-hostprobes": "-20",
	} {
		key := strings.Split(name, "_")
		if got := get(t, objectsOf(defaults[key[0]])[key[1]][key[2]], `metadata.annotations."argocd.argoproj.io/sync-wave"`); got != wave {
			t.Errorf("%s has the sync wave %v, want %s", name, got, wave)
		}
	}

	const patch = `config: components: "cilium-resources": patches: "cilium.io/v2/CiliumLoadBalancerIPPool": two: spec: disabled: true` + "\n"
	// The caller of one component writes a mark in each of its files.
	const caller = `config: components: "cilium-resources": {
		artifactProducer: "Caller"
		artifacts:        _
		taskSet: spec: tasks: {
			"caller-mark": {
				kind: "Command"
				inputs: ["intermediate/cilium-resources"]
				output: "marked"
				command: args: ["bash", "mark.sh", "/build/intermediate", "/build/marked"]
			}
			for Path, A in artifacts {(A.task): inputs: ["marked/\(Path)"]}
		}
	}
`
	writeFile(t, dir, "mark.sh", markFiles)
	for _, test := range []struct{ name, fields, same string }{
		{"a caller of one component", caller, `{}`},
		{"a caller and a patch of one component", caller + patch, patch},
	} {
		got, want := render(test.fields), render(test.same)
		for component, files := range want {
			if component == "cilium-resources" {
				for path := range files {
					files[path] = append(files[path], "# marked\n"...)
				}
			}
			if len(files) == 0 || !maps.EqualFunc(got[component], files, bytes.Equal) {
				t.Errorf("%s: %s has the files %q, want %q with the content", test.name, component,
					slices.Sorted(maps.Keys(got[component])), slices.Sorted(maps.Keys(files)))
			}
		}
	}
	if d := diff(objectsOf(defaults["cilium-resources"]), objectsOf(render(patch)["cilium-resources"]), nil); !slices.Equal(d, []string{"cilium.io/v2/CiliumLoadBalancerIPPool two.spec.disabled"}) {
		t.Errorf("the patch changes %q", d)
	}

	// Every component takes the fields of the shared module, so a site can set them for all.
	labeled := render(`config: components: [string]: {
		constraints: [_]: [_]: metadata: labels: "example.com/a": "b"
		noSlice: true
	}`)
	for component, files := range labeled {
		objs := objectsOf(files)
		if len(files) != len(defaults[component]) || len(ids(objs, metadataHas("labels", "example.com/a"))) != objs.len() {
			t.Errorf("the constraints for all components do not reach each object of %s", component)
		}
	}
}

// TestPolicy sets the policy of a site on the final TaskSet of each component, as "Policy" in
// README.md says.
func TestPolicy(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "cue.mod"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "cue.mod/module.cue", serveMetaPackage(t))
	writeFile(t, dir, "site.cue", `package holos

import (
	"packages.holos.run/cert-manager/crds"
	"packages.holos.run/foundation-shoal:foundation_shoal"
)

_foundation: foundation_shoal.#MetaPackage & {
	config: components: cilium: config: values: k8sServiceHost: "api.example.com"
}

_components: _foundation.taskSets
_components: bare: crds.#Component.taskSet

_policy: object: ["v1/Service"]: [_]: metadata: labels: "example.com/a": "b"

components: {
	for Name, _ in _components {
		(Name): {
			without: _components[Name]
			with:    _components[Name]
			with: spec: policy: _policy
		}
	}
}
`)
	site, err := loadPackage(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	components, err := site.LookupPath(cue.ParsePath("components")).Fields()
	if err != nil {
		t.Fatal(cueError(err))
	}
	n := 0
	for ; components.Next(); n++ {
		name, c := components.Selector().Unquoted(), components.Value()
		if c.LookupPath(cue.ParsePath("without.spec.policy")).Exists() {
			t.Errorf("%s has a policy that the site does not set", name)
		}
		policy := c.LookupPath(cue.ParsePath("with.spec.policy"))
		if err := policy.LookupPath(cue.ParsePath("object")).Err(); err != nil {
			t.Errorf("%s does not take the policy: %v", name, cueError(err))
		}
		// holos evaluates the component a second time for such a policy.
		if policy.IsClosedRecursively() {
			t.Errorf("%s: a definition closes the policy", name)
		}
		tasks := cue.ParsePath("spec.tasks")
		with, err := c.LookupPath(cue.ParsePath("with")).LookupPath(tasks).MarshalJSON()
		if err != nil {
			t.Fatal(cueError(err))
		}
		without, err := c.LookupPath(cue.ParsePath("without")).LookupPath(tasks).MarshalJSON()
		if err != nil {
			t.Fatal(cueError(err))
		}
		if !bytes.Equal(with, without) {
			t.Errorf("the policy changes the tasks of %s", name)
		}
	}
	if n != 12 {
		t.Errorf("the site has %d components, want 12", n)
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

	deps := serveMetaPackage(t)
	for _, test := range []struct{ name, site, taskSet string }{
		{"direct", direct, "components.coredns.taskSet"},
		{"through a meta-package", meta, "_foundation.taskSets.coredns"},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Mkdir(filepath.Join(dir, "cue.mod"), 0o755); err != nil {
				t.Fatal(err)
			}
			writeFile(t, dir, "cue.mod/module.cue", deps)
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

// TestShapeVersion has the field shape of package.yaml, which every package needs.
func TestShapeVersion(t *testing.T) {
	for _, test := range []struct{ shape, want string }{
		{"", "shape: it needs the version of packages.holos.run/package"},
		{"shape: 0.2.0\n", "shape: "},
		{"shape: v0\n", "shape: "},
		{"shape: latest\n", "shape: "},
		{"shape: v0.1.0\n", "shape: v0.1.0 is too old: the converter needs v0.2.0 or later"},
		{"shape: v0.2.99\n", "packages.holos.run/package@v0.2.99"}, // no such release
	} {
		dir := demo(t, nil)
		edit(t, dir, "shape: "+minShape+"\n", test.shape)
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
		{`taskSet: spec: policy: object: ["v1/Service"]: [_]: metadata: labels: a: "b"`, "taskSet.spec.policy is set"},
		{`taskSet: spec: policy: {}`, "taskSet.spec.policy is set"},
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
		{`taskSet: spec: policy: {}`, `"cluster-ca": taskSet.spec.policy is set`},
		{`constraints: "cert-manager.io/v1/ClusterIssuer": "cluster-ca": {metadata: {annotations: {a: string | *"b", ...}, ...}, ...}`, ""},
		{`constraints: [_]: [_]: {metadata: {annotations: {a: *"b" | string, ...}, ...}, ...}`, ""},
		{`constraints: "cert-manager.io/v1/ClusterIssuer": "cluster-ca": {metadata: {annotations: a: string | *"b", ...}, ...}`, `.metadata.annotations is closed, so a site cannot add a constraint`},
		{`constraints: "cert-manager.io/v1/ClusterIssuer": "cluster-ca": {metadata: {annotations: {a: "b", ...}, ...}, ...}`, `"cluster-ca": constraints."cert-manager.io/v1/ClusterIssuer"."cluster-ca".metadata.annotations.a is "b", and a meta-package sets only a default`},
		{`constraints: [_]: [_]: {metadata: {annotations: {a: *"b" | "c", ...}, ...}, ...}`, `and a meta-package sets only a default`},
		{`constraints: [_]: [_]: {metadata: {annotations: {a: *"-1" | =~"^-", ...}, ...}, ...}`, `and a meta-package sets only a default`},
		{`constraints: [_]: [_]: {kind: string, ...}`, `kind is string, and a meta-package sets only a default`},
		{`constraints: [_]: [_]: {metadata: {name!: string | *"b", ...}, ...}`, `metadata.name is required, and a meta-package sets only a default`},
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
	for _, dir := range []string{shapeDir, nextShapeDir} {
		if err := Render(dir, nil); err != nil {
			t.Error(err)
		}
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
