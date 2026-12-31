module: "packages.holos.run/keycloak-operator@v0"
language: version: "v0.17.1"
source: kind:      "self"
deps: "packages.holos.run/package@v0": v: "v0.3.0"
custom: "holos.run/package@v0": upstream: {
	sha256:  "bea1daa1392945c3218e45e7d3fb1cd7f9f86f5dbacd0c27efe8a9d10411b01a"
	url:     "https://raw.githubusercontent.com/keycloak/keycloak-k8s-resources/26.8.4/kubernetes/kubernetes.yml"
	version: "26.8.4"
}
