module: "packages.holos.run/ztunnel@v0"
language: version: "v0.17.1"
source: kind:      "self"
custom: "holos.run/package@v0": upstream: {
	sha256:  "a3f17ef2810159b5f301b5e8f060d73d300522bab098fe2652f00cf8cdd30910"
	url:     "https://blob.istio.io/istio-release/charts/ztunnel-1.31.6.tgz"
	version: "1.31.6"
}
