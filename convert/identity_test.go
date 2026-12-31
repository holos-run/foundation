package convert

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// withoutExample copies a package that a person wrote, and leaves out its #Example, whose
// settings would hide the defaults.
func withoutExample(t *testing.T, name string) string {
	t.Helper()
	dir := shaped(t, name)
	file := filepath.Join(dir, name+".cue")
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	src, _, found := strings.Cut(string(b), "// #Example is")
	if !found {
		if src, _, found = strings.Cut(string(b), "#Example: #Config"); !found {
			t.Fatal("there is no #Example")
		}
	}
	writeFile(t, dir, name+".cue", src)
	return dir
}

// check compares a field of an object.
func check(t *testing.T, o map[string]any, path string, want any) {
	t.Helper()
	if o == nil {
		t.Errorf("no object with %s", path)
		return
	}
	if got := get(t, o, path); fmt.Sprint(got) != fmt.Sprint(want) { // whatever the type of a number
		t.Errorf("%s is %v, want %v", path, got, want)
	}
}

// TestGatewayPassthrough renders a listener that leaves TLS to the Service behind it.
func TestGatewayPassthrough(t *testing.T) {
	serveShape(t)
	dir := withoutExample(t, "ingress-gateway")
	objs, err := renderPackage(t, dir, `config: {
	issuerRef: {kind: "ClusterIssuer", name: "ca"}
	listeners: https: hostname: "*.example.com"
	listeners: k8s: {hostname: "k8s.example.com", passthrough: true}
	proxyProtocol: from: ["192.0.2.10/32"]
}`)
	if err != nil {
		t.Fatal(err)
	}
	listeners := get(t, objs["gateway.networking.k8s.io/v1/Gateway"]["istio-ingress/ingress"], "spec.listeners").([]any)
	want := map[string]string{"https": "Terminate", "https-proxy": "Terminate", "k8s": "Passthrough", "k8s-proxy": "Passthrough"}
	if len(listeners) != len(want) {
		t.Errorf("%d listeners, want %d", len(listeners), len(want))
	}
	for _, l := range listeners {
		l := l.(map[string]any)
		mode := want[l["name"].(string)]
		check(t, l, "tls.mode", mode)
		if mode == "Passthrough" {
			check(t, l, "protocol", "TLS")
			check(t, l, "tls.certificateRefs", nil)
			check(t, l, "allowedRoutes.kinds[0].kind", "TLSRoute")
			check(t, l, "allowedRoutes.namespaces.from", "Selector")
		}
	}
	certificates := objs["cert-manager.io/v1/Certificate"]
	if len(certificates) != 1 || certificates["istio-ingress/ingress-https"] == nil {
		t.Errorf("a listener with passthrough has a certificate: %v", certificates)
	}
}

// TestKeycloakGroups renders the groups that Git fills, and the login of the controller that
// fills them.
func TestKeycloakGroups(t *testing.T) {
	serveShape(t)
	dir := withoutExample(t, "keycloak")
	const base = `config: {
	hostname: "login.example.com"
	gateway: {name: "ingress", namespace: "istio-ingress"}
	database: {host: "db", name: "app", secret: "db", ca: {name: "ca", key: "ca.crt"}}
	adminSecret: "admin"
	realm: settings: displayName: "Example"
	people: ada: {email: "ada@example.com", givenName: "Ada", groups: ["platform/owners"]}
	people: bob: {email: "bob@example.com", givenName: "Bob"}
}
`
	const group, membership = "keycloak.holos.run/v1alpha1/Group", "keycloak.holos.run/v1alpha1/GroupMembership"
	objs, err := renderPackage(t, dir, base+`config: {controller: true, groups: ["platform/owners", "platform/viewers"]}`)
	if err != nil {
		t.Fatal(err)
	}
	check(t, objs[group]["keycloak/platform.owners"], "spec.path", "platform/owners")
	check(t, objs[membership]["keycloak/platform.owners"], "spec.members", []any{map[string]any{"email": "ada@example.com"}})
	// The last person that leaves a group is taken out only by a list that is there.
	check(t, objs[membership]["keycloak/platform.viewers"], "spec.members", []any{})
	check(t, objs["keycloak.holos.run/v1alpha1/Instance"]["keycloak/default"], "spec.url", "https://login.example.com")
	check(t, objs["rbac.authorization.k8s.io/v1/Role"]["keycloak/holos-controller-keycloak-reader"],
		"rules[0].resourceNames", []any{"holos-controller-keycloak-creds"})

	objs, err = renderPackage(t, dir, strings.Replace(base, `, groups: ["platform/owners"]`, "", 1))
	if err != nil {
		t.Fatal(err)
	}
	for kind := range objs {
		if strings.Contains(kind, "holos.run/") || strings.Contains(kind, "external-secrets") {
			t.Errorf("there is a %s without controller", kind)
		}
	}

	for config, want := range map[string]string{
		`config: groups: ["platform/owners"]`:                      "groups need controller: true",
		`config: {controller: true, groups: ["platform/viewers"]}`: "ada is in platform/owners, which is not in groups",
		`config: {controller: true, groups: ["/platform/owners"]}`: "groups",
		`config: {controller: true, groups: ["Platform/owners"]}`:  "groups",
		`config: {controller: true, groups: ["platform..owners"]}`: "groups",
	} {
		_, err := renderPackage(t, dir, base+config)
		wantError(t, err, want)
	}
}

