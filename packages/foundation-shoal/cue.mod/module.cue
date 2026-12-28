module: "packages.holos.run/foundation-shoal@v0"
language: version: "v0.17.1"
source: kind:      "self"
deps: {
	"packages.holos.run/cert-manager@v0": v:   "v0.2.1"
	"packages.holos.run/cilium@v0": v:         "v0.2.0"
	"packages.holos.run/cluster-ca@v0": v:     "v0.2.0"
	"packages.holos.run/coredns@v0": v:        "v0.2.1"
	"packages.holos.run/gateway-api@v0": v:    "v0.2.0"
	"packages.holos.run/istio-base@v0": v:     "v0.2.0"
	"packages.holos.run/istio-cni@v0": v:      "v0.2.1"
	"packages.holos.run/istiod@v0": v:         "v0.2.1"
	"packages.holos.run/network-cilium@v0": v: "v0.2.1"
	"packages.holos.run/network-istio@v0": v:  "v0.2.1"
	"packages.holos.run/ztunnel@v0": v:        "v0.2.1"
}
custom: "holos.run/meta-package@v0": components: {
	"packages.holos.run/cert-manager@v0": tested: {version: "v0.2.1", digest: "sha256:aad58b02c84a6efa6d1d2f72cff50c51af24dcdea5a52098e86313dcacc7303d"}
	"packages.holos.run/cilium@v0": tested: {version: "v0.2.0", digest: "sha256:3a013450b0c4351c1befa8073e223ae6e5a2905b00b91ac0d5aa4eaee89ccbd4"}
	"packages.holos.run/cluster-ca@v0": tested: {version: "v0.2.0", digest: "sha256:a32f921e29a0f46b9e3bc64edc03918120afc3bf963f0cdf0ddd612115b1b69b"}
	"packages.holos.run/coredns@v0": tested: {version: "v0.2.1", digest: "sha256:5bcecdccc9c7d17487d2081ada0b6fbad0d7a3bc8f6fcefe8fdcf1370207afb7"}
	"packages.holos.run/gateway-api@v0": tested: {version: "v0.2.0", digest: "sha256:c9fbe775848453a17280df8ab9f24631525d62ff23da8e35e80c66ed4c2139f7"}
	"packages.holos.run/istio-base@v0": tested: {version: "v0.2.0", digest: "sha256:d736d1f2bfd88b6165ff0bd4e02e22f7e2357d16f8abdc5fdfd62b4ada5867af"}
	"packages.holos.run/istio-cni@v0": tested: {version: "v0.2.1", digest: "sha256:1987cbf022361e492b334342d70ed38cc1a03d608e72359fe61e05db018436d1"}
	"packages.holos.run/istiod@v0": tested: {version: "v0.2.1", digest: "sha256:cfa973e46848f3e04a0660a4894e6b8425acfd5b1941b4ca5eff45089fa51f20"}
	"packages.holos.run/network-cilium@v0": {
		package: {min: "v0.2.0", before: "v0.3.0"}
		tested: {version: "v0.2.1", digest: "sha256:1562703e01dc10239d8bb391e9fa40035e9da7f2cec84767bc33088612bed1ca"}
	}
	"packages.holos.run/network-istio@v0": {
		package: {min: "v0.2.0", before: "v0.3.0"}
		tested: {version: "v0.2.1", digest: "sha256:10ab245745789a543cd418d872da5ae31dfe2d9e7c1f88cf24a23b299ffbb32b"}
	}
	"packages.holos.run/ztunnel@v0": tested: {version: "v0.2.1", digest: "sha256:63b2a4e5c96a54b5bfeee3059d622fbc5b4911387c887e17648455c4146e3ad3"}
}
