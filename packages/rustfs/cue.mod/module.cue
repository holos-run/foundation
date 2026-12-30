module: "packages.holos.run/rustfs@v0"
language: version: "v0.17.1"
source: kind:      "self"
deps: "packages.holos.run/package@v0": v: "v0.1.0"
custom: "holos.run/package@v0": upstream: {
	sha256:  "5d476dd8327d0a2d25d1c4483c512fd54f1aa766040f617a80933930146196db"
	url:     "https://charts.rustfs.com/rustfs-1.1.0.tgz"
	version: "1.1.0"
}
