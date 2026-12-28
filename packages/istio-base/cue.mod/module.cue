module: "packages.holos.run/istio-base@v0"
language: version: "v0.17.1"
source: kind:      "self"
custom: "holos.run/package@v0": upstream: {
	sha256:  "fe9eced87dcdff89cd3cf2be20a7f314b6ed9d2d724430f0b96d3684a9f1fc44"
	url:     "https://blob.istio.io/istio-release/charts/base-1.30.10.tgz"
	version: "1.30.10"
}
