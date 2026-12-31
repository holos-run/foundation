package convert

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"cuelang.org/go/cue/ast"
)

// parameter is a chart value that a site can set, while the converter looks
// for the places where it lands.
type parameter struct {
	path   string // in the chart's values, such as service.clusterIP
	option string // that the parameter belongs to, or empty
	def    any    // the value of the package, or else of the chart
	probe  any
	ref    string // CUE expression for the value in the package
	// required means that the package has no default. def is then an example.
	required bool
	pattern  string // that a string has to match, or empty
	hits     int
	// embedded means that the parameter is a part of a longer text.
	embedded bool
	// inConfigMap means that the parameter changes a ConfigMap, and so the
	// checksum of it that a chart puts on pods.
	inConfigMap bool
}

func newParameters(h *Helm, defaults map[string]any) ([]*parameter, error) {
	if h == nil {
		return nil, nil
	}
	var params []*parameter
	for _, path := range slices.Sorted(maps.Keys(h.Parameters)) {
		def := lookup(h.Values, path)
		if def == nil {
			def = lookup(defaults, path)
		}
		p := h.Parameters[path]
		if p.Required && lookup(h.Values, path) == nil {
			return nil, fmt.Errorf("parameter %s: it is required, so give an example in the values", path)
		}
		params = append(params, &parameter{path: path, def: def, probe: p.Probe, ref: "_values" + selector(path),
			required: p.Required, pattern: p.Pattern})
	}
	for _, name := range slices.Sorted(maps.Keys(h.Options)) {
		o := h.Options[name]
		values, err := normalize(o.Values)
		if err != nil {
			return nil, err
		}
		for _, path := range slices.Sorted(maps.Keys(o.Parameters)) {
			params = append(params, &parameter{path: path, option: name, def: lookup(values, path), probe: o.Parameters[path].Probe,
				ref: "_config.options" + selector(name) + selector(path), required: true, pattern: o.Parameters[path].Pattern})
		}
	}
	for i, p := range params {
		path, def := p.path, p.def
		switch def.(type) {
		case string:
			// The capital shows a template that changes the case.
			if p.probe == nil {
				p.probe = fmt.Sprintf("holosProbe%02d", i)
			}
			if _, ok := p.probe.(string); !ok {
				return nil, fmt.Errorf("parameter %s: the probe %v is not a string", path, p.probe)
			}
		case int64:
			if p.probe == nil {
				p.probe = json.Number(fmt.Sprint(61700 + i))
			}
			n, ok := p.probe.(json.Number)
			if !ok {
				return nil, fmt.Errorf("parameter %s: the probe %v is not an integer", path, p.probe)
			}
			var err error
			if p.probe, err = n.Int64(); err != nil {
				return nil, fmt.Errorf("parameter %s: the probe %v is not an integer", path, n)
			}
		case nil:
			return nil, fmt.Errorf("parameter %s: neither the package nor the chart has a value for it", path)
		default:
			return nil, fmt.Errorf("parameter %s: it is a %T, and only a string or an integer can be a parameter", path, def)
		}
		if _, ok := def.(string); p.pattern != "" && !ok {
			return nil, fmt.Errorf("parameter %s: it has a pattern, and it is not a string", path)
		}
	}
	return params, nil
}

func lookup(values map[string]any, path string) any {
	var v any = values
	for _, k := range strings.Split(path, ".") {
		m, ok := v.(map[string]any)
		if !ok {
			return nil
		}
		v = m[k]
	}
	return v
}

func set(values map[string]any, path string, v any) {
	keys := strings.Split(path, ".")
	last := len(keys) - 1
	for _, k := range keys[:last] {
		next, ok := values[k].(map[string]any)
		if !ok {
			next = map[string]any{}
			values[k] = next
		}
		values = next
	}
	values[keys[last]] = v
}

// selector returns the CUE selectors for a path in the chart's values.
func selector(path string) string {
	var b strings.Builder
	for _, k := range strings.Split(path, ".") {
		if ast.IsValidIdent(k) {
			b.WriteString("." + k)
		} else {
			b.WriteString("[" + quote(k) + "]")
		}
	}
	return b.String()
}

// finder puts the parameters in the objects.
type finder struct {
	params    []*parameter
	checksums map[string]string // checksum in the probe's render: the default one
	errs      []error
}

