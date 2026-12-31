package convert

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"testing"
)

const demoManifest = `
apiVersion: v1
kind: ServiceAccount
metadata: {name: demo}
---
apiVersion: v1
kind: ServiceAccount
metadata: {name: other, namespace: elsewhere}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata: {name: demo}
rules: []
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata: {name: demo}
roleRef: {apiGroup: rbac.authorization.k8s.io, kind: ClusterRole, name: demo}
subjects:
  - {kind: ServiceAccount, name: demo}
  - {kind: ServiceAccount, name: other, namespace: elsewhere}
  - {kind: User, name: ada}
`

const demoCRD = `
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata: {name: demos.example.com}
`

// TestManifestFiles makes a package from a manifest that has two files and names no
// namespace.
func TestManifestFiles(t *testing.T) {
	files := map[string]string{"demo.yaml": demoManifest, "crd.yaml": demoCRD, "LICENSE": demoLicense}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, files[path.Base(r.URL.Path)])
	}))
	defer server.Close()
	digest := func(name string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(files[name]))) }
	dir := t.TempDir()
	writeFile(t, dir, specFile, fmt.Sprintf(`module: packages.example.com/demo@v0
shape: %[1]s
upstream:
  url: %[2]s/{version}/demo.yaml
  version: 1.0.0
  sha256: %[3]s
  files:
    - url: %[2]s/{version}/crd.yaml
      sha256: %[4]s
  license:
    url: %[2]s/{version}/LICENSE
    sha256: %[5]s
namespace: demo
separateCRDs: true
patches:
  v1/ServiceAccount:
    demo/demo: {automountServiceAccountToken: false, metadata: {annotations: {version: "v{version}"}}}
`, minShape, server.URL, digest("demo.yaml"), digest("crd.yaml"), digest("LICENSE")))

	mustRun(t, dir)
	objs, err := renderPackage(t, dir, `{}`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for kind, name := range objs.all() {
		got = append(got, kind+" "+name)
	}
	want := "rbac.authorization.k8s.io/v1/ClusterRole demo, rbac.authorization.k8s.io/v1/RoleBinding demo/demo, v1/ServiceAccount demo/demo, v1/ServiceAccount elsewhere/other"
	if strings.Join(got, ", ") != want {
		t.Errorf("got %v, want %s", got, want)
	}
	subjects := objs["rbac.authorization.k8s.io/v1/RoleBinding"]["demo/demo"]["subjects"]
	if got := fmt.Sprint(subjects); got != "[map[kind:ServiceAccount name:demo namespace:demo] map[kind:ServiceAccount name:other namespace:elsewhere] map[kind:User name:ada]]" {
		t.Errorf("the subjects are %s", got)
	}

	check(t, objs["v1/ServiceAccount"]["demo/demo"], "metadata.annotations.version", "v1.0.0")

	// A new version needs the digest of each file.
	files["crd.yaml"] += "spec: {}\n"
	_, err = Check(context.Background(), dir, nil)
	wantError(t, err, "crd.yaml has SHA-256 "+digest("crd.yaml"))
}

func TestManifestRefuses(t *testing.T) {
	dir := demo(t, nil)
	edit(t, dir, "module:", "namespace: demo\nmodule:")
	_, err := Run(context.Background(), Options{Dir: dir, ResolveImage: testDigest})
	wantError(t, err, "namespace are for a plain manifest")

	objs, err := parseObjects([]byte("{apiVersion: example.com/v1, kind: Demo, metadata: {name: demo}}"))
	if err != nil {
		t.Fatal(err)
	}
	wantError(t, objs.setNamespace("demo"), "example.com/v1/Demo demo has none")
}
