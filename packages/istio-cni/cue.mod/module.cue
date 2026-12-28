module: "packages.holos.run/istio-cni@v0"
language: version: "v0.17.1"
source: kind:      "self"
custom: "holos.run/package@v0": upstream: {
	sha256:  "c4d5b7f5857ba7e39f5f0fd9d12190f889dda582016c59522ffd5424bd6cd51b"
	url:     "https://blob.istio.io/istio-release/charts/cni-1.30.10.tgz"
	version: "1.30.10"
}
