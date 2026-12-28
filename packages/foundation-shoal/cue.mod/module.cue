module: "packages.holos.run/foundation-shoal@v0"
language: version: "v0.17.1"
source: kind:      "self"
deps: {
	"packages.holos.run/cert-manager@v0": v:   "v0.2.0"
	"packages.holos.run/cilium@v0": v:         "v0.2.0"
	"packages.holos.run/cluster-ca@v0": v:     "v0.2.0"
	"packages.holos.run/coredns@v0": v:        "v0.2.0"
	"packages.holos.run/gateway-api@v0": v:    "v0.2.0"
	"packages.holos.run/istio-base@v0": v:     "v0.2.0"
	"packages.holos.run/istio-cni@v0": v:      "v0.2.0"
	"packages.holos.run/istiod@v0": v:         "v0.2.0"
	"packages.holos.run/network-cilium@v0": v: "v0.2.0"
	"packages.holos.run/network-istio@v0": v:  "v0.2.0"
	"packages.holos.run/ztunnel@v0": v:        "v0.2.0"
}
custom: "holos.run/meta-package@v0": components: {
	"packages.holos.run/cert-manager@v0": tested: {version: "v0.2.0", digest: "sha256:19d871deec4970c3cbbb6f21e6c6d92b93803f78ad915d4ccb305a2ef3662976"}
	"packages.holos.run/cilium@v0": tested: {version: "v0.2.0", digest: "sha256:3a013450b0c4351c1befa8073e223ae6e5a2905b00b91ac0d5aa4eaee89ccbd4"}
	"packages.holos.run/cluster-ca@v0": tested: {version: "v0.2.0", digest: "sha256:a32f921e29a0f46b9e3bc64edc03918120afc3bf963f0cdf0ddd612115b1b69b"}
	"packages.holos.run/coredns@v0": tested: {version: "v0.2.0", digest: "sha256:33f7c9f94065023b96f016dc2626dbb171326293eb933fdc4e0a7f5460f55a43"}
	"packages.holos.run/gateway-api@v0": tested: {version: "v0.2.0", digest: "sha256:c9fbe775848453a17280df8ab9f24631525d62ff23da8e35e80c66ed4c2139f7"}
	"packages.holos.run/istio-base@v0": tested: {version: "v0.2.0", digest: "sha256:d736d1f2bfd88b6165ff0bd4e02e22f7e2357d16f8abdc5fdfd62b4ada5867af"}
	"packages.holos.run/istio-cni@v0": tested: {version: "v0.2.0", digest: "sha256:e9e2b1e61fe69835a43ce63303d9426d179162d79d657de8e0f6af8e00f1f4eb"}
	"packages.holos.run/istiod@v0": tested: {version: "v0.2.0", digest: "sha256:8709ded05664a8c722b70934fd358f37f6a8ba68538d9e6b8c8d4feec3635998"}
	"packages.holos.run/network-cilium@v0": {
		package: {min: "v0.2.0", before: "v0.3.0"}
		tested: {version: "v0.2.0", digest: "sha256:3c4fe3bcb69d0769e6a4f52350901cdc32db9cd29d1e0b984105b057e64764ef"}
	}
	"packages.holos.run/network-istio@v0": {
		package: {min: "v0.2.0", before: "v0.3.0"}
		tested: {version: "v0.2.0", digest: "sha256:b4b1c15c291b561c7d62309a5475c89a78ceb5b6c5002fe9c95c43a27cf55cc8"}
	}
	"packages.holos.run/ztunnel@v0": tested: {version: "v0.2.0", digest: "sha256:3faa5eb641b2b8307c8cd313291210f52db0b4a6f33c1daa36ce0d86bcbb92c5"}
}
