package convert

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cuelang.org/go/cue"
	"cuelang.org/go/cue/cuecontext"
)

// The tests here hold the rules of "Select an object" in README.md for the shared module.

// selectable has objects whose kind and name do not tell them apart: one kind in two
// groups, and names that differ only in the place of the slash.
var selectable = `
	"gateway.networking.k8s.io/v1/Gateway": "a/g": {
		apiVersion: "gateway.networking.k8s.io/v1", kind: "Gateway", metadata: {name: "g", namespace: "a"}}
	"networking.istio.io/v1/Gateway": "a/g": {
		apiVersion: "networking.istio.io/v1", kind: "Gateway", metadata: {name: "g", namespace: "a"}}
	"networking.istio.io/v1/Gateway": "a/other": {
		apiVersion: "networking.istio.io/v1", kind: "Gateway", metadata: {name: "other", namespace: "a"}}
	"rbac.authorization.k8s.io/v1/Role": "a-b/c": {apiVersion: "rbac.authorization.k8s.io/v1", kind: "Role", metadata: {name: "c", namespace: "a-b"}}
	"rbac.authorization.k8s.io/v1/Role": "a/b-c": {apiVersion: "rbac.authorization.k8s.io/v1", kind: "Role", metadata: {name: "b-c", namespace: "a"}}
	"rbac.authorization.k8s.io/v1/Role": "a/c": {apiVersion: "rbac.authorization.k8s.io/v1", kind: "Role", metadata: {name: "c", namespace: "a"}}
	"apps/v1/Deployment": "a/web": {apiVersion: "apps/v1", kind: "Deployment", metadata: {name: "web", namespace: "a", labels: tier: "web"}
		spec: {replicas: 2, template: spec: containers: [{name: "web", image: "web:1@sha256:` + strings.Repeat("0", 64) + `"}]}}
	"v1/Namespace": a: {apiVersion: "v1", kind: "Namespace", metadata: {name: "a", annotations: null, labels: null}}
`

const (
	k8sGateway   = "gateway.networking.k8s.io/v1/Gateway a/g"
	istioGateway = "networking.istio.io/v1/Gateway a/g"
	istioOther   = "networking.istio.io/v1/Gateway a/other"
	deployment   = "apps/v1/Deployment a/web"
	namespace    = "v1/Namespace a"
)

// selectPackage writes a package by hand that has the resources.
func selectPackage(t *testing.T, resources string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "cue.mod"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "cue.mod/module.cue", `module: "packages.holos.run/demo@v0"
language: version: "v0.17.1"
deps: "`+shapeModule+`@v0": v: "`+minShape+`"
`)
	writeFile(t, dir, "component.cue", strings.Replace(componentCUE, "package component", "package demo", 1))
	writeFile(t, dir, "demo.cue", `package demo

#Config: {}
#Component: {_name: "demo", _resources: {`+resources+"}}\n")
	return dir
}

// ids returns the keys of the objects that the function reports, in order.
func ids(objs objects, has func(o map[string]any) bool) []string {
	var found []string
	for kind, name := range objs.all() {
		if has(objs[kind][name]) {
			found = append(found, kind+" "+name)
		}
	}
	return found
}

func metadataHas(field, key string) func(map[string]any) bool {
	return func(o map[string]any) bool {
		fields, _ := o["metadata"].(map[string]any)[field].(map[string]any)
		return fields[key] != nil
	}
}

