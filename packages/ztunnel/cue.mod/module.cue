module: "packages.holos.run/ztunnel@v0"
language: version: "v0.17.1"
source: kind:      "self"
deps: "packages.holos.run/package@v0": v: "v0.1.0"
custom: "holos.run/package@v0": upstream: {
	sha256:  "bc9409fec307c9adda8b1c33aa5f7aa20b1d711a2b623969a119915851602239"
	url:     "https://blob.istio.io/istio-release/charts/ztunnel-1.32.2.tgz"
	version: "1.32.2"
}
