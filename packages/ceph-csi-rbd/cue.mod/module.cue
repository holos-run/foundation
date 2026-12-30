module: "packages.holos.run/ceph-csi-rbd@v0"
language: version: "v0.17.1"
source: kind:      "self"
deps: "packages.holos.run/package@v0": v: "v0.2.0"
custom: "holos.run/package@v0": upstream: {
	sha256:  "91ad992a6bc787c8b8e65b1119048f09624812ec22e50193ab1a46560d745b6f"
	url:     "https://ceph.github.io/csi-charts/rbd/ceph-csi-rbd-3.17.2.tgz"
	version: "3.17.2"
}