// find replaces each value in objs that comes from a parameter by a CUE
// expression. probe has the same objects, rendered with the probes. It is an
// error when a parameter changes anything that no expression can follow.
func (f *finder) find(objs, probe objects) error {
	f.checksums = map[string]string{}
	// Do the ConfigMaps first, since the checksums on pods depend on them.
	for _, configMaps := range []bool{true, false} {
		for kind, name := range objs.all() {
			if (kind == "v1/ConfigMap") != configMaps {
				continue
			}
			before := make([]int, len(f.params))
			for i, p := range f.params {
				before[i] = p.hits
			}
			if probe[kind][name] == nil {
				f.fail(kind+" "+name, "disappears")
				continue
			}
			objs[kind][name] = f.walk(kind+" "+name, objs[kind][name], probe[kind][name]).(map[string]any)
			for i, p := range f.params {
				p.inConfigMap = p.inConfigMap || configMaps && p.hits > before[i]
			}
		}
	}
	for kind, name := range probe.all() {
		if objs[kind][name] == nil {
			f.fail(kind+" "+name, "appears")
		}
	}
	return errors.Join(f.errs...)
}

// checkParameters refuses a parameter that changes nothing in any variant.
func checkParameters(params []*parameter) error {
	var errs []error
	for _, p := range params {
		if p.hits == 0 {
			errs = append(errs, fmt.Errorf("parameter %s changes nothing", p.path))
		}
	}
	return errors.Join(errs...)
}

func (f *finder) fail(at, what string) {
	f.errs = append(f.errs, fmt.Errorf("%s %s when the parameters change, which a package cannot follow: fix one of them in the values", at, what))
}

func (f *finder) walk(at string, base, probe any) any {
	if reflect.DeepEqual(base, probe) {
		return base
	}
	switch b := base.(type) {
	case map[string]any:
		p, ok := probe.(map[string]any)
		if !ok || !slices.Equal(slices.Sorted(maps.Keys(b)), slices.Sorted(maps.Keys(p))) {
			f.fail(at, "gets other fields")
			return base
		}
		for _, k := range slices.Sorted(maps.Keys(b)) {
			b[k] = f.walk(at+"."+k, b[k], p[k])
		}
		return b
	case []any:
		p, ok := probe.([]any)
		if !ok || len(b) != len(p) {
			f.fail(at, "gets another length")
			return base
		}
		for i := range b {
			b[i] = f.walk(fmt.Sprintf("%s[%d]", at, i), b[i], p[i])
		}
		return b
	case string:
		if p, ok := probe.(string); ok {
			if e, ok := f.text(b, p); ok {
				return e
			}
			if e, ok := f.checksum(b, p); ok {
				return e
			}
		}
	case int64:
		for _, p := range f.params {
			if fmt.Sprint(p.probe) == fmt.Sprint(probe) && fmt.Sprint(p.def) == fmt.Sprint(b) {
				p.hits++
				return expr(p.ref)
			}
		}
	}
	f.fail(at, "gets a value that is not a parameter")
	return base
}

// text returns the expression for a string that holds one or more parameters.
func (f *finder) text(base, probe string) (expr, bool) {
	var def, out strings.Builder
	var hits []*parameter
	for rest := probe; rest != ""; {
		// The next probe in the string, and the longest one if two start there.
		var next *parameter
		at, size := len(rest), 0
		for _, p := range f.params {
			s := fmt.Sprint(p.probe)
			if i := strings.Index(rest, s); i >= 0 && (i < at || i == at && len(s) > size) {
				next, at, size = p, i, len(s)
			}
		}
		def.WriteString(rest[:at])
		quoted := quote(rest[:at])
		out.WriteString(quoted[1 : len(quoted)-1])
		if next == nil {
			break
		}
		def.WriteString(fmt.Sprint(next.def))
		out.WriteString(`\(` + next.ref + `)`)
		hits = append(hits, next)
		rest = rest[at+size:]
	}
	if len(hits) == 0 || def.String() != base {
		return "", false
	}
	for _, p := range hits {
		p.hits++
	}
	if _, ok := hits[0].def.(string); ok && probe == hits[0].probe {
		return expr(hits[0].ref), true
	}
	for _, p := range hits {
		p.embedded = true
	}
	return expr(`"` + out.String() + `"`), true
}

var sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)

func isChecksum(s string) bool { return sha256Hex.MatchString(s) }

