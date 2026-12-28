module: "packages.holos.run/foundation-shoal@v0"
language: version: "v0.17.1"
source: kind:      "self"
deps: {
	"packages.holos.run/cert-manager@v0": v:   "v0.2.1"
	"packages.holos.run/cilium@v0": v:         "v0.2.0"
	"packages.holos.run/cluster-ca@v0": v:     "v0.2.0"
	"packages.holos.run/coredns@v0": v:        "v0.3.0"
	"packages.holos.run/gateway-api@v0": v:    "v0.2.0"
	"packages.holos.run/istio-base@v0": v:     "v0.3.0"
	"packages.holos.run/istio-cni@v0": v:      "v0.3.0"
	"packages.holos.run/istiod@v0": v:         "v0.3.0"
	"packages.holos.run/network-cilium@v0": v: "v0.2.3"
	"packages.holos.run/network-istio@v0": v:  "v0.2.3"
	"packages.holos.run/ztunnel@v0": v:        "v0.3.0"
}
custom: "holos.run/meta-package@v0": components: {
	"packages.holos.run/cert-manager@v0": tested: {version: "v0.2.1", digest: "sha256:aad58b02c84a6efa6d1d2f72cff50c51af24dcdea5a52098e86313dcacc7303d"}
	"packages.holos.run/cilium@v0": tested: {version: "v0.2.0", digest: "sha256:3a013450b0c4351c1befa8073e223ae6e5a2905b00b91ac0d5aa4eaee89ccbd4"}
	"packages.holos.run/cluster-ca@v0": tested: {version: "v0.2.0", digest: "sha256:a32f921e29a0f46b9e3bc64edc03918120afc3bf963f0cdf0ddd612115b1b69b"}
	"packages.holos.run/coredns@v0": tested: {version: "v0.3.0", digest: "sha256:540cdb434e35f82b95c7b18054591c1e346389fa2e4b785f981146d2858c5332"}
	"packages.holos.run/gateway-api@v0": tested: {version: "v0.2.0", digest: "sha256:c9fbe775848453a17280df8ab9f24631525d62ff23da8e35e80c66ed4c2139f7"}
	"packages.holos.run/istio-base@v0": tested: {version: "v0.3.0", digest: "sha256:079a44cc26f0212a1d2c0e0c4fa9eb63a8fd1a14c12989b27b2da87b53b3de83"}
	"packages.holos.run/istio-cni@v0": tested: {version: "v0.3.0", digest: "sha256:534d409545ce46c0a8974e05da8cd209c72cc7922be97af3750e7b41cbbccd64"}
	"packages.holos.run/istiod@v0": tested: {version: "v0.3.0", digest: "sha256:77929ebfcffd2bb00a7e1de6da11b31318c65489f5f637697d874e80ab407114"}
	"packages.holos.run/network-cilium@v0": {
		package: {min: "v0.2.0", before: "v0.3.0"}
		tested: {version: "v0.2.3", digest: "sha256:5d8f49abbce470bc10fa5c5af5752a9f728ee0fa068f660708a6c4d742627495"}
	}
	"packages.holos.run/network-istio@v0": {
		package: {min: "v0.2.0", before: "v0.3.0"}
		tested: {version: "v0.2.3", digest: "sha256:19a3ae2b7c32786ff6f1b3175fd5e205ad3d834b68945cd2ec38c3a22ac27417"}
	}
	"packages.holos.run/ztunnel@v0": tested: {version: "v0.3.0", digest: "sha256:73383fc7040897559c6cc0f44c29c8d356d1848d30b83ccc13fa12558af89573"}
}
