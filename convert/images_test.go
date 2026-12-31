package convert

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cuelabs.dev/go/oci/ociregistry"
	"cuelabs.dev/go/oci/ociregistry/ocimem"
)

func TestMapImages(t *testing.T) {
	const digest = "@sha256:62df7490e10bc668edc34d4083a5439b4b684073eb78ddadf58cf35e655d8298"
	for in, want := range map[string]string{
		"--acme-http01-solver-image=quay.io/jetstack/solver:v1.20.5": "quay.io/jetstack/solver:v1.20.5",
		"-image=solver:v1":                                            "solver:v1",
		"run quay.io:443/a/b:v1, then c":                              "quay.io:443/a/b:v1",
		"- name: a\n  image: busybox:1.28\n  env: []":                 "busybox:1.28",
		`{"hub": "docker.io/istio", "image": "proxyv2"}`:              "proxyv2",
		`image: 'busybox:1'`:                                          "busybox:1",
		"a: quay.io/a/b:v1.\nb":                                       "quay.io/a/b:v1",
		"image: quay.io/a/b:v1" + digest:                              "",
		"x=quay.io/a/b:v1" + digest:                                   "",
		`image: "{{ .ProxyImage }}"`:                                  "",
		"image: {{ .Values.global.proxy.image | quote }}":             "",
		"image:\n  imageType: distroless":                             "",
		"--minsnapshotsonimage=250":                                   "",
		"imagePullPolicy: Always":                                     "",
		`"image": ""`:                                                 "",
		"see https://example.com/a:b and spiffe://cluster.local/ns:a": "",
		"istiod.istio-system.svc:15012":                               "",
		"cert-manager.io/cluster-issuer: x":                           "",
	} {
		objs := objects{"v1/ConfigMap": {"a": {"data": map[string]any{"x": []any{in}}}}}
		if got := strings.Join(unpinned(objs), " "); got != want {
			t.Errorf("%q has the images %q, want %q", in, got, want)
		}
		if want == "" {
			continue
		}
		pinImages(objs, digests{want: digest[1:]})
		got := objs["v1/ConfigMap"]["a"]["data"].(map[string]any)["x"].([]any)[0]
		if got != strings.Replace(in, want, want+digest, 1) {
			t.Errorf("%q is now %q", in, got)
		}
		if err := checkImages(objs); err != nil {
			t.Errorf("%q: %v", got, err)
		}
	}

	// A CRD runs nothing, and its texts can have an example.
	if got := unpinned(objects{"apiextensions.k8s.io/v1/CustomResourceDefinition": {"a": {"description": "image: busybox:1"}}}); len(got) > 0 {
		t.Errorf("a CRD has the images %q", got)
	}
	// The image of a container is one, whatever it looks like.
	if got := unpinned(objects{"apps/v1/Deployment": {"a": {"image": "busybox"}}}); len(got) != 1 {
		t.Errorf("got the images %q, want busybox", got)
	}
}

