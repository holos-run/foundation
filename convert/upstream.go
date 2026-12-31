package convert

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"cuelabs.dev/go/oci/ociregistry"
	"cuelabs.dev/go/oci/ociregistry/ociauth"
	"cuelabs.dev/go/oci/ociregistry/ociclient"
	"cuelabs.dev/go/oci/ociregistry/ociref"
	"helm.sh/helm/v4/pkg/action"
	"helm.sh/helm/v4/pkg/chart/common"
	"helm.sh/helm/v4/pkg/chart/v2/loader"
	release "helm.sh/helm/v4/pkg/release/v1"
	"sigs.k8s.io/yaml"
)

// maxUpstream limits the size of an upstream file.
const maxUpstream = 64 << 20

// fetch downloads an upstream file and refuses one that does not have the
// digest that the package names. The URL starts with https://, or with oci:// for a
// chart in a registry.
func fetch(ctx context.Context, url, digest string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	open := openURL
	if strings.HasPrefix(url, "oci://") {
		open = openChart
	}
	r, err := open(ctx, url)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, maxUpstream+1))
	if err != nil {
		return nil, fmt.Errorf("get %s: %w", url, err)
	}
	if len(b) > maxUpstream {
		return nil, fmt.Errorf("get %s: larger than %d bytes", url, maxUpstream)
	}
	got := fmt.Sprintf("%x", sha256.Sum256(b))
	if digest == "" {
		return nil, fmt.Errorf("no digest given for %s: its SHA-256 is %s, so check it and give it", url, got)
	}
	if got != strings.ToLower(digest) {
		return nil, fmt.Errorf("%s has SHA-256 %s, want %s", url, got, digest)
	}
	return b, nil
}

func openURL(ctx context.Context, url string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("get %s: %s", url, resp.Status)
	}
	return resp.Body, nil
}

// openChart opens the archive of a Helm chart, oci://<registry>/<repository>:<version>.
func openChart(ctx context.Context, url string) (io.ReadCloser, error) {
	ref, err := parseImage(strings.TrimPrefix(url, "oci://"))
	if err != nil {
		return nil, err
	}
	registry, err := ociclient.New(ref.Host, &ociclient.Options{Transport: ociauth.NewStdTransport(ociauth.StdTransportParams{})})
	if err != nil {
		return nil, err
	}
	return chartArchive(ctx, registry, url, ref)
}

func chartArchive(ctx context.Context, registry ociregistry.Interface, url string, ref ociref.Reference) (io.ReadCloser, error) {
	r, err := registry.GetTag(ctx, ref.Repository, ref.Tag)
	if err != nil {
		return nil, fmt.Errorf("get %s: %w", url, err)
	}
	defer r.Close()
	var manifest struct {
		Layers []ociregistry.Descriptor `json:"layers"`
	}
	if err := json.NewDecoder(io.LimitReader(r, maxUpstream)).Decode(&manifest); err != nil {
		return nil, fmt.Errorf("get %s: %w", url, err)
	}
	for _, l := range manifest.Layers {
		// A chart can have a second layer, with its signature.
		if l.MediaType == "application/vnd.cncf.helm.chart.content.v1.tar+gzip" {
			return registry.GetBlob(ctx, ref.Repository, l.Digest)
		}
	}
	return nil, fmt.Errorf("%s is no Helm chart", url)
}

// fetch downloads the upstream file, with the other files of a plain manifest behind it.
func (u Upstream) fetch(ctx context.Context) ([]byte, error) {
	b, err := fetch(ctx, u.url(), u.SHA256)
	if err != nil {
		return nil, err
	}
	for _, f := range u.Files {
		more, err := fetch(ctx, u.expand(f.URL), f.SHA256)
		if err != nil {
			return nil, err
		}
		b = slices.Concat(b, []byte("\n---\n"), more)
	}
	return b, nil
}

// render returns the objects of the upstream file, and the names of the Helm hooks, which
// are not among the objects. Each object that Helm would manage says that Holos does.
func render(ctx context.Context, h *Helm, upstream []byte, values map[string]any) (objects, []string, error) {
	objs, hooks, err := renderChart(ctx, h, upstream, values)
	if err != nil {
		return nil, nil, err
	}
	return objs, hooks, objs.setManagedBy()
}

// managedBy is the label with the name of the tool that manages an object.
const managedBy = "app.kubernetes.io/managed-by"