// checksum returns the expression for the checksum of a ConfigMap, which a
// chart puts on pods so that a change restarts them. Helm hashes the text of a
// template, which CUE does not have. So the package keeps upstream's checksum
// while the parameters in ConfigMaps have their defaults, and otherwise makes
// one from upstream's checksum and those parameters.
func (f *finder) checksum(base, probe string) (expr, bool) {
	if !isChecksum(base) || !isChecksum(probe) {
		return "", false
	}
	var same, refs []string
	for _, p := range f.params {
		if p.inConfigMap {
			same = append(same, p.ref+" == "+source(p.def))
			refs = append(refs, p.ref)
		}
	}
	if len(refs) == 0 {
		return "", false
	}
	f.checksums[probe] = base
	return expr(fmt.Sprintf(`[if %s {%q}, hex.Encode(sha256.Sum256(json.Marshal([%q, %s])))][0]`,
		strings.Join(same, " && "), base, base, strings.Join(refs, ", "))), true
}

// workloads makes the usual settings of a workload parameters: replicas, node
// selector, tolerations, and the image, requests and limits of each container.
// They go by the two keys of the workload, as in objects, and the name of the container, so
// that a new order in an upgrade moves no setting. It returns the fields of #Config.
func workloads(objs objects) (map[string]any, error) {
	config := map[string]any{}
	for kind, name := range objs.all() {
		o := objs[kind][name]
		spec, _ := o["spec"].(map[string]any)
		switch groupKind(kind).String() {
		case "Deployment.apps", "StatefulSet.apps", "DaemonSet.apps", "Job.batch":
		case "CronJob.batch":
			job, _ := spec["jobTemplate"].(map[string]any)
			spec, _ = job["spec"].(map[string]any)
		default:
			continue
		}
		template, _ := spec["template"].(map[string]any)
		pod, ok := template["spec"].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s %s has no pod template", kind, name)
		}

		ref := "_config.workloads[" + quote(kind) + "][" + quote(name) + "]"
		w := map[string]any{}
		if config[kind] == nil {
			config[kind] = map[string]any{}
		}
		config[kind].(map[string]any)[name] = w

		if n, ok := spec["replicas"]; ok {
			w["replicas"] = optional{"int & >=0", n}
			spec["replicas"] = withDefault(ref+".replicas", n)
		}
		for field, typ := range map[string]string{"nodeSelector": "{[string]: string}", "tolerations": "[...{...}]"} {
			w[field] = optional{typ, pod[field]}
			if def := pod[field]; def != nil {
				pod[field] = withDefault(ref+"."+field, def)
			} else {
				pod[field] = conditional{ref + "." + field + " != _|_", expr(ref + "." + field)}
			}
		}

		containers := map[string]any{}
		w["containers"] = containers
		for _, list := range []string{"initContainers", "containers"} {
			l, _ := pod[list].([]any)
			for _, x := range l {
				c, _ := x.(map[string]any)
				cname, _ := c["name"].(string)
				if cname == "" || containers[cname] != nil {
					return nil, fmt.Errorf("%s %s has a container with no name, or two with the name %q", kind, name, cname)
				}
				containers[cname] = container(c, ref+".containers["+quote(cname)+"]")
			}
		}
	}
	return config, nil
}

func container(c map[string]any, ref string) map[string]any {
	upstream, _ := c["resources"].(map[string]any)
	config := map[string]any{
		"image":    optional{"string", c["image"]},
		"requests": required{"{[string]: string | number | null}", upstream["requests"]},
		"limits":   required{"{[string]: string | number | null}", upstream["limits"]},
	}
	c["image"] = withDefault(ref+".image", c["image"])
	if upstream != nil {
		c["resources"] = expr("(_#ContainerResources & {config: " + ref + ", upstream: " + source(upstream) + "}).out")
	} else {
		delete(c, "resources")
		c["resources"] = conditional{
			"len(" + ref + ".requests)+len(" + ref + ".limits) > 0",
			expr("(_#ContainerResources & {config: " + ref + "}).out"),
		}
	}
	return config
}

// withDefault is what the site sets, or else upstream's value. The default is
// not in #Config, so that a package above this one can set a default too.
func withDefault(ref string, def any) expr {
	return expr("[if " + ref + " != _|_ {" + ref + "}, " + source(def) + "][0]")
}
