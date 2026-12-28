module: "packages.holos.run/istio-cni@v0"
language: version: "v0.17.1"
source: kind:      "self"
custom: "holos.run/package@v0": upstream: {
	sha256:  "1068f6b6779906e46ea1f48f1b79008c95f8103abc9158bb748439edfacde6cd"
	url:     "https://blob.istio.io/istio-release/charts/cni-1.31.6.tgz"
	version: "1.31.6"
}
