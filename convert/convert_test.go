package convert

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"
	"github.com/patrickdappollonio/kubectl-slice/slice"
	"go.yaml.in/yaml/v3"
	"sigs.k8s.io/kustomize/api/krusty"
	"sigs.k8s.io/kustomize/kyaml/filesys"
)

const demoLicense = "The license of the demo.\n"

// demo makes a package of the chart testdata/demo, with an upstream server
// that has it and the shared module of the working tree. The arguments are the values and the parameters.
func demo(t *testing.T, values map[string]any, params ...string) string {
	t.Helper()
	serveShape(t)
	chart := archive(t, "testdata/demo")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/demo-1.0.0.tgz":
			w.Write(chart)
		case "/1.0.0/LICENSE":
			w.Write([]byte(demoLicense))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	parameters := map[string]any{}
	for _, p := range params {
		parameters[p] = map[string]any{}
	}
	b, err := yaml.Marshal(map[string]any{
		"module": "packages.holos.run/demo-app@v0",
		"shape":  minShape,
		"upstream": map[string]any{
			"url":     srv.URL + "/demo-{version}.tgz",
			"version": "1.0.0",
			"sha256":  fmt.Sprintf("%x", sha256.Sum256(chart)),
			"license": map[string]any{
				"url":    srv.URL + "/{version}/LICENSE",
				"sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(demoLicense))),
			},
		},
		"helm": map[string]any{
			"release": "demo", "namespace": "demo", "kubeVersion": "v1.33.0",
			"values": values, "parameters": parameters,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, specFile), b, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func archive(t *testing.T, dir string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		name, err := filepath.Rel(filepath.Dir(dir), path)
		if err != nil {
			return err
		}
		if err := tw.WriteHeader(&tar.Header{Name: filepath.ToSlash(name), Mode: 0o644, Size: int64(len(b))}); err != nil {
			return err
		}
		_, err = tw.Write(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// testDigest stands in for the registry of an image.
func testDigest(_ context.Context, image string) (string, error) {
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(image))), nil
}

// pinned returns the reference that a package has for an image.
func pinned(image string) string {
	digest, _ := testDigest(context.Background(), image)
	return image + "@" + digest
}

func mustRun(t *testing.T, dir string) Result {
	t.Helper()
	r, err := Run(context.Background(), Options{ResolveImage: testDigest, Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// renderPackage renders the package in dir as holos does, with fields of
// #Component written in CUE.
func renderPackage(t *testing.T, dir, fields string) (objects, error) {
	t.Helper()
	files, err := renderFiles(t, dir, fields)
	if err != nil {
		return nil, err
	}
	objs := objects{}
	for name, b := range files {
		found, err := parseObjects(b)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for kind, name := range found.all() {
			if err := objs.add(found[kind][name]); err != nil {
				t.Fatal(err)
			}
		}
	}
	return objs, nil
}

// renderFiles runs the tasks of the package in dir as holos does, and returns the
// artifacts by path.
func renderFiles(t *testing.T, dir, fields string) (map[string][]byte, error) {
	t.Helper()
	component, err := loadComponent(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	return runTasks(t, dir, component.Unify(component.Context().CompileString(fields)).LookupPath(cue.ParsePath("taskSet")))
}

// runTasks does what holos does with a TaskSet in the site root, where the tempDir of
// the buildContext is /build. It runs kubectl-slice as a library, and any other command
// for real. A command can take only what the package made, and not what another made.
func runTasks(t *testing.T, root string, taskSet cue.Value) (map[string][]byte, error) {
	t.Helper()
	b, err := taskSet.LookupPath(cue.ParsePath("spec")).MarshalJSON()
	if err != nil {
		return nil, cueError(err)
	}
	var spec struct {
		Tasks map[string]struct {
			Kind      string
			Inputs    []string
			Output    string
			Resources json.RawMessage
			Kustomize struct{ Kustomization json.RawMessage }
			Command   struct{ Args []string }
			Artifact  struct{ Path string }
		}
	}
	if err := json.Unmarshal(b, &spec); err != nil {
		t.Fatal(err)
	}

	store := filesys.MakeFsInMemory()
	write := func(name string, b []byte) {
		t.Helper()
		if err := store.WriteFile(name, b); err != nil {
			t.Fatal(err)
		}
	}
	for _, task := range spec.Tasks {
		if task.Kind != "Resources" {
			continue
		}
		objs, err := decodeObjects(task.Resources)
		if err != nil {
			t.Fatal(err)
		}
		for kind, name := range objs.all() {
			o, err := json.Marshal(objs[kind][name])
			if err != nil {
				t.Fatal(err)
			}
			write(task.Output, o)
		}
	}
	if task, ok := spec.Tasks["customize"]; ok {
		if task.Kind != "Kustomize" {
			return nil, fmt.Errorf("the task customize has the kind %q", task.Kind)
		}
		inputs := filesys.MakeFsInMemory() // Kustomize sees only the inputs.
		for _, input := range task.Inputs {
			b, err := store.ReadFile(input)
			if err != nil {
				return nil, fmt.Errorf("the task customize: missing input %s: %w", input, err)
			}
			if err := inputs.WriteFile(input, b); err != nil {
				t.Fatal(err)
			}
		}
		if err := inputs.WriteFile("kustomization.yaml", task.Kustomize.Kustomization); err != nil {
			t.Fatal(err)
		}
		m, err := krusty.MakeKustomizer(krusty.MakeDefaultOptions()).Run(inputs, ".")
		if err != nil {
			return nil, err
		}
		out, err := m.AsYaml()
		if err != nil {
			t.Fatal(err)
		}
		write(task.Output, out)
	}
	if task, ok := spec.Tasks["slice"]; ok {
		tmp := t.TempDir()
		opts := slice.Options{
			InputFile: filepath.Join(tmp, "in.yaml"), OutputDirectory: filepath.Join(tmp, "out"),
			GoTemplate: slice.DefaultTemplateName, Quiet: true,
		}
		if task.Kind != "Command" || len(task.Inputs) != 1 {
			return nil, fmt.Errorf("the task slice has the kind %q and the inputs %q", task.Kind, task.Inputs)
		}
		// TestShapeSliceArgs has the exact command. This one takes the flags that it knows, since
		// a release can have another command than the working tree.
		ends := []string{"-f", "/build/" + task.Inputs[0], "-o", "/build/" + task.Output}
		args, ok := task.Command.Args, len(task.Command.Args) >= 6
		if ok = ok && slices.Equal(args[:2], []string{"holos", "kubectl-slice"}) && slices.Equal(args[len(args)-4:], ends); ok {
			for _, arg := range args[2 : len(args)-4] {
				if kind, found := strings.CutPrefix(arg, "--exclude-kind="); found {
					opts.ExcludedKinds = append(opts.ExcludedKinds, kind)
				} else if text, found := strings.CutPrefix(arg, "--template="); found {
					opts.GoTemplate = text
				} else if arg != "--quiet" {
					ok = false
				}
			}
		}
		if !ok {
			return nil, fmt.Errorf("the test does not know the command %q", args)
		}
		in, err := store.ReadFile(task.Inputs[0])
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tmp, "in.yaml"), in, 0o644); err != nil {
			t.Fatal(err)
		}
		s, err := slice.New(opts)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Execute(); err != nil {
			t.Fatal(err)
		}
		entries, err := os.ReadDir(filepath.Join(tmp, "out"))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			b, err := os.ReadFile(filepath.Join(tmp, "out", e.Name()))
			if err != nil {
				t.Fatal(err)
			}
			write(task.Output+"/"+e.Name(), b)
		}
	}

	for name, task := range spec.Tasks {
		if task.Kind != "Command" || name == "slice" {
			continue
		}
		tmp := t.TempDir()
		for _, input := range task.Inputs {
			err := store.Walk(input, func(path string, info fs.FileInfo, err error) error {
				if err != nil || info.IsDir() {
					return err
				}
				b, err := store.ReadFile(path)
				if err != nil {
					return err
				}
				if err := os.MkdirAll(filepath.Dir(filepath.Join(tmp, path)), 0o755); err != nil {
					return err
				}
				return os.WriteFile(filepath.Join(tmp, path), b, 0o644)
			})
			if err != nil {
				return nil, fmt.Errorf("the task %s: missing input %s: %w", name, input, err)
			}
		}
		var args []string
		for _, arg := range task.Command.Args {
			args = append(args, strings.Replace(arg, "/build", tmp, 1))
		}
		cmd := exec.CommandContext(t.Context(), args[0], args[1:]...)
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			return nil, fmt.Errorf("the task %s: %w: %s", name, err, out)
		}
		err := filepath.WalkDir(filepath.Join(tmp, task.Output), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			name, err := filepath.Rel(tmp, path)
			write(name, b)
			return err
		})
		if err != nil {
			return nil, fmt.Errorf("the task %s: %w", name, err)
		}
	}

	files := map[string][]byte{}
	for name, task := range spec.Tasks {
		if task.Kind != "Artifact" {
			continue
		}
		if len(task.Inputs) != 1 {
			t.Fatalf("the task %s has the inputs %q", name, task.Inputs)
		}
		if !store.Exists(task.Inputs[0]) {
			return nil, fmt.Errorf("missing input %s", task.Inputs[0])
		}
		err := store.Walk(task.Inputs[0], func(path string, info fs.FileInfo, err error) error {
			if err != nil || info.IsDir() {
				return err
			}
			b, err := store.ReadFile(path)
			files[task.Artifact.Path+strings.TrimPrefix(path, "/"+task.Inputs[0])] = b
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return files, nil
}

func wantError(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil {
		t.Fatalf("no error, want one with %q", want)
	}
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("got error %q, want one with %q", err, want)
	}
}

func get(t *testing.T, o map[string]any, path string) any {
	t.Helper()
	v := cuecontext.New().Encode(o).LookupPath(cue.ParsePath(path))
	if !v.Exists() {
		return nil
	}
	var out any
	if err := v.Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRun(t *testing.T) {
	dir := demo(t, nil, "host", "port")
	r := mustRun(t, dir)
	if r.Name != "demo-app" || r.Objects != 5 {
		t.Errorf("got %d objects in %s, want 5 in demo-app", r.Objects, r.Name)
	}
	if len(r.Hooks) != 1 || r.Hooks[0] != "batch/v1/Job demo-hook" {
		t.Errorf("got hooks %v, want Job demo-hook", r.Hooks)
	}
	if _, err := os.Stat(filepath.Join(dir, "crds/demos.example.com.yaml")); err != nil {
		t.Errorf("the CRD is not a file: %v", err)
	}
	if _, err := Check(context.Background(), dir, nil); err != nil {
		t.Errorf("check after convert: %v", err)
	}

	// Two packages above this one can set a default and a value.
	objs, err := renderPackage(t, dir, `config: {
		values: {host: *"a.example.com" | string, port: 9090}
		values: host: "b.example.com"
		workloads: "apps/v1/Deployment": "demo/demo": {
			replicas: *3 | int
			nodeSelector: disk: "ssd"
			containers: {
				demo: {image: "mirror.example.com/demo:1", requests: {cpu: null, memory: "1Gi"}, limits: cpu: 2}
				sidecar: requests: cpu: "10m"
			}
		}
	}`)
	if err != nil {
		t.Fatal(err)
	}
	d := objs["apps/v1/Deployment"]["demo/demo"]
	for path, want := range map[string]any{
		"spec.replicas":                                       3,
		"spec.template.spec.nodeSelector.disk":                "ssd",
		"spec.template.spec.containers[0].image":              "mirror.example.com/demo:1",
		"spec.template.spec.containers[0].args[0]":            "--url=http://b.example.com:9090/",
		"spec.template.spec.containers[0].resources.requests": map[string]any{"memory": "1Gi"},
		"spec.template.spec.containers[0].resources.limits":   map[string]any{"cpu": 2},
		"spec.template.spec.containers[1].image":              pinned("example.com/sidecar:1.0.0"),
		"spec.template.spec.containers[1].resources":          map[string]any{"requests": map[string]any{"cpu": "10m"}},
	} {
		if got := get(t, d, path); fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("%s is %v, want %v", path, got, want)
		}
	}
	if got := get(t, objs["v1/ConfigMap"]["demo/demo"], "data.config"); got != "listen 9090\nquote \"this\" \\(and this)\n" {
		t.Errorf("the ConfigMap has %q", got)
	}
	if got := get(t, objs["v1/Service"]["demo/demo"], "spec.ports[0].port"); fmt.Sprint(got) != "9090" {
		t.Errorf("the port is %v, want 9090", got)
	}

	for _, bad := range []string{
		`config: values: prot: 1`,
		`config: values: port: "9090"`,
		`config: workloads: "apps/v1/Deployment": "demo/demo": containers: dmeo: image: "x"`,
	} {
		if _, err := renderPackage(t, dir, bad); err == nil {
			t.Errorf("%s: no error", bad)
		}
	}
}

// TestWorkloads selects workloads by their two keys, with a chart and objects that share
// names and kinds.
func TestWorkloads(t *testing.T) {
	const pod = "spec: {template: {spec: {containers: [{name: x, image: 'example.com/x:1'}]}}}"
	dir := demo(t, nil)
	edit(t, dir, "module:", `extra:
  - {apiVersion: apps/v1, kind: Deployment, metadata: {name: demo, namespace: other}, `+strings.Replace(pod, "{", "{replicas: 1, ", 1)+`}
  - {apiVersion: batch/v1, kind: Job, metadata: {name: run, namespace: other}, `+pod+`}
  - {apiVersion: batch.example.com/v1, kind: Job, metadata: {name: run, namespace: other}, spec: {tasks: 2}}
module:`)
	mustRun(t, dir)
	for _, test := range []struct{ fields, want string }{
		{`{}`, "demo/demo 1, other/demo 1"},
		{`config: workloads: "apps/v1/Deployment": "other/demo": replicas: 2`, "demo/demo 1, other/demo 2"},
		{`config: workloads: [=~"/Deployment$"]: [_]: replicas: 3`, "demo/demo 3, other/demo 3"},
		{`config: workloads: "apps/v1/Deployment": [=~"^demo/"]: replicas: 4`, "demo/demo 4, other/demo 1"},
		{`config: workloads: [=~"/StatefulSet$"]: [_]: replicas: 5`, "demo/demo 1, other/demo 1"},
		// constraints takes the same keys and checks what workloads sets.
		{`config: workloads: "apps/v1/Deployment": "demo/demo": replicas: 2
		constraints: "apps/v1/Deployment": "demo/demo": {spec: {replicas: >=2, ...}, ...}`, "demo/demo 2, other/demo 1"},
	} {
		objs, err := renderPackage(t, dir, test.fields)
		if err != nil {
			t.Errorf("%s: %v", test.fields, err)
			continue
		}
		var got []string
		for _, name := range []string{"demo/demo", "other/demo"} {
			got = append(got, fmt.Sprint(name, " ", get(t, objs["apps/v1/Deployment"][name], "spec.replicas")))
		}
		if s := strings.Join(got, ", "); s != test.want {
			t.Errorf("%s: got the replicas %s, want %s", test.fields, s, test.want)
		}
	}
	objs, err := renderPackage(t, dir, `config: workloads: "batch/v1/Job": "other/run": containers: x: limits: memory: "1Gi"`)
	if err != nil {
		t.Fatal(err)
	}
	if got := get(t, objs["batch/v1/Job"]["other/run"], "spec.template.spec.containers[0].resources.limits.memory"); got != "1Gi" {
		t.Errorf("the Job has the memory limit %v, want 1Gi", got)
	}
	for _, test := range []struct{ fields, want string }{
		{`config: workloads: "Deployment/demo": replicas: 2`, `workloads."Deployment/demo": field not allowed`},
		{`config: workloads: Deployment: "demo/demo": replicas: 2`, "workloads.Deployment: field not allowed"},
		{`config: workloads: "apps/v1/Deployment": "demo/dmeo": replicas: 2`, `"demo/dmeo": field not allowed`},
		// The Job of another group is no workload.
		{`config: workloads: "batch.example.com/v1/Job": "other/run": {}`, `"batch.example.com/v1/Job": field not allowed`},
		{`constraints: "apps/v1/Deployment": "demo/demo": {spec: {replicas: >=2, ...}, ...}`, "out of bound >=2"},
	} {
		_, err := renderPackage(t, dir, test.fields)
		wantError(t, err, test.want)
	}
}

func TestManagedBy(t *testing.T) {
	dir := demo(t, nil)
	mustRun(t, dir)
	objs, err := renderPackage(t, dir, `{}`)
	if err != nil {
		t.Fatal(err)
	}
	const key = `labels."` + managedBy + `"`
	d := objs["apps/v1/Deployment"]["demo/demo"]
	crd := objs["apiextensions.k8s.io/v1/CustomResourceDefinition"]["demos.example.com"]
	for _, got := range []any{get(t, d, "metadata."+key), get(t, d, "spec.template.metadata."+key), get(t, crd, "metadata."+key)} {
		if got != "Holos" {
			t.Errorf("an object is managed by %v, want Holos", got)
		}
	}
	if got := get(t, d, "spec.template.metadata.labels.heritage"); got != "Helm" {
		t.Errorf("the label heritage is %v, want Helm", got)
	}
	_, err = Run(t.Context(), Options{ResolveImage: testDigest, Dir: demo(t, map[string]any{"selectHelm": true})})
	wantError(t, err, "apps/v1/Deployment demo/demo.spec.selector.matchLabels has the label "+managedBy)

	for _, test := range []struct{ spec, want, err string }{
		{`{labels: {app.kubernetes.io/managed-by: Helm}}`, `{labels: {app.kubernetes.io/managed-by: Holos}}`, ""},
		{`{labels: {app.kubernetes.io/managed-by: Kustomize, helm.sh/chart: x}}`, `{labels: {app.kubernetes.io/managed-by: Kustomize, helm.sh/chart: x}}`, ""},
		{`{selector: {matchExpressions: [{key: app, operator: In, values: [Helm]}]}}`, `{selector: {matchExpressions: [{key: app, operator: In, values: [Helm]}]}}`, ""},
		{`{selector: {app.kubernetes.io/managed-by: Helm}}`, "", "v1/X x.spec.selector has"},
		{`{selector: {matchExpressions: [{key: app.kubernetes.io/managed-by, operator: In, values: [Helm]}]}}`, "", "v1/X x.spec.selector.matchExpressions[0] has"},
		{`{workloadSelector: {labels: {app.kubernetes.io/managed-by: Helm}}}`, "", "v1/X x.spec.workloadSelector.labels has"},
	} {
		parse := func(spec string) objects {
			objs, err := parseObjects([]byte("{apiVersion: v1, kind: X, metadata: {name: x}, spec: " + spec + "}"))
			if err != nil {
				t.Fatal(err)
			}
			return objs
		}
		got := parse(test.spec)
		if err := got.setManagedBy(); test.err != "" {
			wantError(t, err, test.err)
		} else if d := diff(parse(test.want), got, nil); err != nil || len(d) > 0 {
			t.Errorf("%s: got the error %v and the differences %v", test.spec, err, d)
		}
	}
}

func TestRunDigest(t *testing.T) {
	dir := demo(t, nil)
	mustRun(t, dir)
	before, err := os.ReadFile(filepath.Join(dir, specFile))
	if err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(archive(t, "testdata/demo")))

	_, err = Run(context.Background(), Options{ResolveImage: testDigest, Dir: dir, SHA256: strings.Repeat("0", 64)})
	wantError(t, err, "has SHA-256 "+digest)

	// Another version needs its own digest, and the error names the right one.
	spec := strings.Replace(string(before), "version: 1.0.0", "version: 0.9.0", 1)
	if err := os.WriteFile(filepath.Join(dir, specFile), []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = Run(context.Background(), Options{ResolveImage: testDigest, Dir: dir, Version: "1.0.0"})
	wantError(t, err, "its SHA-256 is "+digest)

	if _, err = Run(context.Background(), Options{ResolveImage: testDigest, Dir: dir, Version: "1.0.0", SHA256: digest}); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(filepath.Join(dir, specFile))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("package.yaml is now:\n%s\nwant:\n%s", after, before)
	}
}

func TestLicense(t *testing.T) {
	dir := demo(t, nil)
	mustRun(t, dir)
	for name, want := range map[string]string{
		"LICENSE": "Apache License", "NOTICE": "demo-1.0.0.tgz", "upstream/LICENSE": demoLicense,
	} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), want) {
			t.Errorf("%s has no %q", name, want)
		}
	}

	if err := os.Remove(filepath.Join(dir, "upstream/LICENSE")); err != nil {
		t.Fatal(err)
	}
	_, err := Check(context.Background(), dir, nil)
	wantError(t, err, "upstream/LICENSE is not what holospkg convert writes")

	name := filepath.Join(dir, specFile)
	spec, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(demoLicense)))
	for _, test := range []struct{ from, to, want string }{
		{digest, strings.Repeat("0", 64), "upstream's license"}, // as when upstream changed it
		{"license:", "notice:", "upstream needs a license"},
	} {
		if err := os.WriteFile(name, []byte(strings.Replace(string(spec), test.from, test.to, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := Run(context.Background(), Options{ResolveImage: testDigest, Dir: dir})
		wantError(t, err, test.want)
	}
}

func TestPin(t *testing.T) {
	in := "upstream:\n  # A comment.\n  url: x\n\n  version: 1.0.0\n  sha256: aa\nhelm:\n  values: {version: 1.0.0}\n"
	want := "upstream:\n  # A comment.\n  url: x\n\n  version: \"1.30\"\n  sha256: bb\nhelm:\n  values: {version: 1.0.0}\n"
	for in, want := range map[string]string{
		in: want,
		"upstream:\n  version: 1.0.0 # why\n  sha256:\n": "upstream:\n  version: \"1.30\" # why\n  sha256: bb\n",
		"upstream:\n  version: 1.0.0\n  url: x\n":        "upstream:\n  version: \"1.30\"\n  sha256: bb\n  url: x\n",
	} {
		got, err := pin([]byte(in), "1.30", "bb")
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Errorf("got:\n%s\nwant:\n%s", got, want)
		}
	}
	_, err := pin([]byte("upstream: {version: 1.0.0, sha256: aa}\n"), "1.30", "bb")
	wantError(t, err, "upstream is on one line")
}

func TestCheckRefusesHandEdits(t *testing.T) {
	dir := demo(t, nil)
	mustRun(t, dir)
	for _, name := range []string{"resources.gen.cue", "component.gen.cue", "cue.mod/module.cue", "crds/demos.example.com.yaml"} {
		path := filepath.Join(dir, name)
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err = Check(context.Background(), dir, nil)
		wantError(t, err, name+" is not what holospkg convert writes")
		if err := os.WriteFile(path, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.WriteFile(filepath.Join(dir, "extra.cue"), []byte("package demo_app\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Check(context.Background(), dir, nil)
	wantError(t, err, "extra.cue is not a file of the package")
}

func TestRefusesSecrets(t *testing.T) {
	_, err := Run(context.Background(), Options{ResolveImage: testDigest, Dir: demo(t, map[string]any{"makeKey": true})})
	wantError(t, err, "v1/ConfigMap key.data.key is not the same in two renders")

	_, err = Run(context.Background(), Options{ResolveImage: testDigest, Dir: demo(t, map[string]any{"makeSecret": true})})
	wantError(t, err, "v1/Secret demo has content")
}

func TestRefusesParameters(t *testing.T) {
	for param, want := range map[string]string{
		"serviceType": "v1/Service demo/demo.spec.ports gets another length",
		"extraPort":   "only a string or an integer",
		"makeCoffee":  "neither the package nor the chart has a value",
		// It changes the checksum of the ConfigMap, but nothing that a site
		// could see.
		"logLevel": "apps/v1/Deployment demo/demo.spec.template.metadata.annotations.checksum/config gets a value that is not a parameter",
	} {
		_, err := Run(context.Background(), Options{ResolveImage: testDigest, Dir: demo(t, nil, param)})
		wantError(t, err, want)
	}
}

func TestParameterInText(t *testing.T) {
	dir := demo(t, map[string]any{"name": "a"}, "name", "size")
	mustRun(t, dir)
	objs, err := renderPackage(t, dir, `config: values: {name: "b", size: 2097152}`)
	if err != nil {
		t.Fatal(err)
	}
	data := objs["v1/ConfigMap"]["demo/demo"]["data"].(map[string]any)
	if data["json"] != `{"name": "b"}` || data["size"] != "2097152" {
		t.Errorf("got %v", data)
	}
	// It would end the JSON string.
	if _, err := renderPackage(t, dir, `config: values: name: "b\"c"`); err == nil {
		t.Errorf("a quote in the name: no error")
	}

	// The template changes the value, so the package cannot follow it.
	_, err = Run(context.Background(), Options{ResolveImage: testDigest, Dir: demo(t, nil, "region")})
	wantError(t, err, "v1/ConfigMap demo/demo.data.lower gets a value that is not a parameter")
}

// TestValuesAsHelm writes values as a person does, and not as a program quotes
// them.
func TestValuesAsHelm(t *testing.T) {
	dir := demo(t, map[string]any{"feature": true})
	path := filepath.Join(dir, specFile)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	b = bytes.Replace(b, []byte("feature: true"), []byte("feature: off\n        date: 2012-10-17"), 1)
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun(t, dir)
	objs, err := renderPackage(t, dir, `{}`)
	if err != nil {
		t.Fatal(err)
	}
	data := objs["v1/ConfigMap"]["demo/demo"]["data"].(map[string]any)
	if data["feature"] != false || data["date"] != "2012-10-17" {
		t.Errorf("got %v", data)
	}
}

func TestCronJob(t *testing.T) {
	dir := demo(t, map[string]any{"cronJob": true})
	mustRun(t, dir)
	patch := `patches: "batch/v1/CronJob": demo: spec: jobTemplate: spec: template: spec: containers: [{name: "%s", env: [{name: "A", value: "b"}]}]`
	if _, err := renderPackage(t, dir, fmt.Sprintf(patch, "job")+buildContext); err != nil {
		t.Error(err)
	}
	_, err := renderPackage(t, dir, fmt.Sprintf(patch, "gone")+buildContext)
	wantError(t, err, "CronJob demo has no container gone")
}

func TestChecksum(t *testing.T) {
	dir := demo(t, nil, "host", "port")
	mustRun(t, dir)
	checksum := func(config string) string {
		t.Helper()
		objs, err := renderPackage(t, dir, config)
		if err != nil {
			t.Fatal(err)
		}
		s, _ := get(t, objs["apps/v1/Deployment"]["demo/demo"], `spec.template.metadata.annotations."checksum/config"`).(string)
		if !isChecksum(s) {
			t.Fatalf("%s: the checksum is %q", config, s)
		}
		return s
	}
	def := checksum(`{}`)
	a, b := checksum(`config: values: port: 1`), checksum(`config: values: port: 2`)
	if a == def || b == def || a == b {
		t.Errorf("the port changes the ConfigMap and not the checksum: %s, %s, %s", def, a, b)
	}
	// The host is not in the ConfigMap, so the pods need no restart for it.
	if got := checksum(`config: values: {host: "x", port: 8080}`); got != def {
		t.Errorf("the host changes the checksum")
	}
}

func TestCustomize(t *testing.T) {
	dir := demo(t, nil)
	mustRun(t, dir)
	plain, err := renderPackage(t, dir, `{}`)
	if err != nil {
		t.Fatal(err)
	}

	got, err := renderPackage(t, dir, `patches: "apps/v1/Deployment": "demo/demo": spec: template: spec: containers: [
		{name: "demo", env: [{name: "EXTRA", value: "x"}]},
	]`+buildContext)
	if err != nil {
		t.Fatal(err)
	}
	if d := diff(plain, got, nil); len(d) != 1 || d[0] != "apps/v1/Deployment demo/demo.spec.template.spec.containers[0].env" {
		t.Errorf("the patch changes %v", d)
	}

	// A patch of one object wins over the annotations of all.
	got, err = renderPackage(t, dir, `annotations: wave: "1", patches: "v1/Service": "demo/demo": metadata: annotations: wave: "2"`+buildContext)
	if err != nil {
		t.Fatal(err)
	}
	for kind, want := range map[string]string{"v1/Service": "2", "apps/v1/Deployment": "1"} {
		if w := get(t, got[kind]["demo/demo"], "metadata.annotations.wave"); w != want {
			t.Errorf("%s has the wave %v, want %s", kind, w, want)
		}
	}

	got, err = renderPackage(t, dir, `annotations: "argocd.argoproj.io/sync-wave": "-5"`)
	if err != nil {
		t.Fatal(err)
	}
	for kind, name := range got.all() {
		if w := get(t, got[kind][name], `metadata.annotations."argocd.argoproj.io/sync-wave"`); w != "-5" {
			t.Errorf("%s %s has the sync wave %v", kind, name, w)
		}
	}

	// A constraint gives one object another annotation, and needs no Kustomize.
	got, err = renderPackage(t, dir, `annotations: wave: "1", constraints: "v1/Service": "demo/demo": metadata: annotations: wave: "2"`)
	if err != nil {
		t.Fatal(err)
	}
	for kind, want := range map[string]string{"v1/Service": "2", "apps/v1/Deployment": "1"} {
		if w := get(t, got[kind]["demo/demo"], "metadata.annotations.wave"); w != want {
			t.Errorf("%s has the wave %v, want %s", kind, w, want)
		}
	}

	for _, field := range []string{"patches", "constraints"} {
		_, err = renderPackage(t, dir, field+`: "apps/v1/Deployment": "demo/gone": a: "b"`+buildContext)
		wantError(t, err, field+": the package has no apps/v1/Deployment demo/gone")
	}
	_, err = renderPackage(t, dir, `patches: "apps/v1/Deployment": "demo/demo": spec: template: spec: containers: [{name: "gone"}]`+buildContext)
	wantError(t, err, "Deployment demo/demo has no container gone")
}

// TestCustomizeOne patches one of two components, as a site does.
func TestCustomizeOne(t *testing.T) {
	dir := demo(t, nil)
	mustRun(t, dir)
	component, err := loadComponent(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	site := component.Context().CompileString(`
		components: [string]: _
		components: a: {patches: "v1/ServiceAccount": "demo/demo": {metadata: labels: a: "b"}` + buildContext + `}
	`)
	site = site.FillPath(cue.ParsePath("components.a"), component).FillPath(cue.ParsePath("components.b"), component)
	tasks := func(v cue.Value, path string) string {
		b, err := v.LookupPath(cue.ParsePath(path + "taskSet")).MarshalJSON()
		if err != nil {
			t.Fatal(cueError(err))
		}
		return string(b)
	}
	if got := tasks(site, "components.a."); !strings.Contains(got, "customized.yaml") {
		t.Errorf("a is not patched: %s", got)
	}
	if tasks(site, "components.b.") != tasks(component, "") {
		t.Errorf("a patch of a changes b")
	}
}

func TestCertificate(t *testing.T) {
	for _, tc := range []struct{ key, want string }{
		{`{algorithm: ECDSA, size: 384}`, ""},
		{`{algorithm: ECDSA, size: 256}`, "conflicting values"},
		{`{algorithm: RSA, size: 4096}`, "conflicting values"},
		{`{rotationPolicy: Always}`, "algorithm: field is required but not present"},
	} {
		var key map[string]any
		if err := yaml.Unmarshal([]byte(tc.key), &key); err != nil {
			t.Fatal(err)
		}
		dir := demo(t, map[string]any{"certificate": map[string]any{"privateKey": key}})
		_, err := Run(context.Background(), Options{ResolveImage: testDigest, Dir: dir})
		if tc.want != "" {
			wantError(t, err, tc.want)
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		_, err = renderPackage(t, dir, `patches: "cert-manager.io/v1/Certificate": demo: spec: privateKey: algorithm: "RSA"`+buildContext)
		wantError(t, err, "conflicting values")
		objs, err := renderPackage(t, dir, `patches: "cert-manager.io/v1/Certificate": demo: spec: duration: "24h"`+buildContext)
		if err != nil {
			t.Fatal(err)
		}
		if got := get(t, objs["cert-manager.io/v1/Certificate"]["demo"], "spec.duration"); got != "24h" {
			t.Errorf("the duration is %v, want 24h", got)
		}
	}

	dir := demo(t, map[string]any{"certificate": map[string]any{"isCA": true}})
	_, err := Run(context.Background(), Options{ResolveImage: testDigest, Dir: dir})
	wantError(t, err, "field is required but not present")
}

func TestRunFixedURL(t *testing.T) {
	for _, file := range []string{"/demo-{version}.tgz", "/{version}/LICENSE"} {
		dir := demo(t, nil)
		path := filepath.Join(dir, specFile)
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		fixed := strings.Replace(string(b), file, strings.Replace(file, "{version}", "1.0.0", 1), 1)
		if err := os.WriteFile(path, []byte(fixed), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err = Run(context.Background(), Options{ResolveImage: testDigest, Dir: dir, Version: "2.0.0"})
		wantError(t, err, "has no {version}")
	}
}

// edit replaces text in the package.yaml in dir.
func edit(t *testing.T, dir, old, new string) {
	t.Helper()
	name := filepath.Join(dir, specFile)
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), old) {
		t.Fatalf("no %q in:\n%s", old, b)
	}
	if err := os.WriteFile(name, []byte(strings.Replace(string(b), old, new, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRequired(t *testing.T) {
	dir := demo(t, map[string]any{"host": "example.com"}, "host", "port")
	edit(t, dir, "host: {}", "host: {required: true}")
	r := mustRun(t, dir)
	if fmt.Sprint(r.Parameters, r.Required) != "[host port] [host]" {
		t.Errorf("got the parameters %v and required %v", r.Parameters, r.Required)
	}
	if _, err := Check(context.Background(), dir, nil); err != nil {
		t.Errorf("check: %v", err)
	}
	if err := Render(dir, nil); err != nil {
		t.Errorf("render: %v", err)
	}
	_, err := renderPackage(t, dir, `{}`)
	wantError(t, err, "values.host: ")
	if _, err := renderPackage(t, dir, `config: values: host: "a.example.com"`); err != nil {
		t.Error(err)
	}

	dir = demo(t, nil, "host")
	edit(t, dir, "host: {}", "host: {required: true}")
	_, err = Run(context.Background(), Options{ResolveImage: testDigest, Dir: dir})
	wantError(t, err, "give an example in the values")
}

func TestPattern(t *testing.T) {
	dir := demo(t, nil, "host", "port")
	edit(t, dir, "host: {}", `host: {pattern: '^[a-zA-Z0-9.\\-]+$'}`)
	mustRun(t, dir)
	if _, err := renderPackage(t, dir, `config: values: host: "a.example.com"`); err != nil {
		t.Error(err)
	}
	if _, err := renderPackage(t, dir, `config: values: host: "a b"`); err == nil {
		t.Errorf("a host that does not match the pattern: no error")
	}

	edit(t, dir, "port: {}", "port: {pattern: a}")
	_, err := Run(context.Background(), Options{ResolveImage: testDigest, Dir: dir})
	wantError(t, err, "it is not a string")
}

func TestSeparateCRDs(t *testing.T) {
	dir := demo(t, nil, "host")
	edit(t, dir, "module:", "separateCRDs: true\nmodule:")
	if r := mustRun(t, dir); r.Objects != 5 {
		t.Errorf("got %d objects, want 5", r.Objects)
	}
	if _, err := Check(context.Background(), dir, nil); err != nil {
		t.Errorf("check: %v", err)
	}
	if err := Render(dir, nil); err != nil {
		t.Errorf("render: %v", err)
	}
	for _, test := range []struct{ dir, fields, name, objects string }{
		{".", `config: values: host: "x"`, "demo-app", "apps/v1/Deployment demo/demo, v1/ConfigMap demo/demo, v1/Service demo/demo, v1/ServiceAccount demo/demo"},
		{"crds", `annotations: a: "b"`, "demo-app-crds", "apiextensions.k8s.io/v1/CustomResourceDefinition demos.example.com"},
	} {
		c, err := loadComponent(filepath.Join(dir, test.dir), nil)
		if err != nil {
			t.Fatal(err)
		}
		if name, _ := c.LookupPath(cue.ParsePath("taskSet.metadata.name")).String(); name != test.name {
			t.Errorf("%s has the name %q, want %q", test.dir, name, test.name)
		}
		objs, err := renderPackage(t, filepath.Join(dir, test.dir), test.fields)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for kind, name := range objs.all() {
			got = append(got, kind+" "+name)
		}
		if strings.Join(got, ", ") != test.objects {
			t.Errorf("%s has %v, want %s", test.dir, got, test.objects)
		}
	}
}

// TestClusterCA is for the package that a person wrote. It has the interface of
// the others.
func TestClusterCA(t *testing.T) {
	const dir = "../packages/cluster-ca"
	objs, err := renderPackage(t, dir, `annotations: a: "b"`)
	if err != nil {
		t.Fatal(err)
	}
	key := get(t, objs["cert-manager.io/v1/Certificate"]["cert-manager/cluster-ca"], "spec.privateKey")
	if fmt.Sprint(key) != "map[algorithm:ECDSA rotationPolicy:Never size:384]" {
		t.Errorf("the key is %v", key)
	}
	for _, bad := range []string{`algorithm: "RSA"`, `size: 256`} {
		_, err := renderPackage(t, dir, "config: privateKey: "+bad)
		wantError(t, err, "conflicting values")
	}
}

// TestArgoCDApps is for the other package that a person wrote.
func TestArgoCDApps(t *testing.T) {
	const dir = "../packages/argo-cd-apps"
	const config = `config: {repoURL: "https://git.example.com/site.git", applications: base: components: ["cilium", "coredns"]}`
	objs, err := renderPackage(t, dir, config)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"base": "{cilium/*,coredns/*}", "root": "{argo-cd-apps/*}"} {
		app := objs["argoproj.io/v1alpha1/Application"]["argocd/"+name]
		if got := get(t, app, "spec.source.directory.include"); got != want {
			t.Errorf("%s reads %v, want %s", name, got, want)
		}
		// Without prune, Argo CD deletes nothing.
		if got := fmt.Sprint(get(t, app, "spec.syncPolicy.automated")); got != "map[selfHeal:true]" {
			t.Errorf("the automation of %s is %s", name, got)
		}
	}
	for _, bad := range []string{`root: components: ["cilium"]`, `more: components: ["*"]`, `more: components: []`} {
		if _, err := renderPackage(t, dir, config+"\nconfig: applications: "+bad); err == nil {
			t.Errorf("%s renders", bad)
		}
	}
}

func TestPatchesAndExtra(t *testing.T) {
	dir := demo(t, nil)
	f, err := os.OpenFile(filepath.Join(dir, specFile), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprint(f, `
patches:
  v1/Service:
    demo/demo: {spec: {type: NodePort}}
extra:
  - {apiVersion: v1, kind: Namespace, metadata: {name: demo}}
`)
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	r := mustRun(t, dir)
	if fmt.Sprint(r.Patched, r.Extra) != "[v1/Service demo/demo] [v1/Namespace demo]" {
		t.Errorf("got patched %v and extra %v", r.Patched, r.Extra)
	}
	objs, err := renderPackage(t, dir, `{}`)
	if err != nil {
		t.Fatal(err)
	}
	if got := get(t, objs["v1/Service"]["demo/demo"], "spec.type"); got != "NodePort" {
		t.Errorf("the type is %v, want NodePort", got)
	}
	if objs["v1/Namespace"]["demo"] == nil {
		t.Errorf("there is no Namespace")
	}
}

// TestPatchItems takes a container out of a Deployment, and adds a field to the other one.
func TestPatchItems(t *testing.T) {
	const items = "{name: sidecar, $patch: delete}, {name: demo, $patch: merge, workingDir: /srv}"
	dir := demo(t, nil)
	f, err := os.OpenFile(filepath.Join(dir, specFile), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(f, "\npatches:\n  apps/v1/Deployment:\n    demo/demo: {spec: {template: {spec: {containers: [%s]}}}}\n", items)
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	mustRun(t, dir)
	objs, err := renderPackage(t, dir, `{}`)
	if err != nil {
		t.Fatal(err)
	}
	containers := get(t, objs["apps/v1/Deployment"]["demo/demo"], "spec.template.spec.containers").([]any)
	if len(containers) != 1 {
		t.Fatalf("got the containers %v, want demo alone", containers)
	}
	if c := containers[0].(map[string]any); c["name"] != "demo" || c["workingDir"] != "/srv" || c["image"] == nil || c["$patch"] != nil {
		t.Errorf("got the container %v, want demo with its image and a workingDir", c)
	}

	old := items
	for _, test := range []struct{ list, want string }{
		{"{name: gone, $patch: delete}", "upstream does not have every item"},
		{"{name: gone, $patch: merge}", "upstream does not have every item"},
		{"{name: sidecar, $patch: delete}, {name: demo}", "in every item"},
		{"{name: demo, $patch: delete}, {name: demo, $patch: merge}", "each name once"},
		{"{image: a, $patch: delete}", "needs the name"},
		{"{name: [a], $patch: delete}", "needs the name"},
		{"{name: demo, env: [{name: A, $patch: delete}]}", "does nothing"},
		{"{name: demo, $patch: merge, env: [{name: A, $patch: replace}]}", "does nothing"},
	} {
		edit(t, dir, "["+old+"]", "["+test.list+"]")
		old = test.list
		_, err := Run(context.Background(), Options{Dir: dir, ResolveImage: testDigest})
		wantError(t, err, test.want)
	}

	// The kind alone and another version are no key of the object.
	kind := "apps/v1/Deployment"
	for _, other := range []string{"Deployment", "apps/v1beta1/Deployment"} {
		edit(t, dir, "  "+kind+":\n", "  "+other+":\n")
		kind = other
		_, err := Run(context.Background(), Options{Dir: dir, ResolveImage: testDigest})
		wantError(t, err, "patches: upstream has no "+other+" demo/demo: it has apps/v1/Deployment")
	}
}

// TestPatchDeletesAll leaves an empty list, and not null.
func TestPatchDeletesAll(t *testing.T) {
	o := map[string]any{"list": []any{map[string]any{"name": "a"}}}
	patch := map[string]any{"list": []any{map[string]any{"name": "a", "$patch": "delete"}}}
	if err := applyPatch(o, patch); err != nil {
		t.Fatal(err)
	}
	if list, _ := o["list"].([]any); list == nil || len(list) != 0 {
		t.Errorf("got %#v, want an empty list", o["list"])
	}
}
