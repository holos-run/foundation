module: "packages.holos.run/cilium@v0"
language: version: "v0.17.1"
source: kind:      "self"
custom: "holos.run/package@v0": upstream: {
	sha256:  "459247e367a8c7a643328715f96b40c0bad1606022147a22812c5a95f325ed6e"
	url:     "https://helm.cilium.io/cilium-1.18.18.tgz"
	version: "1.18.18"
}
