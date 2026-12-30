module: "packages.holos.run/cilium@v0"
language: version: "v0.17.1"
source: kind:      "self"
deps: "packages.holos.run/package@v0": v: "v0.2.0"
custom: "holos.run/package@v0": upstream: {
	sha256:  "f7039072dc5b78e038aa6327deb37f6e74f9a0a659b9a2113e9616aab750d46a"
	url:     "https://helm.cilium.io/cilium-1.20.6.tgz"
	version: "1.20.6"
}
