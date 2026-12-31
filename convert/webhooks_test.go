package convert

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cuelang.org/go/cue"
	"sigs.k8s.io/yaml"
)

// TestWebhooks renders each package that has the settings for its webhooks. Only these
// settings may change its objects.
func TestWebhooks(t *testing.T) {
	serveShape(t)
	const url, host = "https://webhook.example.com:9443", "webhook.example.com"
	for _, test := range []struct {
		name        string
		webhooks    int
		certificate []string // kind, name, and the end of the path that gets the name
		added       any
		ignored     string // the configuration that Argo CD leaves alone
	}{
		{"cert-manager", 2, []string{"apps/v1/Deployment", "cert-manager/cert-manager-webhook", ".args"},
			"--dynamic-serving-dns-names=" + host, ""},
		{"external-secrets", 3, []string{"cert-manager.io/v1/Certificate", "external-secrets/external-secrets-webhook", ".dnsNames"}, host, ""},
		{"trust-manager", 1, []string{"cert-manager.io/v1/Certificate", "cert-manager/trust-manager", ".dnsNames"}, host, ""},
		{"istiod", 5, []string{"apps/v1/Deployment", "istio-system/istiod", ".env"},
			map[string]any{"name": "ISTIOD_CUSTOM_HOST", "value": host}, "istio-validator-istio-system"},
		{"istio-base", 1, nil, nil, "istiod-default-validator"},
		{"aws-load-balancer-controller", 2, []string{"cert-manager.io/v1/Certificate", "kube-system/aws-load-balancer-serving-cert", ".dnsNames"}, host, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := shaped(t, test.name)
			spec, err := loadSpec(dir)
			if err != nil {
				t.Fatal(err)
			}
			examples, err := json.Marshal(spec.examples())
			if err != nil {
				t.Fatal(err)
			}
			config := "config: webhooks: "
			if spec.examples() != nil {
				config = "config: " + string(examples) + "\n" + config
			}
			render := func(webhooks string) objects {
				t.Helper()
				objs, err := renderPackage(t, dir, config+webhooks)
				if err != nil {
					t.Fatalf("%s: %v", webhooks, err)
				}
				return objs
			}
			before := render("{}")
			hooks := func(objs objects) []map[string]any {
				var out []map[string]any
				for kind, name := range objs.all() {
					if isWebhookConfiguration(kind) {
						for _, x := range objs[kind][name]["webhooks"].([]any) {
							out = append(out, x.(map[string]any))
						}
					}
				}
				return out
			}
			if n := len(hooks(before)); n != test.webhooks {
				t.Fatalf("there are %d webhooks, want %d", n, test.webhooks)
			}
			if d := diff(before, render("optional: false"), nil); len(d) > 0 {
				t.Errorf("optional: false changes %v", d)
			}

			for _, set := range []struct {
				config        string
				url, optional bool
			}{
				{"", false, false}, {"optional: true", false, true},
				{fmt.Sprintf("url: %q", url), true, false}, {fmt.Sprintf("{url: %q, optional: true}", url), true, true},
			} {
				got := render("{" + set.config + "}")
				// Make the same change to the objects without the settings.
				want, err := before.clone()
				if err != nil {
					t.Fatal(err)
				}
				for _, hook := range hooks(want) {
					if set.optional {
						hook["failurePolicy"] = "Ignore"
					}
					if client := hook["clientConfig"].(map[string]any); set.url {
						client["url"] = url + client["service"].(map[string]any)["path"].(string)
						delete(client, "service")
					}
				}
				d := diff(want, got, nil)
				if !set.url || test.certificate == nil {
					if len(d) > 0 {
						t.Errorf("%s: it also changes %v", set.config, d)
					}
					continue
				}
				if len(d) != 1 || !strings.HasPrefix(d[0], test.certificate[0]+" "+test.certificate[1]) || !strings.HasSuffix(d[0], test.certificate[2]) {
					t.Errorf("%s: it also changes %v, want the %s of %s alone", set.config, d, test.certificate[2], test.certificate[1])
				}
				b, err := json.Marshal(got[test.certificate[0]][test.certificate[1]])
				if err != nil {
					t.Fatal(err)
				}
				added, err := json.Marshal(test.added)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Count(string(b), host) != 1 || !strings.Contains(string(b), ","+string(added)+"]") {
					t.Errorf("%s: the certificate does not get %s at the end of the list", set.config, added)
				}
			}

			for webhooks, want := range map[string]string{
				`url: "http://webhook.example.com"`:               "webhooks.url",
				`url: "https://webhook.example.com/"`:             "webhooks.url",
				`url: "https://webhook.example.com:9443/path"`:    "webhooks.url",
				`url: "https://webhook"`:                          "webhooks.url",
				`url: "https://192.0.2.1:9443"`:                   "webhooks.url",
				`url: "webhook.example.com"`:                      "webhooks.url",
				`optional: "true"`:                                "webhooks.optional",
				`required: false`:                                 "not allowed",
				`{url: "https://webhook.example.com", port: 443}`: "not allowed",
			} {
				_, err := renderPackage(t, dir, config+webhooks)
				wantError(t, err, want)
			}

			for config, on := range map[string]bool{"{}": false, "optional: true": true} {
				component, err := loadComponent(dir, nil)
				if err != nil {
					t.Fatal(err)
				}
				component = component.Unify(component.Context().CompileString("config: webhooks: " + config))
				argoCD := component.LookupPath(cue.ParsePath("argoCD.ignoreDifferences"))
				if test.ignored == "" {
					if argoCD.Exists() {
						t.Error("it has argoCD")
					}
					continue
				}
				b, err := argoCD.MarshalJSON()
				if err != nil {
					t.Fatal(err)
				}
				want := "[]"
				if on {
					want = `[{"group":"admissionregistration.k8s.io","kind":"ValidatingWebhookConfiguration","name":"` + test.ignored +
						`","jqPathExpressions":[".webhooks[].failurePolicy"]}]`
				}
				if string(b) != want {
					t.Errorf("%s: Argo CD ignores %s, want %s", config, b, want)
				}
			}
		})
	}
}

