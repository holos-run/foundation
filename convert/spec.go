package convert

import (
	"bytes"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

// specFile is the only file of a package that a person writes.
const specFile = "package.yaml"

// Spec is the content of a package.yaml.
type Spec struct {
	// Module is the CUE module path of the package, with its major version,
	// such as packages.holos.run/coredns@v0.
	Module   string   `yaml:"module"`
	Upstream Upstream `yaml:"upstream"`
	// Helm says how to render the upstream file. Without it, the upstream file
	// is a plain manifest.
	Helm *Helm `yaml:"helm"`
	// Patches change what upstream renders, by kind and then by name, or by
	// namespace/name for an object that has a namespace. A map is merged, and
	// any other value replaces upstream's.
	Patches map[string]map[string]map[string]any `yaml:"patches"`
	// Extra has objects that upstream leaves to the user, such as a Namespace.
	Extra []map[string]any `yaml:"extra"`
}

// Upstream is the file that a package is made from.
type Upstream struct {
	// URL may hold {version}, which stands for Version.
	URL     string `yaml:"url"`
	Version string `yaml:"version"`
	SHA256  string `yaml:"sha256"`
}

func (u Upstream) url() string {
	return strings.ReplaceAll(u.URL, "{version}", u.Version)
}

// Helm has the arguments of helm template.
type Helm struct {
	Release     string         `yaml:"release"`
	Namespace   string         `yaml:"namespace"`
	KubeVersion string         `yaml:"kubeVersion"`
	Values      map[string]any `yaml:"values"`
	// Parameters are the chart values that a site can set, by their path in
	// the values, such as service.clusterIP.
	Parameters map[string]Parameter `yaml:"parameters"`
}

// Parameter is a chart value that a site can set.
type Parameter struct {
	// Probe is a value that the chart accepts and that appears nowhere else.
	// The converter renders the chart with it to find the places where the
	// parameter lands. Empty means a word or a number that the converter makes.
	Probe any `yaml:"probe"`
}

// Name is the name of the package, the last element of its module path.
func (s Spec) Name() string {
	p, _, _ := strings.Cut(s.Module, "@")
	return path.Base(p)
}

func loadSpec(dir string) (Spec, error) {
	var s Spec
	name := filepath.Join(dir, specFile)
	b, err := os.ReadFile(name)
	if err != nil {
		return s, err
	}
	d := yaml.NewDecoder(bytes.NewReader(b))
	d.KnownFields(true)
	if err := d.Decode(&s); err != nil {
		return s, fmt.Errorf("%s: %w", name, err)
	}
	if !strings.Contains(s.Module, "@v") {
		return s, fmt.Errorf("%s: module %q has no major version, such as @v0", name, s.Module)
	}
	if s.Upstream.URL == "" || s.Upstream.Version == "" {
		return s, fmt.Errorf("%s: upstream needs a url and a version", name)
	}
	return s, nil
}

// pin returns the package.yaml in b with another upstream version and digest.
// It changes those two values alone, so comments and blank lines stay.
func pin(b []byte, version, sha256 string) ([]byte, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	upstream := field(doc.Content[0], "upstream")
	lines := strings.Split(string(b), "\n")
	for _, f := range []struct{ name, value string }{{"version", version}, {"sha256", sha256}} {
		n := field(upstream, f.name)
		if n == nil {
			return nil, fmt.Errorf("upstream has no %s", f.name)
		}
		v, err := yaml.Marshal(f.value)
		if err != nil {
			return nil, err
		}
		lines[n.Line-1] = lines[n.Line-1][:n.Column-1] + strings.TrimSpace(string(v))
	}
	return []byte(strings.Join(lines, "\n")), nil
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
