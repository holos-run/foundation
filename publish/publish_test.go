package publish

import (
	"context"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cuelabs.dev/go/oci/ociregistry/ocimem"
	"cuelabs.dev/go/oci/ociregistry/ociserver"
	"cuelang.org/go/mod/modconfig"
	"cuelang.org/go/mod/modregistry"
	"cuelang.org/go/mod/module"

	"github.com/holos-run/foundation/convert"
)

const component = `package demo

#Component: {
	config: name: string | *"demo"
	patches: {...}
	noSlice: bool | *false
	taskSet: {
		kind: "TaskSet"
		metadata: name: config.name
		spec: tasks: {
			resource: {
				kind:   "Resources"
				output: "namespace.yaml"
				resources: "v1/Namespace": demo: {apiVersion: "v1", kind: "Namespace", metadata: name: "demo"}
			}
			artifact: {
				kind: "Artifact"
				inputs: ["namespace.yaml"]
				artifact: path: "\(config.name)/v1_Namespace_demo.yaml"
			}
			if len(patches) > 0 {customize: kind: "Kustomize"}
		}
	}
}
`

// demo makes a package that a person wrote.
func demo(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "demo")
	write(t, dir, "cue.mod/module.cue", "module: \"packages.holos.run/demo@v0\"\nlanguage: version: \"v0.17.1\"\nsource: kind: \"self\"\n")
	write(t, dir, "component.cue", component)
	write(t, dir, "LICENSE", "The license.\n")
	return dir
}

func write(t *testing.T, dir, name, content string) {
	t.Helper()
	name = filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// registry starts a registry that answers the first requests to push with 403,
// and returns its value for $CUE_REGISTRY.
func registry(t *testing.T, refusals int) string {
	t.Helper()
	t.Setenv("DOCKER_CONFIG", t.TempDir()) // no login of the person who runs the test
	delays := retryDelays
	retryDelays = []time.Duration{0, 0}
	t.Cleanup(func() { retryDelays = delays })

	h := ociserver.New(ocimem.New(), nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && refusals > 0 {
			refusals--
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			w.Write([]byte(`{"errors":[{"code":"DENIED","message":"denied"}]}`))
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return "packages.holos.run=" + strings.TrimPrefix(srv.URL, "http://") + "/holos-run+insecure"
}

// digest returns the digest that a user of CUE gets for the version.
func digest(t *testing.T, registry, version string) string {
	t.Helper()
	resolver, err := modconfig.NewResolver(&modconfig.Config{CUERegistry: registry})
	if err != nil {
		t.Fatal(err)
	}
	m, err := modregistry.NewClientWithResolver(resolver).GetModule(context.Background(),
		module.MustNewVersion("packages.holos.run/demo@v0", version))
	if err != nil {
		t.Fatal(err)
	}
	return string(m.ManifestDigest())
}

func TestRun(t *testing.T) {
	dir, reg := demo(t), registry(t, 2)
	o := Options{Dir: dir, Version: "v0.1.0", Registry: reg}
	first, err := Run(t.Context(), o)
	if err != nil {
		t.Fatal(err)
	}
	if got := digest(t, reg, "v0.1.0"); got != first.Digest {
		t.Errorf("the registry has %s, and Run returned %s", got, first.Digest)
	}
	if !strings.HasSuffix(first.Repository, "/holos-run/packages.holos.run/demo") {
		t.Errorf("the repository is %s", first.Repository)
	}

	again, err := Run(t.Context(), o)
	if err != nil {
		t.Fatalf("the same package again: %v", err)
	}
	if again != first {
		t.Errorf("again gives %v, want %v", again, first)
	}

	write(t, dir, "LICENSE", "Another license.\n")
	_, err = Run(t.Context(), o)
	wantError(t, err, "exists with other content")
	if got := digest(t, reg, "v0.1.0"); got != first.Digest {
		t.Errorf("the version changed from %s to %s", first.Digest, got)
	}
}

// TestRunShape publishes the shared module, which renders nothing by itself.
func TestRunShape(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "package")
	if err := os.CopyFS(dir, os.DirFS("../packages/package")); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(t.Context(), Options{Dir: dir, Version: "v0.1.0", Registry: registry(t, 0)}); err != nil {
		t.Error(err)
	}
}

func TestRunGivesUp(t *testing.T) {
	_, err := Run(t.Context(), Options{Dir: demo(t), Version: "v0.1.0", Registry: registry(t, 100)})
	wantError(t, err, "403")
}

func TestRunRefuses(t *testing.T) {
	for _, test := range []struct {
		name, version, file, content, want string
	}{
		{"no license", "v0.1.0", "LICENSE", "", "a package needs its license"},
		{"does not compile", "v0.1.0", "component.cue", component + "x: 1\nx: 2\n", "conflicting values"},
		{"does not render", "v0.1.0", "component.cue", strings.Replace(component, ` | *"demo"`, "", 1), "incomplete value"},
		{"another file name", "v0.1.0", "component.cue", strings.Replace(component, "/v1_Namespace_demo", "/resources", 1), "the name of its object is demo/v1_Namespace_demo.yaml"},
		{"another module", "v0.1.0", "cue.mod/module.cue", "module: \"packages.holos.run/other@v0\"\nlanguage: version: \"v0.17.1\"\n", "has the module packages.holos.run/other"},
		{"another major version", "v1.0.0", "", "", "major version"},
		{"half a version", "v0.1", "", "", "is not canonical"},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := demo(t)
			if test.content != "" {
				write(t, dir, test.file, test.content)
			} else if test.file != "" {
				if err := os.Remove(filepath.Join(dir, test.file)); err != nil {
					t.Fatal(err)
				}
			}
			_, err := Run(t.Context(), Options{Dir: dir, Version: test.version, Registry: registry(t, 0)})
			wantError(t, err, test.want)
		})
	}
}

