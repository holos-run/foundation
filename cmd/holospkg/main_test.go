package main

import (
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cuelabs.dev/go/oci/ociregistry/ocimem"
	"cuelabs.dev/go/oci/ociregistry/ociserver"
)

// TestCommands takes a package through each command, from a release of the shared module
// to a release of the package.
func TestCommands(t *testing.T) {
	const minShape = "v0.2.0" // the oldest that the converter takes
	const manifest = "{apiVersion: v1, kind: Namespace, metadata: {name: demo}}\n"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, manifest) // also as the license
	}))
	t.Cleanup(upstream.Close)
	registry := httptest.NewServer(ociserver.New(ocimem.New(), nil))
	t.Cleanup(registry.Close)
	t.Setenv("CUE_REGISTRY", strings.TrimPrefix(registry.URL, "http://")+"+insecure")
	t.Setenv("DOCKER_CONFIG", t.TempDir()) // no login of the person who runs the test
	cache := t.TempDir()
	t.Setenv("CUE_CACHE_DIR", cache)
	t.Cleanup(func() { // CUE makes its cache read-only.
		filepath.WalkDir(cache, func(name string, _ fs.DirEntry, _ error) error { return os.Chmod(name, 0o700) })
	})
	mustRun := func(args ...string) {
		t.Helper()
		if err := run(t.Context(), args); err != nil {
			t.Fatalf("%s: %v", strings.Join(args, " "), err)
		}
	}

	mustRun("publish", "-package", "../../packages/package", "-version", minShape)
	t.Chdir(t.TempDir())
	dir := filepath.Join("packages", "demo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte(manifest)))
	spec := fmt.Sprintf(`module: packages.holos.run/demo@v0
shape: %s
upstream:
  url: %s
  version: 1.0.0
  sha256: %s
  license: {url: %[2]s, sha256: %[3]s}
`, minShape, upstream.URL, digest)
	if err := os.WriteFile(filepath.Join(dir, "package.yaml"), []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRun("convert", "-package", dir)
	mustRun("check", "-all")
	b, err := os.ReadFile(filepath.Join(dir, "component.gen.cue"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "packages.holos.run/package:shape") {
		t.Errorf("the package does not import the shared module:\n%s", b)
	}
	mustRun("publish", "-package", dir, "-version", "v0.1.0")
}