func TestWebhooksRefuses(t *testing.T) {
	const kind = "admissionregistration.k8s.io/v1/ValidatingWebhookConfiguration"
	configuration := func(webhooks ...string) string {
		return "apiVersion: admissionregistration.k8s.io/v1\nkind: ValidatingWebhookConfiguration\nmetadata: {name: demo}\nwebhooks: [" +
			strings.Join(webhooks, ", ") + "]\n"
	}
	const (
		demo   = "{clientConfig: {service: {name: demo, namespace: demo, path: /a}}, failurePolicy: Ignore}"
		port   = "{clientConfig: {service: {name: demo, namespace: demo, path: /b, port: 443}}, failurePolicy: Fail}"
		other  = "{clientConfig: {service: {name: other, namespace: demo, path: /c}}, failurePolicy: Fail}"
		withIt = "{clientConfig: {url: 'https://example.com'}, failurePolicy: Fail}"
		silent = "{clientConfig: {service: {name: demo, namespace: demo}}}"
		crd    = "---\napiVersion: apiextensions.k8s.io/v1\nkind: CustomResourceDefinition\nmetadata: {name: demos.example.com}\nspec: {conversion: {strategy: %s}}\n"
		cert   = "---\napiVersion: cert-manager.io/v1\nkind: Certificate\nmetadata: {name: demo, namespace: demo}\nspec: {dnsNames: [demo]}\n"
	)
	names := func(list string, item any) Webhooks {
		return Webhooks{Certificate: &CertificateName{Kind: "cert-manager.io/v1/Certificate", Name: "demo/demo", List: list, Item: item}}
	}
	for _, test := range []struct {
		want, manifest string
		webhooks       Webhooks
	}{
		{"", configuration(demo, port) + fmt.Sprintf(crd, "None") + cert, names("spec.dnsNames", "{host}")},
		{"", configuration(demo), Webhooks{SetsFail: kind}},
		{"name 0 Services", cert, Webhooks{}},
		{"name 2 Services, and one URL stands for one Service: demo/demo:443, demo/other:443", configuration(demo, other), Webhooks{}},
		{"webhooks[1] has no service", configuration(demo, withIt), Webhooks{}},
		{"webhooks[0] has no failurePolicy", configuration(silent), Webhooks{}},
		{"the CRD demos.example.com has a conversion webhook", configuration(demo) + fmt.Sprintf(crd, "Webhook"), Webhooks{}},
		{"the item has no {host}", configuration(demo) + cert, names("spec.dnsNames", "host")},
		{"upstream has no list spec.names", configuration(demo) + cert, names("spec.names", "{host}")},
		{"upstream has no list spec.a.b", configuration(demo) + cert, names("spec.a.b", "{host}")},
		{"upstream has no list spec.dnsNames", configuration(demo), names("spec.dnsNames", "{host}")},
		{"setsFail: the package has no webhook configuration", configuration(demo), Webhooks{SetsFail: strings.Replace(kind, "Validating", "Mutating", 1)}},
	} {
		objs, err := parseObjects([]byte(test.manifest))
		if err != nil {
			t.Fatal(err)
		}
		err = test.webhooks.apply(objs)
		if test.want != "" {
			wantError(t, err, test.want)
		} else if err != nil {
			t.Error(err)
		}
	}

	// A webhook that upstream does not require stays that way.
	objs, err := parseObjects([]byte(configuration(demo)))
	if err != nil {
		t.Fatal(err)
	}
	if err := (&Webhooks{}).apply(objs); err != nil {
		t.Fatal(err)
	}
	hook := objs[kind]["demo"]["webhooks"].([]any)[0].(map[string]any)
	if got, want := hook["failurePolicy"], expr(`[if _webhooksOptional {"Ignore"}, "Ignore"][0]`); got != want {
		t.Errorf("the failure policy is %v, want %v", got, want)
	}
}