func TestRunRefusesLinks(t *testing.T) {
	dir := demo(t)
	if err := os.Rename(filepath.Join(dir, "LICENSE"), filepath.Join(dir, "..", "LICENSE")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../LICENSE", filepath.Join(dir, "LICENSE")); err != nil {
		t.Fatal(err)
	}
	_, err := Run(t.Context(), Options{Dir: dir, Version: "v0.1.0", Registry: registry(t, 0)})
	wantError(t, err, "the module would lack some files")
}

const metaPackage = `package meta

import "packages.holos.run/demo"

#Config: components: "demo": demo.#Component & {config: name: =~"^a"}

#MetaPackage: {
	config: #Config
	taskSets: {for Name, C in config.components {(Name): C.taskSet}}
}

#Example: #Config & {components: demo: config: name: "a"}
`

// TestMetaPackage checks a meta-package before and after the release of the package
// that it pulls in.
func TestMetaPackage(t *testing.T) {
	demoDir, reg := demo(t), registry(t, 0)
	cache := t.TempDir()
	t.Setenv("CUE_CACHE_DIR", cache)
	t.Cleanup(func() { // CUE makes its cache read-only.
		filepath.WalkDir(cache, func(name string, _ fs.DirEntry, _ error) error { return os.Chmod(name, 0o700) })
	})
	demoVersion := module.MustNewVersion("packages.holos.run/demo@v0", "v0.1.0")
	img, err := build(t.Context(), demoDir, demoVersion)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(filepath.Dir(demoDir), "meta")
	write(t, dir, "meta.cue", metaPackage)
	write(t, dir, "LICENSE", "The license.\n")
	write(t, dir, "cue.mod/module.cue", fmt.Sprintf(`module: "packages.holos.run/meta@v0"
language: version: "v0.17.1"
source: kind: "self"
deps: "packages.holos.run/demo@v0": v: "v0.1.0"
custom: "holos.run/meta-package@v0": components: "packages.holos.run/demo@v0": tested: {version: "v0.1.0", digest: %q}
`, img.manifest.Digest))
	checkLocal := func() error {
		t.Helper()
		local, err := LocalRegistry(dir, reg)
		if err != nil {
			t.Fatal(err)
		}
		return convert.Render(dir, local)
	}

	if err := checkLocal(); err != nil {
		t.Errorf("a dependency with the tested digest beside it: %v", err)
	}
	meta := Options{Dir: dir, Version: "v0.1.0", Registry: reg}
	_, err = Run(t.Context(), meta)
	wantError(t, err, "module packages.holos.run/demo@v0.1.0 not found")

	released := Options{Dir: demoDir, Version: "v0.1.0", Registry: reg}
	write(t, demoDir, "LICENSE", "Another license.\n")
	wantError(t, checkLocal(), "module packages.holos.run/demo@v0.1.0 not found")
	if _, err := Run(t.Context(), released); err != nil {
		t.Fatal(err)
	}
	if err := checkLocal(); err != nil {
		t.Errorf("a released dependency: %v", err)
	}
	if _, err := Run(t.Context(), meta); err != nil {
		t.Errorf("publish after the dependency: %v", err)
	}

	// A default of a meta-package must not start Kustomize.
	write(t, dir, "meta.cue", strings.Replace(metaPackage, `=~"^a"`, `=~"^a", patches: "v1/Namespace": "x"`, 1))
	wantError(t, checkLocal(), "the task customize is a Kustomize task")
	// Nor may it set noSlice, which shows only when a site adds a patch.
	for _, noSlice := range []string{"true", "bool | *true"} {
		write(t, dir, "meta.cue", strings.Replace(metaPackage, `=~"^a"`, `=~"^a", noSlice: `+noSlice, 1))
		wantError(t, checkLocal(), "demo: noSlice is not false by default")
	}

	write(t, dir, "meta.cue", strings.Replace(metaPackage, `name: "a"`, "{}", 1))
	wantError(t, checkLocal(), "incomplete value")

	// The components can be beside a config that has another shape.
	const beside = `package meta

import "packages.holos.run/demo"

#MetaPackage: {
	config: name: string
	components: "demo": demo.#Component & {"config": config}
	taskSets: {for Name, C in components {(Name): C.taskSet}}
}

#Example: name: "a"
`
	write(t, dir, "meta.cue", beside)
	if err := checkLocal(); err != nil {
		t.Errorf("components beside the config: %v", err)
	}
	write(t, dir, "meta.cue", strings.Replace(beside, "& {", "& {noSlice: true, ", 1))
	wantError(t, checkLocal(), "demo: noSlice is not false by default")
}

// TestRunChecks makes sure that a package of holospkg is checked first.
func TestRunChecks(t *testing.T) {
	dir := demo(t)
	write(t, dir, "component.gen.cue", "package demo\n")
	_, err := Run(t.Context(), Options{Dir: dir, Version: "v0.1.0", Registry: registry(t, 0)})
	wantError(t, err, "package.yaml")
}

func wantError(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("got the error %v, want one with %q", err, want)
	}
}
