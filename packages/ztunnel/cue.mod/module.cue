module: "packages.holos.run/ztunnel@v0"
language: version: "v0.17.1"
source: kind:      "self"
custom: "holos.run/package@v0": upstream: {
	sha256:  "08207c9b5ec3ff2b225bb78d9406687a19664cf7ae75dc001bc6416f08c4f3d7"
	url:     "https://blob.istio.io/istio-release/charts/ztunnel-1.30.10.tgz"
	version: "1.30.10"
}