// TestSelect has each form of the two keys, in each field that takes it.
func TestSelect(t *testing.T) {
	serveShape(t)
	dir := selectPackage(t, selectable)
	const everyRole = "rbac.authorization.k8s.io/v1/Role "
	all := []string{deployment, k8sGateway, istioGateway, istioOther, everyRole + "a-b/c", everyRole + "a/b-c", everyRole + "a/c", namespace}
	for _, test := range []struct {
		name, keys string
		want       []string
	}{
		{"an exact key", `"networking.istio.io/v1/Gateway": "a/g"`, []string{istioGateway}},
		{"the core group", `"v1/Namespace": "a"`, []string{namespace}},
		{"a pattern for the version", `[=~"^networking\\.istio\\.io/[^/]+/Gateway$"]: [_]`, []string{istioGateway, istioOther}},
		{"a pattern for the group", `[=~"/Gateway$"]: "a/g"`, []string{k8sGateway, istioGateway}},
		{"a pattern for the namespace", `[_]: [=~"^a-b/"]`, []string{everyRole + "a-b/c"}},
		{"every object", `[_]: [_]`, all},
		{"a pattern that fits none", `[=~"^batch/v1/"]: [_]`, nil},
		{"a pattern that is a kind alone", `["Deployment"]: [_]`, nil},
		{"an optional key that fits none", `"batch/v1/Job"?: [_]`, nil},
	} {
		for field, value := range map[string]struct{ value, in string }{
			"patches":     {`metadata: annotations: "example.com/a": "b"`, "annotations"},
			"constraints": {`metadata: labels: "example.com/a": "b"`, "labels"},
		} {
			t.Run(field+" with "+test.name, func(t *testing.T) {
				objs, err := renderPackage(t, dir, field+": "+test.keys+": "+value.value+buildContext)
				if err != nil {
					t.Fatal(err)
				}
				if got := ids(objs, metadataHas(value.in, "example.com/a")); !slices.Equal(got, test.want) {
					t.Errorf("it selects %q, want %q", got, test.want)
				}
				if objs.len() != len(all) {
					t.Errorf("got %d objects, want %d", objs.len(), len(all))
				}
			})
		}
	}
}

// TestSelectUnifies sets the same object under several keys.
func TestSelectUnifies(t *testing.T) {
	serveShape(t)
	dir := selectPackage(t, selectable)
	objs, err := renderPackage(t, dir, `
		constraints: [=~"/Deployment$"]: [_]: metadata: annotations: wave:        *"-10" | string
		constraints: "apps/v1/Deployment": "a/web": metadata: annotations: wave: "5"
		patches: [=~"/Deployment$"]: [_]: spec: paused:                           true
		patches: "apps/v1/Deployment": "a/web": spec: replicas:                   3
	`+strings.TrimPrefix(buildContext, ", "))
	if err != nil {
		t.Fatal(err)
	}
	web := objs["apps/v1/Deployment"]["a/web"]
	for path, want := range map[string]any{"metadata.annotations.wave": "5", "spec.paused": true, "spec.replicas": int64(3)} {
		if got := get(t, web, path); got != want {
			t.Errorf("%s is %v, want %v", path, got, want)
		}
	}
	for _, field := range []string{"constraints", "patches"} {
		_, err := renderPackage(t, dir, field+`: {[_]: "a/web": {a: "1"}, "apps/v1/Deployment": "a/web": {a: "2"}}`+buildContext)
		wantError(t, err, "conflicting values")
	}
}

