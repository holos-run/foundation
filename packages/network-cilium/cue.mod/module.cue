module: "packages.holos.run/network-cilium@v0"
language: version: "v0.17.1"
source: kind:      "self"
deps: {
	"packages.holos.run/cert-manager@v0": v: "v0.4.0"
	"packages.holos.run/cilium@v0": v:       "v0.5.0"
	"packages.holos.run/cluster-ca@v0": v:   "v0.4.0"
	"packages.holos.run/coredns@v0": v:      "v0.5.0"
	"packages.holos.run/gateway-api@v0": v:  "v0.4.0"
	"packages.holos.run/package@v0": v:      "v0.2.0"
}
custom: "holos.run/meta-package@v0": components: {
	"packages.holos.run/cert-manager@v0": {
		upstream: {min: "1.20.0", before: "2.0.0"}
		tested: {version: "v0.4.0", digest: "sha256:15b17749e2495f6edfe84570d6a520af3601e1656742e37d9e16b5e8b2b50def"}
	}
	"packages.holos.run/cilium@v0": {
		upstream: {min: "1.18.0", before: "1.21.0"}
		tested: {version: "v0.5.0", digest: "sha256:f22b9faa2ca7aa6af28cda42b8d893ac7a8c75761247f8fa3b1184a8a03f29c0"}
	}
	"packages.holos.run/cluster-ca@v0": {
		package: {min: "v0.4.0", before: "v1.0.0"}
		tested: {version: "v0.4.0", digest: "sha256:b66fe87770479b8fafb9d8d59e5afcb70a7a0a0141995b87f4274b5ff37f3ff5"}
	}
	"packages.holos.run/coredns@v0": {
		upstream: {min: "1.48.0", before: "1.51.0"}
		tested: {version: "v0.5.0", digest: "sha256:55a820459552a5097fe6cad058911ef72f317a759e39e92d38ff8aa620ded92b"}
	}
	"packages.holos.run/gateway-api@v0": {
		upstream: {min: "1.5.0", before: "2.0.0"}
		tested: {version: "v0.4.0", digest: "sha256:7d8afec928d28e3a7d6b5fc74f903d79561d756ca78097512f4462c8c4e16847"}
	}
	"packages.holos.run/package@v0": tested: {version: "v0.2.0", digest: "sha256:7e3746272dda9549f509aee5a92ee324f79ceb4df96f1495b3014b70abb80ea8"}
}
