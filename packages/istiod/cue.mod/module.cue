module: "packages.holos.run/istiod@v0"
language: version: "v0.17.1"
source: kind:      "self"
custom: "holos.run/package@v0": upstream: {
	sha256:  "edcccc4801e8aa83a1a671aaf5abf9d3ebba1272b8700511020efd8327faea0d"
	url:     "https://blob.istio.io/istio-release/charts/istiod-1.31.6.tgz"
	version: "1.31.6"
}