// TestAnnotations has the annotations of a component beside those of the package and of
// constraints.
func TestAnnotations(t *testing.T) {
	serveShape(t)
	dir := selectPackage(t, `
		"v1/Namespace": {
			own: {apiVersion:   "v1", kind: "Namespace", metadata: {name: "own", annotations: wave: "0"}}
			none: {apiVersion:  "v1", kind: "Namespace", metadata: name: "none"}
			"null": {apiVersion: "v1", kind: "Namespace", metadata: {name: "null", annotations: null}}
		}
	`)
	// What a meta-package sets.
	const defaults = `annotations: wave: string | *"-30", constraints: "v1/Namespace": none: metadata: annotations: wave: string | *"-10"`
	for _, test := range []struct{ name, fields, own, none, null string }{
		{"no annotations", `{}`, "0", "", ""},
		{"annotations", `annotations: wave: "1"`, "0", "1", "1"},
		{"a constraint wins", `annotations: wave: "1", constraints: "v1/Namespace": [!="own"]: metadata: annotations: wave: "2"`, "0", "2", "2"},
		{"a constraint alone", `constraints: "v1/Namespace": "null": metadata: annotations: wave: "2"`, "0", "", "2"},
		{"a constraint that only checks", `annotations: wave: "1", constraints: [_]: [_]: metadata: annotations: wave: =~"^[0-9]$"`, "0", "1", "1"},
		{"a constraint with a choice", `annotations: wave: "1", constraints: [_]: [_]: metadata: annotations: wave: "0" | "1"`, "0", "1", "1"},
		{"a constraint that takes any", `annotations: wave: "1", constraints: [_]: [_]: metadata: annotations: wave: _`, "0", "1", "1"},
		{"a constraint that needs one", `annotations: wave: "1", constraints: [_]: [_]: metadata: {annotations: {wave!: string, ...}, ...}`, "0", "1", "1"},
		{"a constraint with a default", `annotations: wave: "1", constraints: [_]: [_]: metadata: annotations: wave: string | *"2"`, "0", "2", "2"},
		{"the defaults of a meta-package", defaults, "0", "-10", "-30"},
		{"a site changes that of one object", defaults + `, constraints: "v1/Namespace": none: metadata: annotations: wave: "-5"`, "0", "-5", "-30"},
		{"a site changes that of the component", defaults + `, annotations: wave: "-7"`, "0", "-10", "-7"},
	} {
		objs, err := renderPackage(t, dir, test.fields)
		if err != nil {
			t.Errorf("%s: %v", test.name, err)
			continue
		}
		for name, want := range map[string]string{"own": test.own, "none": test.none, "null": test.null} {
			annotations, _ := get(t, objs["v1/Namespace"][name], "metadata").(map[string]any)["annotations"].(map[string]any)
			if got, _ := annotations["wave"].(string); got != want {
				t.Errorf("%s: %s has the wave %q, want %q", test.name, name, got, want)
			}
		}
	}

	for _, test := range []struct{ fields, want string }{
		{`constraints: "v1/Namespace": own: metadata: annotations: wave: "1"`, `"v1_Namespace_own.yaml".object.metadata.annotations.wave: conflicting values`},
		{`annotations: wave: "a", constraints: [_]: [_]: metadata: annotations: wave: =~"^[0-9]$"`, "wave: invalid value"},
		{`constraints: "v1/Namespace": none: metadata: annotations: wave: 5`, "wave: conflicting values"},
		{`constraints: "v1/Namespace": "null": metadata: annotations: wave: 5`, "wave: conflicting values"},
		{`constraints: "v1/Namespace": none: metadata: labels: on: true`, "on: conflicting values"},
		{`annotations: wave: "1", constraints: [_]: [_]: metadata: namespace!: string`, "namespace: field is required but not present"},
	} {
		_, err := renderPackage(t, dir, test.fields)
		wantError(t, err, test.want)
	}
	// Only a patch replaces an annotation of the package.
	objs, err := renderPackage(t, dir, `patches: "v1/Namespace": own: metadata: annotations: wave: "1"`+buildContext)
	if err != nil {
		t.Fatal(err)
	}
	if got := get(t, objs["v1/Namespace"]["own"], "metadata.annotations.wave"); got != "1" {
		t.Errorf("with a patch the wave is %v, want 1", got)
	}
}

// TestSelectFiles compares the files with and without a patch.
func TestSelectFiles(t *testing.T) {
	serveShape(t)
	dir := selectPackage(t, selectable)
	if err := Render(dir, nil); err != nil {
		t.Errorf("holospkg check refuses the package: %v", err)
	}
	const patch = `patches: "apps/v1/Deployment": "a/web": metadata: annotations: a: "b"`
	want := []string{
		"demo/apps_v1_Deployment_a_web.yaml",
		"demo/gateway.networking.k8s.io_v1_Gateway_a_g.yaml",
		"demo/networking.istio.io_v1_Gateway_a_g.yaml",
		"demo/networking.istio.io_v1_Gateway_a_other.yaml",
		"demo/rbac.authorization.k8s.io_v1_Role_a-b_c.yaml",
		"demo/rbac.authorization.k8s.io_v1_Role_a_b-c.yaml",
		"demo/rbac.authorization.k8s.io_v1_Role_a_c.yaml",
		"demo/v1_Namespace_a.yaml",
	}
	for _, fields := range []string{`{}`, patch + buildContext, `annotations: a: "b"`, callerCopies, patch + ", " + callerCopies} {
		files, err := renderFiles(t, dir, fields)
		if err != nil {
			t.Fatal(err)
		}
		if got := slices.Sorted(maps.Keys(files)); !slices.Equal(got, want) {
			t.Errorf("with %s the files are %q, want %q", fields, got, want)
		}
		for path, b := range files {
			o, err := parseObject(b)
			if err != nil {
				t.Fatal(err)
			}
			if name, err := fileName(o); err != nil || path != "demo/"+name {
				t.Errorf("with %s the file %s has the object of %s: %v", fields, path, name, err)
			}
		}
	}
	// A patch that deletes one of two objects with the same kind and name.
	files, err := renderFiles(t, dir, `patches: "networking.istio.io/v1/Gateway": "a/g": "$patch": "delete"`+buildContext)
	if err != nil {
		t.Fatal(err)
	}
	if files[want[1]] == nil || files[want[2]] != nil || len(files) != len(want)-1 {
		t.Errorf("without Istio's gateway the files are %q", slices.Sorted(maps.Keys(files)))
	}
	files, err = renderFiles(t, dir, patch+", noSlice: true")
	if err != nil {
		t.Fatal(err)
	}
	if objs, err := parseObjects(files["demo/resources.yaml"]); err != nil || objs.len() != len(want) {
		t.Errorf("resources.yaml has %d objects, want %d: %v", objs.len(), len(want), err)
	}
}

