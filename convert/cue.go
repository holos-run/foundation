package convert

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"reflect"
	"slices"
	"strings"

	"cuelang.org/go/cue/format"
	"cuelang.org/go/cue/literal"
	"cuelang.org/go/mod/modfile"
	"sigs.k8s.io/yaml"
)

// languageVersion is the CUE version that the packages need.
const languageVersion = "v0.17.1"

// componentCUE is the part that is the same in every package. The names with an underscore
// are the ones that resources.gen.cue uses.
const componentCUE = `package component

import "packages.holos.run/package:shape"

#Component: {
	shape.#Component
	config: #Config
	parts: {name: _name, #Schema: #Config, resources: _resources}

	_config: config
	_name:   string
	_resources: [string]: [string]: {...}
}

_#ContainerResources: shape.#ContainerResources
`

// These stand in a tree of values for something that is not a plain value.
type (
	// expr is a CUE expression.
	expr string
	// file is the path of a YAML file in the package that has the value.
	file string
	// optional is an optional field of #Config, with upstream's value for the
	// comment.
	optional struct {
		typ string
		def any
	}
	// required is a field of #Config that is always there.
	required struct {
		typ string
		def any
	}
	// mandatory is a field of #Config that a site has to set.
	mandatory struct{ typ string }
	// conditional is a field that is there when cond is true.
	conditional struct {
		cond  string
		value any
	}
)

func quote(s string) string { return literal.String.Quote(s) }

// source returns the CUE source of a value.
func source(v any) string {
	var b strings.Builder
	write(&b, v, 0)
	return b.String()
}

func write(b *strings.Builder, v any, indent int) {
	switch v := v.(type) {
	case expr:
		b.WriteString(string(v))
	case choice:
		fmt.Fprintf(b, "[if %s {", optionRef(v.option))
		write(b, v.then, indent)
		b.WriteString("}, ")
		write(b, v.els, indent)
		b.WriteString("][0]")
	case listItem:
		fmt.Fprintf(b, "if %s {", v.cond)
		write(b, v.value, indent)
		b.WriteString("}")
	case file:
		fmt.Fprintf(b, "_ @embed(file=%s)", quote(string(v)))
	case map[string]map[string]any: // the objects of a kind
		m := map[string]any{}
		for k, x := range v {
			m[k] = x
		}
		write(b, m, indent)
	case map[string]any:
		if len(v) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteString("{\n")
		for _, k := range slices.Sorted(maps.Keys(v)) {
			writeField(b, k, v[k], indent+1)
		}
		b.WriteString("}")
	case []any:
		b.WriteString("[")
		for i, x := range v {
			if i > 0 {
				b.WriteString(", ")
			}
			write(b, x, indent)
		}
		b.WriteString("]")
	case string:
		b.WriteString(literal.String.WithOptionalTabIndent(indent).Quote(v))
	default: // a number, a bool or null
		j, err := json.Marshal(v)
		if err != nil {
			panic(err) // the values come from JSON
		}
		b.Write(j)
	}
}

func writeField(b *strings.Builder, k string, v any, indent int) {
	switch v := v.(type) {
	case optional:
		writeDefault(b, v.def)
		fmt.Fprintf(b, "%s?: %s\n", quote(k), v.typ)
	case required:
		writeDefault(b, v.def)
		fmt.Fprintf(b, "%s: %s\n", quote(k), v.typ)
	case mandatory:
		fmt.Fprintf(b, "// Only the site knows it, so it has no default.\n%s!: %s\n", quote(k), v.typ)
	case conditional:
		writeIf(b, v.cond, k, v.value, indent)
	case fieldChoice:
		writeIf(b, optionRef(v.option), k, v.then, indent)
		writeIf(b, "!"+optionRef(v.option), k, v.els, indent)
	case described:
		for line := range strings.Lines(strings.TrimSpace(v.description)) {
			b.WriteString("// " + strings.TrimSpace(line) + "\n")
		}
		fmt.Fprintf(b, "%s?: %s\n", quote(k), v.typ)
	default:
		b.WriteString(quote(k) + ": ")
		write(b, v, indent)
		b.WriteString("\n")
	}
}

