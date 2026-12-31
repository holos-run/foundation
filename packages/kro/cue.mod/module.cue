module: "packages.holos.run/kro@v0"
language: version: "v0.17.1"
source: kind:      "self"
deps: "packages.holos.run/shape@v0": v: "v0.5.0"
custom: "holos.run/package@v0": upstream: {
	sha256:  "efe5bef380cc5a05be16027df6673f9d519c6b128e6cd55b7bc973258fd5c559"
	url:     "oci://registry.k8s.io/kro/charts/kro:0.10.0"
	version: "0.10.0"
}