// setManagedBy changes the value Helm of the label to Holos, on the objects and in what
// they make objects from, such as a pod template. It refuses that value
// anywhere else, since a selector would select nothing after the change. It does not look into a text, such as a flag.
func (objs objects) setManagedBy() error {
	var errs []error
	var walk func(at, field string, v any)
	walk = func(at, field string, v any) {
		switch v := v.(type) {
		case map[string]any:
			// Istio has a selector with the field labels, workloadSelector.
			isLabels := field == "labels" && !strings.HasSuffix(strings.ToLower(strings.TrimSuffix(at, ".labels")), "selector")
			values, _ := v["values"].([]any)
			switch {
			case v[managedBy] == "Helm" && isLabels:
				v[managedBy] = "Holos"
			case v[managedBy] == "Helm", v["key"] == managedBy && slices.Contains(values, any("Helm")):
				errs = append(errs, fmt.Errorf("%s has the label %s with the value Helm where it can be a selector, and the package changes that label to Holos", at, managedBy))
			}
			for _, k := range slices.Sorted(maps.Keys(v)) {
				walk(at+"."+k, k, v[k])
			}
		case []any:
			for i, x := range v {
				walk(fmt.Sprintf("%s[%d]", at, i), "", x)
			}
		}
	}
	for kind, name := range objs.all() {
		walk(kind+" "+name, "", objs[kind][name])
	}
	return errors.Join(errs...)
}

func renderChart(ctx context.Context, h *Helm, upstream []byte, values map[string]any) (objects, []string, error) {
	if h == nil {
		objs, err := parseObjects(upstream)
		return objs, nil, err
	}
	// Load the chart each time, since a template can change the values.
	chart, err := loader.LoadArchive(bytes.NewReader(upstream))
	if err != nil {
		return nil, nil, err
	}
	// Read the values from YAML, as helm does, so that a template sees the
	// same types.
	b, err := yaml.Marshal(values)
	if err != nil {
		return nil, nil, err
	}
	vals, err := loader.LoadValues(bytes.NewReader(b))
	if err != nil {
		return nil, nil, err
	}

	// These are the settings of helm template --include-crds.
	install := action.NewInstall(action.NewConfiguration())
	install.DryRunStrategy = action.DryRunClient
	install.ReleaseName = h.Release
	install.Namespace = h.Namespace
	install.Replace = true
	install.IncludeCRDs = true
	if install.KubeVersion, err = common.ParseKubeVersion(h.KubeVersion); err != nil {
		return nil, nil, fmt.Errorf("kubeVersion %q: %w", h.KubeVersion, err)
	}
	r, err := install.RunWithContext(ctx, chart, vals)
	if err != nil {
		return nil, nil, fmt.Errorf("helm: %w", err)
	}
	rel, ok := r.(*release.Release)
	if !ok {
		return nil, nil, fmt.Errorf("helm: unexpected release type %T", r)
	}
	var hooks []string
	for _, hook := range rel.Hooks {
		o, err := parseObject([]byte(hook.Manifest))
		if err != nil {
			return nil, nil, fmt.Errorf("the hook %s: %w", hook.Path, err)
		}
		kind, name, err := objectKeys(o)
		if err != nil {
			return nil, nil, fmt.Errorf("the hook %s: %w", hook.Path, err)
		}
		hooks = append(hooks, kind+" "+name)
	}
	objs, err := parseObjects([]byte(rel.Manifest))
	return objs, hooks, err
}

// renderUpstream renders the upstream file with the values of the package. It
// refuses a render that differs from run to run, as when a chart makes keys,
// since every customer would get the same key.
func renderUpstream(ctx context.Context, h *Helm, upstream []byte) (objects, []string, error) {
	var values map[string]any
	if h != nil {
		values = h.Values
	}
	objs, hooks, err := render(ctx, h, upstream, values)
	if err != nil {
		return nil, nil, err
	}
	again, _, err := render(ctx, h, upstream, values)
	if err != nil {
		return nil, nil, err
	}
	var errs []error
	for _, d := range diff(objs, again, nil) {
		errs = append(errs, fmt.Errorf("%s is not the same in two renders, as when a chart makes a key", d))
	}
	return objs, hooks, errors.Join(errs...)
}

// refuseSecrets refuses a Secret with content, which would be the same for
// every customer.
func refuseSecrets(objs objects) error {
	var errs []error
	for name, o := range objs["v1/Secret"] {
		data, _ := o["data"].(map[string]any)
		stringData, _ := o["stringData"].(map[string]any)
		if len(data)+len(stringData) > 0 {
			errs = append(errs, fmt.Errorf("v1/Secret %s has content, which would be the same for every customer", name))
		}
	}
	return errors.Join(errs...)
}
