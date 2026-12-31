package convert

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"cuelang.org/go/mod/module"
	"go.yaml.in/yaml/v3"
	"golang.org/x/mod/semver"
	k8syaml "sigs.k8s.io/yaml"
)

// specFile is the only file of a package that a person writes.
const specFile = "package.yaml"

// Spec is the content of a package.yaml.
type Spec struct {
	// Module is the CUE module path of the package, with its major version,
	// such as packages.holos.run/coredns@v0.
	Module string `json:"module"`
	// Shape is the version of the shared module packages.holos.run/shape that the
	// package imports, such as v0.5.0.
	Shape    string   `json:"shape"`
	Upstream Upstream `json:"upstream"`
	// Helm says how to render the upstream file. Without it, the upstream file
	// is a plain manifest.
	Helm *Helm `json:"helm"`
	// Namespace is the namespace for the objects of a plain manifest that name none, and for
	// the service accounts in the subjects of their bindings.
	Namespace string `json:"namespace"`
	// Patches change what upstream renders, by kind, such as apps/v1/Deployment or
	// v1/Service, and then by name, or by namespace/name for an object that has a
	// namespace. A map is merged, and
	// any other value replaces upstream's. A list of {name: <name>, $patch: delete}
	// takes those items out of upstream's list, such as a container, and
	// {name: <name>, $patch: merge, ...} merges fields into one. A string may hold
	// {version}, which stands for the upstream version, such as in the name of an image.
	Patches map[string]map[string]map[string]any `json:"patches"`
	// Extra has objects that upstream leaves to the user, such as a Namespace.
	Extra []map[string]any `json:"extra"`
	// SeparateCRDs puts the CustomResourceDefinitions in a component of their
	// own, the CUE package crds of the module, so that a site can deploy them
	// before the rest. Its name is <package>-crds.
	SeparateCRDs bool `json:"separateCRDs"`
	// Webhooks lets a site set how the API server calls the admission webhooks.
	Webhooks *Webhooks `json:"webhooks"`
}

// Upstream is the file that a package is made from.
type Upstream struct {
	// URL may hold {version}, which stands for Version. For a chart in a registry it is
	// oci://<registry>/<repository>:{version}, and SHA256 is that of the chart's archive.
	URL     string `json:"url"`
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	// Files are more files of a plain manifest that has several, such as its CRDs. As with
	// a license, a person writes the digests of a new version.
	Files []File `json:"files"`
	// License is the license of the upstream project, and Notice is its NOTICE
	// file when it has one. They have digests of their own, since many charts do
	// not ship them. A new version whose license changed stops the conversion.
	License File  `json:"license"`
	Notice  *File `json:"notice"`
}

// File is a file to download. Its URL may hold {version} too.
type File struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
}

// expand returns the URL for the version.
func (u Upstream) expand(url string) string {
	return strings.ReplaceAll(url, "{version}", u.Version)
}

func (u Upstream) url() string { return u.expand(u.URL) }

// expandValues puts the upstream version in the patches and the Helm values.
func (s Spec) expandValues() {
	for _, byName := range s.Patches {
		for _, patch := range byName {
			s.Upstream.expandIn(patch)
		}
	}
	if s.Helm != nil {
		s.Upstream.expandIn(s.Helm.Values)
		for _, o := range s.Helm.Options {
			s.Upstream.expandIn(o.Values)
		}
	}
}

func (u Upstream) expandIn(v any) any {
	switch v := v.(type) {
	case map[string]any:
		for k, x := range v {
			v[k] = u.expandIn(x)
		}
	case []any:
		for i, x := range v {
			v[i] = u.expandIn(x)
		}
	case string:
		return u.expand(v)
	}
	return v
}

// Helm has the arguments of helm template.
type Helm struct {
	Release     string `json:"release"`
	Namespace   string `json:"namespace"`
	KubeVersion string `json:"kubeVersion"`
	// Values may hold {version} in a string, which stands for the upstream version.
	Values map[string]any `json:"values"`
	// Parameters are the chart values that a site can set, by their path in
	// the values, such as service.clusterIP.
	Parameters map[string]Parameter `json:"parameters"`
	// Options are sets of values that a site can turn on, by a name of our own.
	Options map[string]Option `json:"options"`
}

// hasParameters reports whether a site can set a chart value, with an option or without.
func (h *Helm) hasParameters() bool {
	if h == nil {
		return false
	}
	for _, o := range h.Options {
		if len(o.Parameters) > 0 {
			return true
		}
	}
	return len(h.Parameters) > 0
}

// Parameter is a chart value that a site can set. The package puts it where the
// chart puts it, and nothing more. So a value that a template compares with
// something, such as a Service type, cannot be a parameter: the converter sees
// only what the chart does with the probe. Fix it in the values instead.
type Parameter struct {
	// Probe is a value that the chart accepts and that appears nowhere else.
	// The converter renders the chart with it to find the places where the
	// parameter lands. Empty means a word or a number that the converter makes.
	Probe any `json:"probe"`
	// Required means that only the site knows the value. The package then has no
	// default, and does not render without the parameter. The value in Values is
	// an example, which holospkg renders the package with.
	Required bool `json:"required"`
	// Pattern is a regular expression that a string has to match. The package
	// does not run the checks of the chart, so a value that the chart refuses
	// passes without one.
	Pattern string `json:"pattern"`
}

