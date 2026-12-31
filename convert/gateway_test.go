package convert

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestGatewayWebhooks renders the package ingress-gateway with its setting for webhooks. The
// ports of people and of webhooks must never share a load balancer.
func TestGatewayWebhooks(t *testing.T) {
	serveShape(t)
	dir := shaped(t, "ingress-gateway")
	// loadComponent takes #Example, which has settings of its own.
	b, err := os.ReadFile(filepath.Join(dir, "ingress-gateway.cue"))
	if err != nil {
		t.Fatal(err)
	}
	src, _, found := strings.Cut(string(b), "#Example: #Config")
	if !found {
		t.Fatal("there is no #Example")
	}
	writeFile(t, dir, "ingress-gateway.cue", src)
	const (
		base     = `config: {issuerRef: {kind: "ClusterIssuer", name: "ca"}, listeners: https: hostname: "*.example.com"}` + "\n"
		balancer = `config: service: {type: "LoadBalancer", class: "example.com/public", nodePort: 30443, annotations: a: "public"}` + "\n"
		webhooks = `config: webhooks: {
	servers: hook: {hostname: "hook.webhooks.example.com", namespace: "one", service: "hook"}
	servers: other: {hostname: "other.webhooks.example.com", namespace: "one", service: "server", port: 8443}
	servers: third: {hostname: "third.webhooks.example.com", namespace: "alone", service: "third"}
	service: {class: "example.com/internal", nodePort: 30943, address: "10.0.0.5", annotations: a: "internal"}
}` + "\n"
	)
	render := func(config string) objects {
		t.Helper()
		objs, err := renderPackage(t, dir, config)
		if err != nil {
			t.Fatal(err)
		}
		return objs
	}
	is := func(o map[string]any, path string, want any) {
		t.Helper()
		if o == nil {
			t.Fatalf("no object with %s", path)
		}
		if got := get(t, o, path); fmt.Sprint(got) != fmt.Sprint(want) { // whatever the type of a number
			t.Errorf("%s is %v, want %v", path, got, want)
		}
	}
	const gateway, service, route = "gateway.networking.k8s.io/v1/Gateway", "v1/Service", "gateway.networking.k8s.io/v1/TLSRoute"
	const serviceType = `metadata.annotations."networking.istio.io/service-type"`

	// Without it, istiod's Service is the load balancer and has its settings.
	objs := render(base + balancer)
	is(objs[gateway]["istio-ingress/ingress"], serviceType, "LoadBalancer")
	is(objs["v1/ConfigMap"]["istio-ingress/ingress"], "data.service", `metadata:
  annotations:
    a: public
spec:
  loadBalancerClass: example.com/public
  ports:
    - port: 443
      nodePort: 30443
`)
	if n := len(objs[service]) + len(objs[route]); n > 0 {
		t.Errorf("%d objects for webhooks without the setting", n)
	}

	objs = render(base + balancer + webhooks)
	is(objs[gateway]["istio-ingress/ingress"], serviceType, "ClusterIP")
	is(objs["v1/ConfigMap"]["istio-ingress/ingress"], "data.service", nil)
	is(objs["v1/Namespace"]["istio-ingress"], `metadata.labels."cert-manager.io/disable-validation"`, "true")
	is(objs[gateway]["istio-ingress/ingress"], "spec.listeners[1].tls.mode", "Passthrough")
	is(objs[gateway]["istio-ingress/ingress"], "spec.listeners[1].allowedRoutes.namespaces.selector.matchExpressions[0].values", []any{"alone", "one"})
	for name, want := range map[string][]any{
		"istio-ingress/ingress-public":   {443, 30443, "public", nil},
		"istio-ingress/ingress-webhooks": {9443, 30943, "internal", "10.0.0.5"},
	} {
		s := objs[service][name]
		is(s, "spec.type", "LoadBalancer")
		is(s, "spec.ports", []any{map[string]any{"name": map[any]string{443: "https", 9443: "webhooks"}[want[0]], "port": want[0], "nodePort": want[1]}})
		is(s, "spec.loadBalancerClass", "example.com/"+want[2].(string))
		is(s, "metadata.annotations.a", want[2])
		is(s, "spec.loadBalancerIP", want[3])
	}
	is(objs[route]["one/hook"], "spec.rules[0].backendRefs[0].port", 443)
	is(objs[route]["one/other"], "spec.rules[0].backendRefs[0]", map[string]any{"name": "server", "port": 8443})
	is(objs[route]["alone/third"], "spec.hostnames", []any{"third.webhooks.example.com"})

	// Behind haproxy, the pods are the way in for people, and no Service is public.
	objs = render(base + webhooks + `config: proxyProtocol: from: ["192.0.2.10/32"]`)
	if objs[service]["istio-ingress/ingress-public"] != nil || len(objs[service]) != 2 {
		t.Errorf("there are other Services than gateway-pods and ingress-webhooks: %v", objs[service])
	}
	is(objs["networking.k8s.io/v1/NetworkPolicy"]["istio-ingress/ingress"], "spec.ingress[0].ports[1].port", 9443)

	const one = `config: webhooks: servers: hook: {hostname: "hook.webhooks.example.com", namespace: "one", service: "hook"}` + "\n"
	for config, want := range map[string]string{
		one: "keeps it inside",
		one + `config: webhooks: service: nodePort: 30943`:     "keeps it inside",
		`config: webhooks: {servers: {}, service: class: "a"}`: "servers is empty",
	} {
		_, err := renderPackage(t, dir, base+config)
		wantError(t, err, want)
	}
	for config, want := range map[string]string{
		`listeners: webhooks: hostname: "a.example.com"`:                                                      "give yours another name",
		`proxyProtocol: {from: ["192.0.2.10/32"], port: 9443}`:                                                "give proxyProtocol another port",
		`service: nodePort: 30443`:                                                                            "need the type LoadBalancer",
		`webhooks: servers: hook: hostname: "192.0.2.1"`:                                                      "hostname",
		`webhooks: servers: twin: {hostname: "hook.webhooks.example.com", namespace: "two", service: "twin"}`: "have one hostname",
	} {
		_, err := renderPackage(t, dir, base+webhooks+"config: "+config)
		wantError(t, err, want)
	}
}