// TestWebhooksOfMetaPackage sets one value for the components of foundation-shoal that
// have webhooks, as a site does.
func TestWebhooksOfMetaPackage(t *testing.T) {
	dir := t.TempDir()
	site := serveMetaPackage(t)
	if err := os.Mkdir(filepath.Join(dir, "cue.mod"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "cue.mod/module.cue", site)
	writeFile(t, dir, "site.cue", `package site

import "packages.holos.run/foundation-shoal:foundation_shoal"

_webhooks: optional: true

foundation: foundation_shoal.#MetaPackage & {
	config: components: cilium: config: values: k8sServiceHost: "api.example.com"
	config: components: [=~"^(cert-manager|istiod|istio-base)$"]: config: webhooks: _webhooks
	config: components: [=~"^(istiod|istio-base)$"]: config: webhooks: url: "https://istiod.example.com"
}
ignored: [for N in ["istio-base", "istiod"] for I in foundation.config.components[N].argoCD.ignoreDifferences {I.name}]
`)
	v, err := loadPackage(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got struct{ Ignored []string }
	b, err := v.LookupPath(cue.ParsePath("ignored")).MarshalJSON()
	if err != nil {
		t.Fatal(cueError(err))
	}
	if err := json.Unmarshal(b, &got.Ignored); err != nil {
		t.Fatal(err)
	}
	if want := []string{"istiod-default-validator", "istio-validator-istio-system"}; !slices.Equal(got.Ignored, want) {
		t.Errorf("Argo CD ignores %v, want %v", got.Ignored, want)
	}

	seen := map[string]int{}
	for _, name := range []string{"cert-manager", "istiod", "istio-base"} {
		files, err := runTasks(t, dir, v.LookupPath(cue.ParsePath("foundation.taskSets")).LookupPath(cue.MakePath(cue.Str(name))))
		if err != nil {
			t.Fatal(err)
		}
		for path, b := range files {
			if !strings.Contains(path, "WebhookConfiguration") {
				continue
			}
			var o struct {
				Webhooks []struct {
					ClientConfig  struct{ URL string }
					FailurePolicy string
				}
			}
			if err := yaml.Unmarshal(b, &o); err != nil {
				t.Fatal(err)
			}
			for _, w := range o.Webhooks {
				seen[name]++
				if w.FailurePolicy != "Ignore" || strings.HasPrefix(w.ClientConfig.URL, "https://istiod.example.com/") != (name != "cert-manager") {
					t.Errorf("%s: %+v", path, w)
				}
			}
		}
	}
	if want := map[string]int{"cert-manager": 2, "istiod": 5, "istio-base": 1}; !maps.Equal(seen, want) {
		t.Errorf("the webhooks are %v, want %v", seen, want)
	}
}