// Name is the name of the package, the last element of its module path.
func (s Spec) Name() string {
	p, _, _ := strings.Cut(s.Module, "@")
	return path.Base(p)
}

// minShape is the first version of the shared module. The older ones have another module path.
const minShape = "v0.5.0"

// shape returns the version of the shared module that the package imports.
func (s Spec) shape() (module.Version, error) {
	if s.Shape == "" {
		return module.Version{}, fmt.Errorf("it needs the version of %s that the package imports, such as %s", shapeModule, minShape)
	}
	if semver.IsValid(s.Shape) && semver.Compare(s.Shape, minShape) < 0 {
		return module.Version{}, fmt.Errorf("%s is too old: the converter needs %s or later", s.Shape, minShape)
	}
	return module.NewVersion(shapeModule+"@"+semver.Major(s.Shape), s.Shape)
}

func loadSpec(dir string) (Spec, error) {
	var s Spec
	name := filepath.Join(dir, specFile)
	b, err := os.ReadFile(name)
	if err != nil {
		return s, err
	}
	// Read the file as Helm and Kubernetes read YAML, where off is a bool and a
	// date is a string.
	useNumber := func(d *json.Decoder) *json.Decoder { d.UseNumber(); return d }
	if err := k8syaml.UnmarshalStrict(b, &s, useNumber); err != nil {
		return s, fmt.Errorf("%s: %w", name, err)
	}
	if !strings.Contains(s.Module, "@v") {
		return s, fmt.Errorf("%s: module %q has no major version, such as @v0", name, s.Module)
	}
	if _, err := s.shape(); err != nil {
		return s, fmt.Errorf("%s: shape: %w", name, err)
	}
	if s.Upstream.URL == "" || s.Upstream.Version == "" {
		return s, fmt.Errorf("%s: upstream needs a url and a version", name)
	}
	if s.Upstream.License.URL == "" {
		return s, fmt.Errorf("%s: upstream needs a license with a url, since a package has its upstream's license", name)
	}
	if s.Helm != nil && (len(s.Upstream.Files) > 0 || s.Namespace != "") {
		return s, fmt.Errorf("%s: upstream.files and namespace are for a plain manifest, and not for a chart", name)
	}
	if s.Helm != nil {
		if s.Helm.Values, err = normalize(s.Helm.Values); err != nil {
			return s, fmt.Errorf("%s: values: %w", name, err)
		}
	}
	return s, nil
}

// examples returns the config that the package does not render without: the
// required parameters, with the values that package.yaml has for them.
func (s Spec) examples() map[string]any {
	values := map[string]any{}
	if s.Helm != nil {
		for path, p := range s.Helm.Parameters {
			if p.Required {
				set(values, path, lookup(s.Helm.Values, path))
			}
		}
	}
	if len(values) == 0 {
		return nil
	}
	return map[string]any{"values": values}
}

// pin returns the package.yaml in b with another upstream version and digest.
// It changes those two values alone, so comments and blank lines stay.
func pin(b []byte, version, sha256 string) ([]byte, error) {
	upstream, err := upstreamNode(b)
	if err != nil {
		return nil, err
	}
	if upstream.Style&yaml.FlowStyle != 0 {
		return nil, errors.New("upstream is on one line: write each field on a line of its own")
	}
	lines := strings.Split(string(b), "\n")
	v := field(upstream, "version")
	lines[v.Line-1] = setValue(lines[v.Line-1], v, version)
	if d := field(upstream, "sha256"); d != nil {
		lines[d.Line-1] = setValue(lines[d.Line-1], d, sha256)
	} else {
		indent := strings.Repeat(" ", upstream.Column-1)
		lines = slices.Insert(lines, v.Line, indent+"sha256: "+scalar(sha256))
	}

	out := []byte(strings.Join(lines, "\n"))
	got, err := upstreamNode(out)
	if err != nil {
		return nil, err
	}
	for name, want := range map[string]string{"version": version, "sha256": sha256} {
		if n := field(got, name); n == nil || n.Value != want {
			return nil, fmt.Errorf("cannot set %s to %s: do it by hand", name, want)
		}
	}
	return out, nil
}

// setValue returns the line with another value for the field whose value is n.
func setValue(line string, n *yaml.Node, value string) string {
	key, _, _ := strings.Cut(line, ":")
	line = key + ": " + scalar(value)
	if n.LineComment != "" {
		line += " " + n.LineComment
	}
	return line
}

// scalar returns the string as YAML, with quotes when it needs them.
func scalar(s string) string {
	b, err := yaml.Marshal(s)
	if err != nil {
		panic(err) // a string always marshals
	}
	return strings.TrimSpace(string(b))
}

func upstreamNode(b []byte) (*yaml.Node, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	if len(doc.Content) > 0 {
		if n := field(doc.Content[0], "upstream"); field(n, "version") != nil {
			return n, nil
		}
	}
	return nil, errors.New("upstream has no version")
}

func field(n *yaml.Node, name string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == name {
			return n.Content[i+1]
		}
	}
	return nil
}
