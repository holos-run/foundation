module: "packages.holos.run/gateway-api@v0"
language: version: "v0.17.1"
source: kind:      "self"
deps: "packages.holos.run/package@v0": v: "v0.2.0"
custom: "holos.run/package@v0": upstream: {
	sha256:  "751002b3b91a87f7ae3bd2517c79a47a8d7ed6702901808a1cf9bd97d284f9b8"
	url:     "https://github.com/kubernetes-sigs/gateway-api/releases/download/v1.5.1/standard-install.yaml"
	version: "1.5.1"
}
