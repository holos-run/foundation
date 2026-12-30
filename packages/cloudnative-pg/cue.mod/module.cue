module: "packages.holos.run/cloudnative-pg@v0"
language: version: "v0.17.1"
source: kind:      "self"
deps: "packages.holos.run/package@v0": v: "v0.1.0"
custom: "holos.run/package@v0": upstream: {
	sha256:  "993da831f6ef8dd38b8d22da88a4c21fc4d5a520c02a1ceee4cde4f593e77c3c"
	url:     "https://github.com/cloudnative-pg/charts/releases/download/cloudnative-pg-v0.30.0/cloudnative-pg-0.30.0.tgz"
	version: "0.30.0"
}