func TestSelectRefuses(t *testing.T) {
	serveShape(t)
	dir := selectPackage(t, selectable)
	const notFull = " is not <apiVersion>/<kind>, such as apps/v1/Deployment"
	for _, field := range []string{"patches", "constraints"} {
		for _, test := range []struct{ keys, want string }{
			{`"apps/v1/Deployment": "web"`, ": the package has no apps/v1/Deployment web"},
			{`"apps/v2/Deployment": "a/web"`, ": the package has no apps/v2/Deployment a/web"},
			{`"apps/v2/Deployment": [_]`, ": the package has no apps/v2/Deployment"},
			{`Deployment: "a/web"`, ": Deployment" + notFull},
			{`Deployment: [_]`, ": Deployment" + notFull},
			{`Deploymnt: "a/web"`, ": Deploymnt" + notFull},
		} {
			_, err := renderPackage(t, dir, field+": "+test.keys+`: {a: "b"}`+buildContext)
			wantError(t, err, field+test.want)
		}
	}

	// What a package has can break a rule too.
	const gateway = `apiVersion: "networking.istio.io/v1", kind: "Gateway", metadata: {name: "g", namespace: "a"}`
	for _, test := range []struct{ resources, want string }{
		{`Gateway: "a/g": {` + gateway + `}`, "parts.resources: Gateway a/g has the object networking.istio.io/v1/Gateway a/g"},
		{`"networking.istio.io/v1/Gateway": g: {` + gateway + `}`, "parts.resources: networking.istio.io/v1/Gateway g has the object networking.istio.io/v1/Gateway a/g"},
		{`"gateway.networking.k8s.io/v1/Gateway": "a/g": {` + gateway + `}`,
			"parts.resources: gateway.networking.k8s.io/v1/Gateway a/g has the object networking.istio.io/v1/Gateway a/g"},
		{`Gateway: "a/g": {` + gateway + `}, "networking.istio.io/v1/Gateway": "a/g": {` + gateway + `}`, "conflicting values"},
		{`"networking.istio.io/v1/Gateway": "a/g": {` + gateway + `}
			"networking.istio.io/v1beta1/Gateway": "a/g": {` + strings.Replace(gateway, "/v1", "/v1beta1", 1) + `}`,
			"parts.resources: a/g is one object in networking.istio.io/v1/Gateway and networking.istio.io/v1beta1/Gateway"},
	} {
		wantError(t, Render(selectPackage(t, test.resources), nil), test.want)
	}
}

// TestSelectCertificate has the rule for the key of a certificate under each key.
func TestSelectCertificate(t *testing.T) {
	serveShape(t)
	certificate := func(key, apiVersion, privateKey string) string {
		return fmt.Sprintf(`%q: "a/c": {apiVersion: %q, kind: "Certificate", metadata: {name: "c", namespace: "a"}, spec: privateKey: {%s}}`, key, apiVersion, privateKey)
	}
	const good, rsa = `algorithm: "ECDSA", size: 384`, `algorithm: "RSA", size: 4096`
	for _, version := range []string{"cert-manager.io/v1", "cert-manager.io/v1alpha2"} {
		key := version + "/Certificate"
		dir := selectPackage(t, certificate(key, version, good))
		for _, fields := range []string{`{}`, `patches: "` + key + `": "a/c": spec: privateKey: size: 384` + buildContext} {
			if _, err := renderPackage(t, dir, fields); err != nil {
				t.Errorf("%s with %s: %v", version, fields, err)
			}
		}
		for _, keys := range []string{`"` + key + `": "a/c"`, `[_]: [_]`, `[=~"/Certificate$"]: "a/c"`} {
			for _, wrong := range []string{`algorithm: "RSA"`, `size: 256`} {
				_, err := renderPackage(t, dir, `patches: `+keys+`: spec: privateKey: `+wrong+buildContext)
				wantError(t, err, "conflicting values")
			}
			for _, wrong := range []string{`{"$patch": "replace", secretName: "s"}`, `privateKey: "$patch": "delete"`} {
				_, err := renderPackage(t, dir, `patches: `+keys+`: spec: `+wrong+buildContext)
				wantError(t, err, "a patch cannot take the key away")
			}
		}
		wantError(t, Render(selectPackage(t, certificate(key, version, rsa)), nil), "conflicting values")
		wantError(t, Render(selectPackage(t, certificate(key, version, "")), nil), "field is required but not present")
	}
	// Another group can have a kind of the same name.
	if _, err := renderPackage(t, selectPackage(t, certificate("example.com/v1/Certificate", "example.com/v1", rsa)), `{}`); err != nil {
		t.Error(err)
	}
}

