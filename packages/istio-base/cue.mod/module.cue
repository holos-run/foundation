module: "packages.holos.run/istio-base@v0"
language: version: "v0.17.1"
source: kind:      "self"
custom: "holos.run/package@v0": upstream: {
	sha256:  "78087249971680a0518e43394d4c371e35c07b6fcbda455c63fcd7af1dd7bae7"
	url:     "https://blob.istio.io/istio-release/charts/base-1.31.6.tgz"
	version: "1.31.6"
}