// TestAuthenticatorNames renders the package holos-authenticator. An impersonation rule without
// names would allow every name, cluster administrators included.
func TestAuthenticatorNames(t *testing.T) {
	serveShape(t)
	dir := withoutExample(t, "holos-authenticator")
	const base = `config: {
	hostname: "k8s.example.com"
	issuer: "https://login.example.com/realms/default"
	gateway: {name: "ingress", namespace: "istio-ingress"}
}
`
	const people = `config: {users: ["ada@example.com"], groups: {"/platform/viewers": "view", "/platform/owners": "cluster-admin"}}` + "\n"
	objs, err := renderPackage(t, dir, base+people)
	if err != nil {
		t.Fatal(err)
	}
	groups := []any{"oidc:/platform/owners", "oidc:/platform/viewers"}
	role := objs["rbac.authorization.k8s.io/v1/ClusterRole"]["holos-authenticator-impersonator"]
	check(t, role, "rules[0].resourceNames", []any{"oidc:ada@example.com"})
	check(t, role, "rules[1].resourceNames", groups)
	if n := len(get(t, role, "rules").([]any)); n != 2 {
		t.Errorf("the impersonator has %d rules, want 2", n)
	}
	check(t, objs["authenticator.holos.run/v1alpha1/Backend"]["holos-authenticator/kubernetes"], "spec.groupMapping.anyOf", groups)
	bindings := objs["rbac.authorization.k8s.io/v1/ClusterRoleBinding"]
	check(t, bindings["oidc.platform.owners"], "roleRef.name", "cluster-admin")
	check(t, bindings["oidc.platform.viewers"], "subjects[0].name", "oidc:/platform/viewers")
	if len(bindings) != 3 {
		t.Errorf("%d ClusterRoleBindings, want 3", len(bindings))
	}
	const deployment = "holos-authenticator/holos-authenticator"
	check(t, objs["apps/v1/Deployment"][deployment], "spec.template.spec.volumes", nil)

	objs, err = renderPackage(t, dir, base+people+`config: trustBundle: configMap: "cluster-ca"`)
	if err != nil {
		t.Fatal(err)
	}
	check(t, objs["apps/v1/Deployment"][deployment], "spec.template.spec.volumes[0].configMap.items[0].key", "ca.crt")
	env := get(t, objs["apps/v1/Deployment"][deployment], "spec.template.spec.containers[0].env").([]any)
	if !slices.ContainsFunc(env, func(v any) bool { return v.(map[string]any)["name"] == "SSL_CERT_DIR" }) {
		t.Errorf("nothing reads the trust bundle: %v", env)
	}

	for config, want := range map[string]string{
		`config: {users: [], groups: "/a": "view"}`:                      "users",
		`config: {users: ["Ada@example.com"], groups: "/a": "view"}`:     "users",
		`config: {users: ["ada@example.com"], groups: {}}`:               "groups is empty",
		`config: {users: ["ada@example.com"], groups: "owners": "view"}`: "owners",
		`config: {users: ["ada@example.com"], groups: "/A": "view"}`:     "/A",
	} {
		_, err := renderPackage(t, dir, base+config)
		wantError(t, err, want)
	}
}
