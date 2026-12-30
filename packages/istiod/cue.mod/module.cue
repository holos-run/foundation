module: "packages.holos.run/istiod@v0"
language: version: "v0.17.1"
source: kind:      "self"
deps: "packages.holos.run/package@v0": v: "v0.2.0"
custom: "holos.run/package@v0": upstream: {
	sha256:  "a9dac4cecc539a40783b896ddca99f91de4293215a18ecab29aa09c64381c3c5"
	url:     "https://blob.istio.io/istio-release/charts/istiod-1.32.2.tgz"
	version: "1.32.2"
}