// writeIf writes a field that is there when cond is true.
func writeIf(b *strings.Builder, cond, k string, v any, indent int) {
	if v == (absent{}) {
		return
	}
	fmt.Fprintf(b, "if %s {\n", cond)
	writeField(b, k, v, indent+1)
	b.WriteString("}\n")
}

func writeDefault(b *strings.Builder, def any) {
	if def == nil {
		return
	}
	if e, ok := def.(expr); ok {
		fmt.Fprintf(b, "// Upstream: %s\n", e)
		return
	}
	if j, err := json.Marshal(def); err == nil {
		fmt.Fprintf(b, "// Upstream: %s\n", j)
	}
}

// crdsDir is the directory of the CRDs. It is also the CUE package of their
// component, when they have one of their own.
const crdsDir = "crds"

// packageFiles returns the files of the CUE module, by path. The objects of the variants
// have their parameters in place.
func packageFiles(s Spec, vs []*variant, params []*parameter) (map[string][]byte, error) {
	files := map[string][]byte{}
	if s.SeparateCRDs {
		crds, _ := vs[0].objs.splitCRDs()
		if len(crds) == 0 {
			return nil, errors.New("separateCRDs: upstream has no CRDs")
		}
		for kind, name := range crds.all() {
			if hasExpr(crds[kind][name]) {
				return nil, fmt.Errorf("separateCRDs: a parameter changes the CRD %s, and only the other component has parameters", name)
			}
		}
		if err := componentFiles(files, s, crdsDir, []*variant{{objs: crds}}, nil); err != nil {
			return nil, err
		}
		rest := make([]*variant, len(vs))
		for i, v := range vs {
			w := *v
			var same objects
			if same, w.objs = v.objs.splitCRDs(); !reflect.DeepEqual(same, crds) {
				return nil, v.error(errors.New("separateCRDs: the CRDs change, and only the other component has options"))
			}
			rest[i] = &w
		}
		vs = rest
	}
	if err := componentFiles(files, s, "", vs, params); err != nil {
		return nil, err
	}

	shape, err := s.shape()
	if err != nil {
		return nil, err
	}
	// The custom block lets a tool read the upstream version without the
	// rest of the module.
	mod := fmt.Sprintf(`module: %q
language: version: %q
source: kind: "self"
custom: "holos.run/package@v0": upstream: {
	url:     %q
	version: %q
	sha256:  %q
}
deps: %q: v: %q
`, s.Module, languageVersion, s.Upstream.url(), s.Upstream.Version, s.Upstream.SHA256, shape.Path(), shape.Version())
	f, err := modfile.Parse([]byte(mod), "module.cue")
	if err != nil {
		return nil, err
	}
	files["cue.mod/module.cue"], err = modfile.Format(f)
	return files, err
}

