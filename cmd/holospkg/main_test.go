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

// TestTwoShapes takes two packages through each command, side by side: one with a copy of
// the shape, and one that imports the shared module.
func TestTwoShapes(t *testing.T) {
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

	mustRun("publish", "-package", "../../packages/package", "-version", "v0.0.1")
	t.Chdir(t.TempDir())
	for name, shape := range map[string]string{"with-a-copy": "", "with-the-module": "shape: v0.0.1\n"} {
		dir := filepath.Join("packages", name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		digest := fmt.Sprintf("%x", sha256.Sum256([]byte(manifest)))
		spec := fmt.Sprintf(`module: packages.holos.run/%s@v0
%supstream:
  url: %s
  version: 1.0.0
  sha256: %s
  license: {url: %[3]s, sha256: %[4]s}
`, name, shape, upstream.URL, digest)
		if err := os.WriteFile(filepath.Join(dir, "package.yaml"), []byte(spec), 0o644); err != nil {
			t.Fatal(err)
		}
		mustRun("convert", "-package", dir)
	}
	mustRun("check", "-all")
	for name, imports := range map[string]bool{"with-a-copy": false, "with-the-module": true} {
		dir := filepath.Join("packages", name)
		b, err := os.ReadFile(filepath.Join(dir, "component.gen.cue"))
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(string(b), "packages.holos.run/package:shape"); got != imports {
			t.Errorf("%s imports the shared module: %t, want %t", name, got, imports)
		}
		mustRun("publish", "-package", dir, "-version", "v0.1.0")
	}
}
