module: "packages.holos.run/istio-cni@v0"
language: version: "v0.17.1"
source: kind:      "self"
deps: "packages.holos.run/package@v0": v: "v0.2.0"
custom: "holos.run/package@v0": upstream: {
	sha256:  "9cee366a57150eaddd86c48f78382f54ace408aeb6a846bff531de7aaafd2932"
	url:     "https://blob.istio.io/istio-release/charts/cni-1.32.2.tgz"
	version: "1.32.2"
}