// componentFiles adds the files of one component, a CUE package in dir. An empty
// dir is the package of the module's own path.
func componentFiles(files map[string][]byte, s Spec, dir string, vs []*variant, params []*parameter) error {
	name, pkg := s.Name(), strings.ReplaceAll(s.Name(), "-", "_")
	if dir != "" {
		name, pkg = name+"-"+dir, dir
	}
	// The CRDs stay plain YAML, since the large ones become megabytes of CUE.
	embeds := false
	workloadConfig := map[string]any{}
	trees := make([]branch, len(vs))
	for i, v := range vs {
		w, err := workloads(v.objs)
		if err != nil {
			return v.error(err)
		}
		fill(workloadConfig, w)
		resources := map[string]any{}
		for kind, name := range v.objs.all() {
			if resources[kind] == nil {
				resources[kind] = map[string]any{}
			}
			var o any = v.objs[kind][name]
			if isCRD(kind) && !hasExpr(o) {
				b, err := yaml.Marshal(o)
				if err != nil {
					return err
				}
				crd := crdsDir + "/" + name + ".yaml"
				if old, ok := files[crd]; ok && !bytes.Equal(old, b) {
					return v.error(fmt.Errorf("the CRD %s changes, which a package cannot follow", name))
				}
				files[crd] = b
				embeds = true
				// CUE embeds a file by its path from the directory of the package.
				o = file(strings.TrimPrefix(crd, dir+"/"))
			}
			resources[kind].(map[string]any)[name] = o
		}
		trees[i] = branch{v.on, resources}
	}
	var options []string
	if s.Helm != nil && dir == "" {
		options = slices.Sorted(maps.Keys(s.Helm.Options))
	}
	resources := join(trees, options)

	config := map[string]any{"name": optional{"string", name}}
	values := map[string]any{}
	configValues := map[string]any{}
	optionConfig := map[string]map[string]any{} // the parameters of each option that has some
	for _, p := range params {
		typ := "string"
		if _, ok := p.def.(string); !ok {
			typ = "int"
		} else if p.embedded {
			// The text around it can be JSON or a config file, where these
			// characters would need an escape.
			typ = `=~#"^[^"\\\n]*$"#`
		}
		if p.pattern != "" {
			typ += " & =~" + quote(p.pattern)
		}
		if p.option != "" {
			if optionConfig[p.option] == nil {
				optionConfig[p.option] = map[string]any{}
			}
			set(optionConfig[p.option], p.path, mandatory{typ})
			continue
		}
		ref := "_config.values" + selector(p.path)
		if p.required {
			set(configValues, p.path, mandatory{typ})
			set(values, p.path, expr(ref))
			continue
		}
		set(configValues, p.path, optional{typ, p.def})
		set(values, p.path, withDefault(ref, p.def))
	}
	if len(configValues) > 0 {
		config["values"] = configValues
	}
	if len(workloadConfig) > 0 {
		config["workloads"] = workloadConfig
	}
	optionValues := ""
	if len(options) > 0 {
		on, about := map[string]any{}, map[string]any{}
		for _, o := range options {
			on[o] = withDefault("_config.options"+selector(o), false)
			about[o] = described{"bool", s.Helm.Options[o].Description}
			if optionConfig[o] != nil {
				on[o] = expr("[if _config.options" + selector(o) + " != _|_ {true}, false][0]")
				about[o] = described{source(optionConfig[o]), s.Helm.Options[o].Description}
			}
		}
		config["options"] = about
		optionValues = "\t_options: " + source(on) + "\n"
	}

	webhookFields, argoCD := "", ""
	if s.Webhooks != nil && dir == "" {
		config["webhooks"] = s.Webhooks.config()
		webhookFields = s.Webhooks.fields()
		argoCD = s.Webhooks.argoCD(vs[0].objs)
	}

	body := fmt.Sprintf(`
// #Config has the parameters of the package. An upstream value that a comment
// names applies when nothing sets the parameter.
#Config: %s

#Component: {
	_name: %s
	_config: _
	_values: %s
%s%s	_resources: %s
}
`, source(config), withDefault("_config.name", name), source(values), optionValues, webhookFields, source(resources))

	header := fmt.Sprintf("// Code generated by holospkg from %s; DO NOT EDIT.\n\n", s.Upstream.url())
	if embeds {
		header += "@extern(embed)\n\n"
	}
	header += "package " + pkg + "\n"
	if strings.Contains(body, "hex.Encode(sha256.") {
		header += "\nimport (\n\t\"crypto/sha256\"\n\t\"encoding/hex\"\n\t\"encoding/json\"\n)\n"
	}
	if strings.Contains(webhookFields, "strings.") {
		header += "\nimport \"strings\"\n"
	}
	var err error
	if files[path.Join(dir, "resources.gen.cue")], err = format.Source([]byte(header+body), format.Simplify()); err != nil {
		return fmt.Errorf("format %s: %w", path.Join(dir, "resources.gen.cue"), err)
	}
	component := strings.Replace(componentCUE, "package component", "package "+pkg, 1)
	component = strings.Replace(component, "\n\t_config: config\n", argoCD+"\n\t_config: config\n", 1)
	files[path.Join(dir, "component.gen.cue")] = []byte("// Code generated by holospkg; DO NOT EDIT.\n\n" + component)
	return nil
}

func hasExpr(v any) bool {
	switch v := v.(type) {
	case expr:
		return true
	case map[string]any:
		for _, x := range v {
			if hasExpr(x) {
				return true
			}
		}
	case []any:
		return slices.ContainsFunc(v, hasExpr)
	}
	return false
}
