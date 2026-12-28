package convert

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	_ "embed"

	"cuelang.org/go/cue/format"
	"cuelang.org/go/cue/literal"
	"cuelang.org/go/mod/modfile"
	"sigs.k8s.io/yaml"
)

// languageVersion is the CUE version that the packages need.
const languageVersion = "v0.17.1"

// componentCUE is the part that is the same in every package.
//
//go:embed component.cue
var componentCUE string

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
		value expr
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
		fmt.Fprintf(b, "if %s {\n%s: %s\n}\n", v.cond, quote(k), v.value)
	default:
		b.WriteString(quote(k) + ": ")
		write(b, v, indent)
		b.WriteString("\n")
	}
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

// packageFiles returns the files of the CUE module, by path. The objects have
// their parameters in place.
func packageFiles(s Spec, objs objects, params []*parameter) (map[string][]byte, error) {
	files := map[string][]byte{}
	if s.SeparateCRDs {
		const kind = "CustomResourceDefinition"
		if len(objs[kind]) == 0 {
			return nil, errors.New("separateCRDs: upstream has no CRDs")
		}
		for name, o := range objs[kind] {
			if hasExpr(o) {
				return nil, fmt.Errorf("separateCRDs: a parameter changes the CRD %s, and only the other component has parameters", name)
			}
		}
		if err := componentFiles(files, s, crdsDir, objects{kind: objs[kind]}, nil); err != nil {
			return nil, err
		}
		objs = maps.Clone(objs)
		delete(objs, kind)
	}
	if err := componentFiles(files, s, "", objs, params); err != nil {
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
`, s.Module, languageVersion, s.Upstream.url(), s.Upstream.Version, s.Upstream.SHA256)
	f, err := modfile.Parse([]byte(mod), "module.cue")
	if err != nil {
		return nil, err
	}
	files["cue.mod/module.cue"], err = modfile.Format(f)
	return files, err
}

// componentFiles adds the files of one component, a CUE package in dir. An empty
// dir is the package of the module's own path.
func componentFiles(files map[string][]byte, s Spec, dir string, objs objects, params []*parameter) error {
	name, pkg := s.Name(), strings.ReplaceAll(s.Name(), "-", "_")
	if dir != "" {
		name, pkg = name+"-"+dir, dir
	}
	if err := checkFileNames(objs); err != nil {
		return err
	}

	// The CRDs stay plain YAML, since the large ones become megabytes of CUE.
	embeds := false
	resources := map[string]any{}
	for kind, name := range objs.all() {
		if resources[kind] == nil {
			resources[kind] = map[string]any{}
		}
		var v any = objs[kind][name]
		if kind == "CustomResourceDefinition" && !hasExpr(v) {
			b, err := yaml.Marshal(v)
			if err != nil {
				return err
			}
			files[crdsDir+"/"+name+".yaml"] = b
			embeds = true
			// CUE embeds a file by its path from the directory of the package.
			v = file(strings.TrimPrefix(crdsDir+"/"+name+".yaml", dir+"/"))
		}
		resources[kind].(map[string]any)[name] = v
	}

	config := map[string]any{"name": optional{"string", name}}
	values := map[string]any{}
	configValues := map[string]any{}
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
		ref := "_config.values" + selector(p.path)
		if p.required {
			set(configValues, p.path, mandatory{typ})
			set(values, p.path, expr(ref))
			continue
		}
		set(configValues, p.path, optional{typ, p.def})
		set(values, p.path, withDefault(ref, p.def))
	}
	w, err := workloads(objs)
	if err != nil {
		return err
	}
	if len(params) > 0 {
		config["values"] = configValues
	}
	if len(w) > 0 {
		config["workloads"] = w
	}

	body := fmt.Sprintf(`
// #Config has the parameters of the package. An upstream value that a comment
// names applies when nothing sets the parameter.
#Config: %s

#Component: {
	_name: %s
	_config: _
	_values: %s
	_resources: %s
}
`, source(config), withDefault("_config.name", name), source(values), source(resources))

	header := fmt.Sprintf("// Code generated by holospkg from %s; DO NOT EDIT.\n\n", s.Upstream.url())
	if embeds {
		header += "@extern(embed)\n\n"
	}
	header += "package " + pkg + "\n"
	if strings.Contains(body, "hex.Encode(sha256.") {
		header += "\nimport (\n\t\"crypto/sha256\"\n\t\"encoding/hex\"\n\t\"encoding/json\"\n)\n"
	}
	if files[path.Join(dir, "resources.gen.cue")], err = format.Source([]byte(header+body), format.Simplify()); err != nil {
		return fmt.Errorf("format %s: %w", path.Join(dir, "resources.gen.cue"), err)
	}
	files[path.Join(dir, "component.gen.cue")] = []byte("// Code generated by holospkg; DO NOT EDIT.\n\n" +
		strings.Replace(componentCUE, "package component", "package "+pkg, 1))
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
