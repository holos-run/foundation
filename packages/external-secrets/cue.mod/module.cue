module: "packages.holos.run/external-secrets@v0"
language: version: "v0.17.1"
source: kind:      "self"
deps: "packages.holos.run/package@v0": v: "v0.1.0"
custom: "holos.run/package@v0": upstream: {
	sha256: "94fd12937d82a2c26b809b1bf4b1d1425f89ee10d9e9ff420d45891f3cbed56a"
	url:
		"https://github.com/external-secrets/external-secrets/releases/download/helm-chart-3.0.0/external-secrets-3.0.0.tgz"
	version: "3.0.0"
}