func TestImages(t *testing.T) {
	dir := demo(t, nil, "host")
	r := mustRun(t, dir)
	if want := []string{pinned("example.com/demo:1.0.0"), pinned("example.com/sidecar:1.0.0")}; strings.Join(r.Images, " ") != strings.Join(want, " ") {
		t.Errorf("got the images %q, want %q", r.Images, want)
	}

	// Check takes the digests of the package and refuses any other.
	name := filepath.Join(dir, imagesFile)
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	digest, _ := testDigest(context.Background(), "example.com/demo:1.0.0")
	for _, test := range []struct{ old, new, want string }{
		{digest, "sha256:" + strings.Repeat("0", 64), "resources.gen.cue is not what holospkg convert writes"},
		{digest, "", "the image example.com/demo:1.0.0 has no digest"},
		{"example.com/demo:1.0.0", "example.com/demo:0.9.0", "the image example.com/demo:1.0.0 has no digest"},
		{"example.com/sidecar", "example.com/gone:1.0.0: " + digest + "\nexample.com/sidecar", "images.gen.yaml is not what"},
	} {
		if err := os.WriteFile(name, []byte(strings.Replace(string(b), test.old, test.new, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := Check(context.Background(), dir, nil)
		wantError(t, err, test.want)
	}

	// A new conversion asks for each digest again, so an old one can't stay.
	mustRun(t, dir)
	if _, err := Check(context.Background(), dir, nil); err != nil {
		t.Error(err)
	}
	_, err = Run(context.Background(), Options{Dir: dir, ResolveImage: func(context.Context, string) (string, error) {
		return "", errors.New("no such tag")
	}})
	wantError(t, err, "no such tag")
}

// TestVersionInValues has the upstream version in a value, as istiod has it in the
// names of its images.
func TestVersionInValues(t *testing.T) {
	dir := demo(t, map[string]any{"name": "example.com/proxy:{version}-a"})
	r := mustRun(t, dir)
	if want := pinned("example.com/proxy:1.0.0-a"); !strings.Contains(strings.Join(r.Images, " "), want) {
		t.Errorf("got the images %q, want %q too", r.Images, want)
	}
	if _, err := Check(context.Background(), dir, nil); err != nil {
		t.Error(err)
	}
}

func blob(s string) ociregistry.Descriptor {
	return ociregistry.Descriptor{MediaType: "application/octet-stream", Digest: ociregistry.Digest(fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(s)))), Size: int64(len(s))}
}

func TestIndexDigest(t *testing.T) {
	ctx := context.Background()
	registry := ocimem.New()
	index := `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.index.v1+json","manifests":[]}`
	desc, err := registry.PushManifest(ctx, "library/a", "1", []byte(index), "application/vnd.oci.image.index.v1+json")
	if err != nil {
		t.Fatal(err)
	}
	config, err := registry.PushBlob(ctx, "library/b", blob("{}"), strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	manifest := `{"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json","config":{"mediaType":"application/vnd.oci.image.config.v1+json","digest":"` +
		string(config.Digest) + `","size":2},"layers":[]}`
	if _, err := registry.PushManifest(ctx, "library/b", "1", []byte(manifest), "application/vnd.oci.image.manifest.v1+json"); err != nil {
		t.Fatal(err)
	}
	for image, want := range map[string]string{
		"a:1": "", "b:1": "for one platform alone", "a:2": "ask for the digest of the image a:2",
	} {
		ref, err := parseImage(image)
		if err != nil {
			t.Fatal(err)
		}
		got, err := indexDigest(ctx, registry, image, ref)
		if want != "" {
			wantError(t, err, want)
		} else if err != nil || got != string(desc.Digest) {
			t.Errorf("%s has %s and the error %v, want %s", image, got, err, desc.Digest)
		}
	}
}

func TestChartArchive(t *testing.T) {
	ctx := context.Background()
	registry := ocimem.New()
	push := func(tag string, layers ...string) {
		t.Helper()
		var descs []ociregistry.Descriptor
		for i, l := range append([]string{"{}"}, layers...) {
			desc := blob(l)
			if i == 2 {
				desc.MediaType = "application/vnd.cncf.helm.chart.content.v1.tar+gzip"
			}
			if _, err := registry.PushBlob(ctx, "charts/a", desc, strings.NewReader(l)); err != nil {
				t.Fatal(err)
			}
			descs = append(descs, desc)
		}
		b, err := json.Marshal(map[string]any{
			"schemaVersion": 2, "mediaType": "application/vnd.oci.image.manifest.v1+json", "config": descs[0], "layers": descs[1:],
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := registry.PushManifest(ctx, "charts/a", tag, b, "application/vnd.oci.image.manifest.v1+json"); err != nil {
			t.Fatal(err)
		}
	}
	push("1", "the signature", "the chart")
	push("2", "an image")
	for tag, want := range map[string]string{"1": "", "2": "oci://example.com/charts/a:2 is no Helm chart", "3": "get oci://example.com/charts/a:3"} {
		url := "oci://example.com/charts/a:" + tag
		ref, err := parseImage(strings.TrimPrefix(url, "oci://"))
		if err != nil {
			t.Fatal(err)
		}
		r, err := chartArchive(ctx, registry, url, ref)
		if want != "" {
			wantError(t, err, want)
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if b, err := io.ReadAll(r); err != nil || string(b) != "the chart" {
			t.Errorf("the chart is %q with the error %v", b, err)
		}
	}
}

func TestParseImage(t *testing.T) {
	for image, want := range map[string]string{
		"busybox:1.28":               "registry-1.docker.io/library/busybox:1.28",
		"coredns/coredns:1.14.7":     "registry-1.docker.io/coredns/coredns:1.14.7",
		"docker.io/istio/pilot:1.30": "registry-1.docker.io/istio/pilot:1.30",
		"quay.io/jetstack/solver:v1": "quay.io/jetstack/solver:v1",
		"localhost:5000/a:1":         "localhost:5000/a:1",
	} {
		ref, err := parseImage(image)
		if err != nil || ref.String() != want {
			t.Errorf("%s is %s with the error %v, want %s", image, ref, err, want)
		}
	}
	_, err := parseImage("proxyv2")
	wantError(t, err, "the image proxyv2 has no tag")
}
