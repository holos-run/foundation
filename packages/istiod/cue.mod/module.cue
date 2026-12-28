module: "packages.holos.run/istiod@v0"
language: version: "v0.17.1"
source: kind:      "self"
custom: "holos.run/package@v0": upstream: {
	sha256:  "30613909cb0b387c2396b28f2af73d6b8b63c7470ccdc298d81ef45b4faac1e6"
	url:     "https://blob.istio.io/istio-release/charts/istiod-1.30.10.tgz"
	version: "1.30.10"
}
