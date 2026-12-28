module: "packages.holos.run/coredns@v0"
language: version: "v0.17.1"
source: kind:      "self"
custom: "holos.run/package@v0": upstream: {
	sha256:  "7543caa3d30ef91660bf4373384ef657e09fdb42133d4163b0792613c808a464"
	url:     "https://github.com/coredns/helm/releases/download/coredns-1.48.2/coredns-1.48.2.tgz"
	version: "1.48.2"
}
