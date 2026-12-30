module: "packages.holos.run/coredns@v0"
language: version: "v0.17.1"
source: kind:      "self"
deps: "packages.holos.run/package@v0": v: "v0.1.0"
custom: "holos.run/package@v0": upstream: {
	sha256:  "7204e9f92f805e7b405ea04c66ce9d1aff68758fcc83a4877a58cac05403cdc5"
	url:     "https://github.com/coredns/helm/releases/download/coredns-1.50.10/coredns-1.50.10.tgz"
	version: "1.50.10"
}
