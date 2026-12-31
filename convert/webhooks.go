package convert

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Webhooks gives a site two settings for the admission webhooks of the package: a URL for
// an API server that can't reach the pods, and whether a request needs an answer.
type Webhooks struct {
	// Certificate says where the serving certificate gets one more name, that of the
	// URL. Empty means that another package has the server and its certificate.
	Certificate *CertificateName `json:"certificate"`
	// SetsFail is a kind of webhook configuration, such as
	// admissionregistration.k8s.io/v1/ValidatingWebhookConfiguration, whose failure policy
	// the software of the package changes from Ignore to Fail itself. The package then
	// tells Argo CD to leave that field alone while the webhooks are optional.
	SetsFail string `json:"setsFail"`
}

// CertificateName is an item for a list in an object.
type CertificateName struct {
	Kind string `json:"kind"` // such as apps/v1/Deployment
	Name string `json:"name"` // such as istio-system/istiod
	// List is the path of the list. An item of a list on the way goes by its name, such as
	// spec.template.spec.containers.discovery.env.
	List string `json:"list"`
	// Item goes to the end of the list. It holds {host}, which stands for the host of the
	// URL.
	Item any `json:"item"`
}

const (
	hasWebhookURL    = "_config.webhooks.url != _|_"
	webhooksOptional = "_config.webhooks.optional"

	// webhookURL is a URL without a path. Its host is a name and not an address, since
	// the name goes into a certificate.
	webhookURL = `^https://([a-z0-9]([-a-z0-9]*[a-z0-9])?\.)+[a-z]([-a-z0-9]*[a-z0-9])?(:[0-9]{1,5})?$`

	// webhookHost is the host of the URL.
	webhookHost = `[if ` + hasWebhookURL + ` {strings.Split(strings.TrimPrefix(_config.webhooks.url, "https://"), ":")[0]}, ""][0]`
)

// listItem is an item of a list that is there when cond is true.
type listItem struct {
	cond  string
	value any
}

// apply puts the settings in the objects.
func (w *Webhooks) apply(objs objects) error {
	services := map[string]bool{}
	for kind, name := range objs.all() {
		if isCRD(kind) && lookup(objs[kind][name], "spec.conversion.strategy") == "Webhook" {
			return fmt.Errorf("webhooks: the CRD %s has a conversion webhook, which gets no URL and is always required", name)
		}
		if !isWebhookConfiguration(kind) {
			continue
		}
		list, _ := objs[kind][name]["webhooks"].([]any)
		for i, x := range list {
			at := fmt.Sprintf("webhooks: %s %s: webhooks[%d]", kind, name, i)
			hook, _ := x.(map[string]any)
			client, _ := hook["clientConfig"].(map[string]any)
			service, ok := client["service"].(map[string]any)
			if !ok {
				return fmt.Errorf("%s has no service that a URL can stand for", at)
			}
			policy, ok := hook["failurePolicy"].(string)
			if !ok {
				return fmt.Errorf("%s has no failurePolicy", at)
			}
			path, _ := service["path"].(string)
			port := service["port"]
			if port == nil {
				port = 443 // the default of Kubernetes
			}
			services[fmt.Sprintf("%v/%v:%v", service["namespace"], service["name"], port)] = true

			client["service"] = conditional{"_config.webhooks.url == _|_", service}
			client["url"] = conditional{hasWebhookURL, interpolate("{url}"+path, "{url}", "_config.webhooks.url")}
			hook["failurePolicy"] = expr("[if _webhooksOptional {\"Ignore\"}, " + quote(policy) + "][0]")
		}
	}
	if len(services) != 1 {
		return fmt.Errorf("webhooks: the webhooks name %d Services, and one URL stands for one Service: %s",
			len(services), strings.Join(slices.Sorted(maps.Keys(services)), ", "))
	}
	if c := w.Certificate; c != nil {
		if err := c.apply(objs); err != nil {
			return fmt.Errorf("webhooks: certificate: %s %s: %w", c.Kind, c.Name, err)
		}
	}
	if w.SetsFail != "" && (!isWebhookConfiguration(w.SetsFail) || len(objs[w.SetsFail]) == 0) {
		return fmt.Errorf("webhooks: setsFail: the package has no webhook configuration of the kind %s", w.SetsFail)
	}
	return nil
}

