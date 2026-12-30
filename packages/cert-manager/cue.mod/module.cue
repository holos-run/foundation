module: "packages.holos.run/cert-manager@v0"
language: version: "v0.17.1"
source: kind:      "self"
deps: "packages.holos.run/package@v0": v: "v0.2.0"
custom: "holos.run/package@v0": upstream: {
	sha256:  "1cd093ea8b069bd136acfdc8d20002096e880ce0944854e78b4448cfb7aa8a15"
	url:     "https://charts.jetstack.io/charts/cert-manager-v1.20.5.tgz"
	version: "1.20.5"
}
