package convert

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
)

// Option is a set of chart values that a site turns on as one, with a bool. It may
// change what no parameter can, such as the containers of a pod. The converter renders
// the chart with every combination of the options, and the package has each difference.
type Option struct {
	// Description goes above the option in #Config.
	Description string `json:"description"`
	// Values are merged over the values of the package. They can't set a parameter of
	// the package.
	Values map[string]any `json:"values"`
	// Parameters are chart values that only a site knows, by their path in the values, as
	// in Helm. A site turns on an option that has some with a struct of them in place of
	// the bool, and has to set each one. Values has an example of each.
	Parameters map[string]Parameter `json:"parameters"`
}

// optionName leaves out dots, which make a path, and the names of hidden fields.
var optionName = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9-]*$`)

// variant is what the chart renders with one combination of the options.
type variant struct {
	on   map[string]bool // the options that are on
	helm *Helm
	objs objects // with the parameters in place, once the finder is done
	want objects
	// probes has the objects of the render with the probes, and checksums is that of
	// the finder.
	probes    objects
	checksums map[string]string
}

// variants returns one variant for each combination of the options. The first has none
// of them.
func (s Spec) variants() ([]*variant, error) {
	vs := []*variant{{on: map[string]bool{}, helm: s.Helm}}
	if s.Helm == nil {
		return vs, nil
	}
	for _, name := range slices.Sorted(maps.Keys(s.Helm.Options)) {
		option := s.Helm.Options[name]
		if !optionName.MatchString(name) {
			return nil, fmt.Errorf("option %q: its name must match %s", name, optionName)
		}
		if strings.TrimSpace(option.Description) == "" {
			return nil, fmt.Errorf("option %s: it needs a description", name)
		}
		for path := range s.Helm.Parameters {
			if lookup(option.Values, path) != nil {
				return nil, fmt.Errorf("option %s: it sets the parameter %s", name, path)
			}
		}
		for path := range option.Parameters {
			if lookup(option.Values, path) == nil {
				return nil, fmt.Errorf("option %s: parameter %s: it is required, so give an example in the values", name, path)
			}
			for other, o := range s.Helm.Options {
				if other != name && lookup(o.Values, path) != nil {
					return nil, fmt.Errorf("option %s: it sets the parameter %s of the option %s", other, path, name)
				}
			}
		}
		for _, v := range vs {
			h := *v.helm
			var err error
			if h.Values, err = normalize(v.helm.Values); err != nil {
				return nil, err
			}
			more, err := normalize(option.Values)
			if err != nil {
				return nil, err
			}
			merge(h.Values, more)
			on := maps.Clone(v.on)
			on[name] = true
			vs = append(vs, &variant{on: on, helm: &h})
		}
	}
	return vs, nil
}

// checkOptions refuses an option that changes nothing.
func checkOptions(vs []*variant, names []string) error {
	var errs []error
	for _, name := range names {
		for _, v := range vs {
			if len(v.on) == 1 && v.on[name] && len(diff(vs[0].want, v.want, nil)) == 0 {
				errs = append(errs, fmt.Errorf("option %s changes nothing", name))
			}
		}
	}
	return errors.Join(errs...)
}

// config returns the config of a site that turns on the options of the variant. value
// gives the values for the parameters of an option.
func (v variant) config(config map[string]any, params []*parameter, value func(*parameter) any) map[string]any {
	if len(v.on) == 0 {
		return config
	}
	options := map[string]any{}
	for name := range v.on {
		options[name] = true
	}
	for _, p := range v.parameters(params) {
		if p.option == "" {
			continue
		}
		fields, ok := options[p.option].(map[string]any)
		if !ok {
			fields = map[string]any{}
			options[p.option] = fields
		}
		set(fields, p.path, value(p))
	}
	out := map[string]any{"options": options}
	maps.Copy(out, config)
	return out
}

// parameters returns those of the package and of the options that are on.
func (v variant) parameters(params []*parameter) []*parameter {
	return slices.DeleteFunc(slices.Clone(params), func(p *parameter) bool { return p.option != "" && !v.on[p.option] })
}

// error says which options are on.
func (v variant) error(err error) error {
	if len(v.on) == 0 {
		return err
	}
	return fmt.Errorf("with the options %s: %w", strings.Join(slices.Sorted(maps.Keys(v.on)), ", "), err)
}

type (
	// choice is a value that depends on an option.
	choice struct {
		option    string
		then, els any
	}
	// fieldChoice is a field that depends on an option. Either side can be absent.
	fieldChoice struct {
		option    string
		then, els any
	}
	absent struct{}
	// described is an optional field of #Config with a comment.
	described struct{ typ, description string }
)

// optionRef returns the CUE expression that is true when the option is on.
func optionRef(name string) string { return "_options" + selector(name) }

// branch is a value in one combination of the options.
type branch struct {
	on    map[string]bool
	value any
}

// join returns one tree for the values of all combinations of the options. What is the
// same in all of them is there once.
func join(bs []branch, options []string) any {
	if same(bs) {
		return bs[0].value
	}
	if structs, ok := values[map[string]any](bs); ok {
		out := map[string]any{}
		for _, m := range structs {
			for k := range m {
				if _, ok := out[k]; ok {
					continue
				}
				fields := make([]branch, len(bs))
				for i, m := range structs {
					fields[i] = branch{bs[i].on, absent{}}
					if v, ok := m[k]; ok {
						fields[i].value = v
					}
				}
				out[k] = joinField(fields, options)
			}
		}
		return out
	}
	if lists, ok := values[[]any](bs); ok && !slices.ContainsFunc(lists, func(l []any) bool { return len(l) != len(lists[0]) }) {
		out := make([]any, len(lists[0]))
		for i := range out {
			items := make([]branch, len(bs))
			for j, l := range lists {
				items[j] = branch{bs[j].on, l[i]}
			}
			out[i] = join(items, options)
		}
		return out
	}
	then, els := split(bs, options, join)
	if reflect.DeepEqual(then, els) {
		return then
	}
	return choice{options[0], then, els}
}

// joinField is join for a field, which some combinations may not have.
func joinField(bs []branch, options []string) any {
	if same(bs) {
		return bs[0].value
	}
	if !slices.ContainsFunc(bs, func(b branch) bool {
		switch b.value.(type) {
		case absent, conditional:
			return true
		}
		return false
	}) {
		return join(bs, options)
	}
	then, els := split(bs, options, joinField)
	if reflect.DeepEqual(then, els) {
		return then
	}
	return fieldChoice{options[0], then, els}
}

// split joins the branches that have the first option on, and those that have it off.
func split(bs []branch, options []string, join func([]branch, []string) any) (then, els any) {
	var on, off []branch
	for _, b := range bs {
		if b.on[options[0]] {
			on = append(on, b)
		} else {
			off = append(off, b)
		}
	}
	return join(on, options[1:]), join(off, options[1:])
}

func same(bs []branch) bool {
	return !slices.ContainsFunc(bs, func(b branch) bool { return !reflect.DeepEqual(b.value, bs[0].value) })
}

// values returns the values of the branches when all of them have the type T.
func values[T any](bs []branch) ([]T, bool) {
	out := make([]T, len(bs))
	for i, b := range bs {
		v, ok := b.value.(T)
		if !ok {
			return nil, false
		}
		out[i] = v
	}
	return out, true
}

// fill adds what only src has to dst.
func fill(dst, src map[string]any) {
	for k, v := range src {
		d, ok := dst[k]
		if !ok {
			dst[k] = v
			continue
		}
		dm, ok1 := d.(map[string]any)
		sm, ok2 := v.(map[string]any)
		if ok1 && ok2 {
			fill(dm, sm)
		}
	}
}