func isWebhookConfiguration(kind string) bool {
	k := groupKind(kind)
	return k.Group == "admissionregistration.k8s.io" && strings.HasSuffix(k.Kind, "WebhookConfiguration")
}

func (c *CertificateName) apply(objs objects) error {
	item := interpolateIn(c.Item, "{host}", "_webhookHost")
	if !hasExpr(item) {
		return errors.New("the item has no {host}")
	}
	path, field := "", c.List
	if i := strings.LastIndex(c.List, "."); i >= 0 {
		path, field = c.List[:i], c.List[i+1:]
	}
	var at any = objs[c.Kind][c.Name]
	for _, k := range strings.FieldsFunc(path, func(r rune) bool { return r == '.' }) {
		switch v := at.(type) {
		case map[string]any:
			at = v[k]
		case []any:
			at = nil
			for _, x := range v {
				if m, _ := x.(map[string]any); m["name"] == k {
					at = m
				}
			}
		}
	}
	parent, _ := at.(map[string]any)
	list, ok := parent[field].([]any)
	if !ok {
		return fmt.Errorf("upstream has no list %s", c.List)
	}
	parent[field] = append(slices.Clone(list), listItem{hasWebhookURL, item})
	return nil
}

// interpolateIn is interpolate for each string in v.
func interpolateIn(v any, placeholder, ref string) any {
	switch v := v.(type) {
	case string:
		return interpolate(v, placeholder, ref)
	case map[string]any:
		out := map[string]any{}
		for k, x := range v {
			out[k] = interpolateIn(x, placeholder, ref)
		}
		return out
	}
	return v
}

// interpolate returns the CUE string that has ref in the place of the placeholder.
func interpolate(s, placeholder, ref string) any {
	if !strings.Contains(s, placeholder) {
		return s
	}
	if s == placeholder {
		return expr(ref)
	}
	parts := strings.Split(s, placeholder)
	for i, p := range parts {
		q := quote(p)
		parts[i] = q[1 : len(q)-1]
	}
	return expr(`"` + strings.Join(parts, `\(`+ref+`)`) + `"`)
}

// config returns the fields of #Config.
func (w *Webhooks) config() map[string]any {
	url := `The API server calls this URL in place of the Service, such as
		https://webhook.example.com:9443, for one that can't reach the pods. It has no path,
		since each webhook adds its own. `
	if w.Certificate != nil {
		url += "The certificate of the server gets the name too."
	} else {
		url += "The server is in another package, which needs the same URL."
	}
	return map[string]any{
		"url": described{"string & =~" + quote(webhookURL), url},
		"optional": described{"bool", `The API server takes an object without an answer of the webhook: the failure policy is
			Ignore. It is for a cluster whose webhooks can't be reached yet. By default a webhook
			that does not answer stops the request, as upstream has it.`},
	}
}

// fields returns the hidden fields of #Component that the objects use.
func (w *Webhooks) fields() string {
	out := "\t_webhooksOptional: " + string(withDefault(webhooksOptional, false)) + "\n"
	if w.Certificate != nil {
		out += "\t_webhookHost: " + webhookHost + "\n"
	}
	return out
}

// argoCD returns the field of #Component for the Application of the component, or nothing.
// It has to be in the struct that embeds the shape, which is closed.
func (w *Webhooks) argoCD(objs objects) string {
	if w.SetsFail == "" {
		return ""
	}
	k := groupKind(w.SetsFail)
	names := make([]any, 0, len(objs[w.SetsFail]))
	for _, name := range slices.Sorted(maps.Keys(objs[w.SetsFail])) {
		names = append(names, name)
	}
	return fmt.Sprintf(`
	// argoCD is what the Application of this component needs. While the webhooks are
	// optional, their server changes the failure policy from Ignore to Fail itself, as soon
	// as they answer.
	argoCD: {
		syncOptions: ["ServerSideApply=true", "RespectIgnoreDifferences=true"]
		ignoreDifferences: [
			if _webhooksOptional for Name in %s {
				group: %q
				kind:  %q
				name:  Name
				jqPathExpressions: [".webhooks[].failurePolicy"]
			},
		]
	}
	_webhooksOptional: bool
`, source(names), k.Group, k.Kind)
}