// TestConstraints adds and checks fields.
func TestConstraints(t *testing.T) {
	serveShape(t)
	dir := selectPackage(t, selectable)
	render := func(fields string) objects {
		t.Helper()
		objs, err := renderPackage(t, dir, fields)
		if err != nil {
			t.Fatalf("%s: %v", fields, err)
		}
		return objs
	}

	// It adds a value to every object, and another only where the package has none.
	objs := render(`annotations: a: "all", constraints: {
		[_]: [_]: metadata: labels: {team: "net", tier: *"platform" | string}
		[_]: [_]: metadata: annotations: b: "c"
		["apps/v1/Deployment"]: [_]: spec: {replicas: >=2, revisionHistoryLimit: 3, template: metadata: labels: team: "net", ...}
	}`)
	for kind, name := range objs.all() {
		tier := "platform"
		if kind+" "+name == deployment {
			tier = "web"
		}
		for path, want := range map[string]string{"labels.team": "net", "labels.tier": tier, "annotations.a": "all", "annotations.b": "c"} {
			if got := get(t, objs[kind][name], "metadata."+path); got != want {
				t.Errorf("%s %s has %s %v, want %s", kind, name, path, got, want)
			}
		}
	}
	web := objs["apps/v1/Deployment"]["a/web"]
	if got := get(t, web, "spec.template.metadata.labels.team"); got != "net" {
		t.Errorf("the pods have the team %v, want net", got)
	}
	if got := fmt.Sprint(get(t, web, "spec.revisionHistoryLimit"), get(t, web, "spec.replicas")); got != "3 2" {
		t.Errorf("the history and the replicas are %s, want 3 2", got)
	}

	// Without a value it changes nothing, and null stays null.
	plain, err := renderFiles(t, dir, `{}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, fields := range []string{
		`constraints: {}`,
		`constraints: [_]: [_]: {...}`,
		`constraints: "x.io/v1alpha1/Widget"?: [_]: spec: {mode?: {"Forbidden in v1alpha1": _}, ...}`,
		`constraints: [_]: [_]: {kind: string, metadata: {name: =~"^[a-z-]+$", ...}, ...}`,
		`constraints: [_]: [_]: metadata: {labels?: _, annotations?: null | {...}, ...}`,
	} {
		files, err := renderFiles(t, dir, fields)
		if err != nil {
			t.Errorf("%s: %v", fields, err)
			continue
		}
		if !maps.EqualFunc(files, plain, func(a, b []byte) bool { return string(a) == string(b) }) {
			t.Errorf("%s changes a file", fields)
		}
	}
	// A null counts as absent when the constraint has the field.
	render(`constraints: [_]: [_]: metadata: {annotations?: {[string]: string}, ...}`)

	for _, test := range []struct{ constraint, want string }{
		{`["apps/v1/Deployment"]: [_]: spec: {replicas: >=3, ...}`, `"apps_v1_Deployment_a_web.yaml".object.spec.replicas: invalid value 2 (out of bound >=3)`},
		{`"apps/v1/Deployment": "a/web": metadata: labels: tier: "other"`, `"apps_v1_Deployment_a_web.yaml".object.metadata.labels.tier: conflicting values`},
		{`[_]: [_]: metadata: {labels: {tier!: string, ...}, ...}`, "tier: field is required but not present"},
		{`"v1/Namespace": a: metadata: annotations: owner!: string`, "owner: field is required but not present"},
		{`"v1/Namespace": a: metadata: annotations?: owner!: string`, ""},
		{`[_]: [_]: metadata: namespace!: string`, "namespace: field is required but not present"},
		{`"apps/v1/Deployment"?: [_]: kind: "Forbidden: use a DaemonSet"`, "Forbidden: use a DaemonSet"},
		{`"networking.istio.io/v1/Gateway": [_]: spec: {servers: [...], selector: "Forbidden", ...}, "networking.istio.io/v1/Gateway": [_]: spec: selector: {...}`, "conflicting values"},
	} {
		_, err := renderPackage(t, dir, "constraints: {"+test.constraint+"}")
		if test.want == "" {
			if err != nil {
				t.Errorf("%s: %v", test.constraint, err)
			}
			continue
		}
		wantError(t, err, test.want)
	}

	// A patch comes after it, and can undo what it checked.
	objs = render(`constraints: "apps/v1/Deployment": [_]: spec: {replicas: >=2, ...}
		patches: "apps/v1/Deployment": "a/web": spec: replicas: 1` + buildContext)
	if got := get(t, objs["apps/v1/Deployment"]["a/web"], "spec.replicas"); got != int64(1) {
		t.Errorf("the replicas are %v, want 1", got)
	}
}

// TestConstraintsOfConverted adds fields to the objects of converted packages, which come
// from a closed definition.
func TestConstraintsOfConverted(t *testing.T) {
	serveShape(t)
	for _, name := range []string{"coredns", "cilium"} {
		component := `config: values: k8sServiceHost: "api.example.com"`
		if name == "coredns" {
			component = `config: workloads: "apps/v1/Deployment": "kube-system/coredns": replicas: 3`
		}
		dir := shaped(t, name)
		before, err := renderPackage(t, dir, component)
		if err != nil {
			t.Fatal(err)
		}
		objs, err := renderPackage(t, dir, component+`, constraints: {
			[_]: [_]: metadata: {labels: "example.com/team": "net", annotations: "example.com/a": "b"}
			["apps/v1/Deployment"]: [_]: spec: {template: spec: {runtimeClassName: "example", ...}, ...}
		}`)
		if err != nil {
			t.Fatal(err)
		}
		for kind, name := range objs.all() {
			o := objs[kind][name]
			meta := o["metadata"].(map[string]any)
			for field, key := range map[string]string{"labels": "example.com/team", "annotations": "example.com/a"} {
				if !metadataHas(field, key)(o) {
					t.Errorf("%s %s has no %s in its %s", kind, name, key, field)
				}
				delete(meta[field].(map[string]any), key)
				if was := before[kind][name]["metadata"].(map[string]any); len(meta[field].(map[string]any)) == 0 && was[field] == nil {
					delete(meta, field)
					delete(was, field)
				}
			}
		}
		var want []string
		for name := range objs["apps/v1/Deployment"] {
			want = append(want, "apps/v1/Deployment "+name+".spec.template.spec.runtimeClassName")
		}
		slices.Sort(want)
		if d := diff(before, objs, nil); len(want) == 0 || !slices.Equal(d, want) {
			t.Errorf("the constraints change %q, want %q", d, want)
		}
	}
}

// policy loads rendered files as the platform policies of holos v1beta1 do, and unifies
// them with rules. V1 to V4 of doc/design/v1beta1/resources.md in holos-run/holos have the
// structure. It is resources: <file>: <apiVersion>/<kind>: <namespace>/<name>: <object>.
func policy(t *testing.T, files map[string][]byte, rules string) error {
	t.Helper()
	resources := map[string]objects{}
	for path, b := range files {
		if filepath.Ext(path) != ".yaml" {
			t.Fatalf("holos does not load %s", path)
		}
		objs, err := parseObjects(b)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if objs.len() != 1 || objs["v1/List"] != nil {
			t.Errorf("%s has %d objects, want one that is no List", path, objs.len())
		}
		resources["deploy/"+path] = objs
	}
	b, err := json.Marshal(resources)
	if err != nil {
		t.Fatal(err)
	}
	v := cuecontext.New().CompileString(`
		#Resources: [string]: [string]: [string]: {...}
		` + rules + `
		resources: #Resources
		resources: [string]: #Rules
	`)
	if err := v.Err(); err != nil {
		t.Fatal(cueError(err))
	}
	v = v.FillPath(cue.ParsePath("resources"), v.Context().CompileBytes(b))
	return cueError(v.Validate(cue.Concrete(true)))
}

// TestConstraintsArePolicies checks one set of rules in constraints and in a policy.
func TestConstraintsArePolicies(t *testing.T) {
	serveShape(t)
	const rules = `
		#Rules: [string]: [string]: {...}
		#Rules: "v1/Secret"?: [_]: kind: "Forbidden: use ExternalSecret instead"
		#Rules: ["apps/v1/Deployment"]: [_]: {spec: {replicas: >=2, ...}, ...}
		#Rules: [=~"^apps/[^/]+/"]: [_]: {metadata: {namespace!: string, ...}, ...}
	`
	for _, pkg := range []struct{ name, dir, fields, bad string }{
		{"coredns", shaped(t, "coredns"), `config: workloads: "apps/v1/Deployment": "kube-system/coredns": replicas: 2`, `config: workloads: "apps/v1/Deployment": "kube-system/coredns": replicas: 1`},
		{"two gateways", selectPackage(t, selectable), `{}`, ""},
	} {
		files, err := renderFiles(t, pkg.dir, pkg.fields)
		if err != nil {
			t.Fatal(err)
		}
		if err := policy(t, files, rules); err != nil {
			t.Errorf("%s: the policy refuses it: %v", pkg.name, err)
		}
		if _, err := renderFiles(t, pkg.dir, "constraints: #Rules, "+pkg.fields+rules); err != nil {
			t.Errorf("%s: the constraints refuse it: %v", pkg.name, err)
		}
		// With a patch, the files are those of kubectl-slice.
		files, err = renderFiles(t, pkg.dir, pkg.fields+`, constraints: #Rules, patches: [=~"/Deployment$"]: [_]: spec: paused: true`+buildContext+rules)
		if err != nil {
			t.Fatal(err)
		}
		if err := policy(t, files, rules); err != nil {
			t.Errorf("%s: the policy refuses it after a patch: %v", pkg.name, err)
		}
		if pkg.bad == "" {
			continue
		}
		const want = "invalid value 1 (out of bound >=2)"
		files, err = renderFiles(t, pkg.dir, pkg.bad)
		if err != nil {
			t.Fatal(err)
		}
		wantError(t, policy(t, files, rules), want)
		_, err = renderFiles(t, pkg.dir, "constraints: #Rules, "+pkg.bad+rules)
		wantError(t, err, want)
	}
}

