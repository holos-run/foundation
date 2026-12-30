module: "packages.holos.run/trust-manager@v0"
language: version: "v0.17.1"
source: kind:      "self"
deps: "packages.holos.run/package@v0": v: "v0.3.0"
custom: "holos.run/package@v0": upstream: {
	sha256:  "9230abdfe42580c7dd2996432d1bf6a2521b659a7f38e26c3b9a91e8033ea5b6"
	url:     "https://charts.jetstack.io/charts/trust-manager-v0.26.0.tgz"
	version: "0.26.0"
}
