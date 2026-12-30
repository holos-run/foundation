module: "packages.holos.run/istio-base@v0"
language: version: "v0.17.1"
source: kind:      "self"
deps: "packages.holos.run/package@v0": v: "v0.1.0"
custom: "holos.run/package@v0": upstream: {
	sha256:  "0f03833c6bc321914a79f65a252f55c73b8e7ed8989d785bed863f9634a14a90"
	url:     "https://blob.istio.io/istio-release/charts/base-1.32.2.tgz"
	version: "1.32.2"
}