// TestConverterKeys has what the converter does with keys that need the full form.
func TestConverterKeys(t *testing.T) {
	serveShape(t)
	const two = `  - {apiVersion: %s, kind: %s, metadata: {name: x, namespace: a}}
  - {apiVersion: %s, kind: %s, metadata: {name: x, namespace: %s}}
`
	extra := func(version, kind, version2, kind2, namespace string) string {
		return "extra:\n" + fmt.Sprintf(two, version, kind, version2, kind2, namespace) + "module:"
	}
	const role = "rbac.authorization.k8s.io/v1"

	// One name in two namespaces needs the full file names.
	dir := demo(t, nil)
	edit(t, dir, "module:", extra(role, "Role", role, "Role", "b"))
	mustRun(t, dir)
	if err := Render(dir, nil); err != nil {
		t.Error(err)
	}
	objs, err := renderPackage(t, dir, `{}`)
	if err != nil {
		t.Fatal(err)
	}
	if len(objs[role+"/Role"]) != 2 {
		t.Errorf("got the roles %v, want two", objs[role+"/Role"])
	}

	// So does one name in two groups.
	dir = demo(t, nil)
	edit(t, dir, "module:", extra("networking.istio.io/v1", "Gateway", "gateway.networking.k8s.io/v1", "Gateway", "a"))
	mustRun(t, dir)
	if err := Render(dir, nil); err != nil {
		t.Error(err)
	}

	// One object in two versions is refused.
	dir = demo(t, nil)
	edit(t, dir, "module:", extra("networking.istio.io/v1", "Gateway", "networking.istio.io/v1beta1", "Gateway", "a"))
	_, err = Run(t.Context(), Options{ResolveImage: testDigest, Dir: dir})
	wantError(t, err, "networking.istio.io/v1/Gateway a/x and networking.istio.io/v1beta1/Gateway a/x are one object in two versions")
}
