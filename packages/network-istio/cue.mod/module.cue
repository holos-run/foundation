module: "packages.holos.run/network-istio@v0"
language: version: "v0.17.1"
source: kind:      "self"
deps: {
	"packages.holos.run/cert-manager@v0": v: "v0.2.1"
	"packages.holos.run/cluster-ca@v0": v:   "v0.2.0"
	"packages.holos.run/coredns@v0": v:      "v0.3.0"
	"packages.holos.run/gateway-api@v0": v:  "v0.2.0"
	"packages.holos.run/istio-base@v0": v:   "v0.3.0"
	"packages.holos.run/istio-cni@v0": v:    "v0.3.0"
	"packages.holos.run/istiod@v0": v:       "v0.3.0"
	"packages.holos.run/ztunnel@v0": v:      "v0.3.0"
}
custom: "holos.run/meta-package@v0": components: {
	"packages.holos.run/cert-manager@v0": {
		upstream: {min: "1.20.0", before: "2.0.0"}
		tested: {version: "v0.2.1", digest: "sha256:aad58b02c84a6efa6d1d2f72cff50c51af24dcdea5a52098e86313dcacc7303d"}
	}
	"packages.holos.run/cluster-ca@v0": {
		package: {min: "v0.2.0", before: "v1.0.0"}
		tested: {version: "v0.2.0", digest: "sha256:a32f921e29a0f46b9e3bc64edc03918120afc3bf963f0cdf0ddd612115b1b69b"}
	}
	"packages.holos.run/coredns@v0": {
		upstream: {min: "1.48.0", before: "2.0.0"}
		tested: {version: "v0.3.0", digest: "sha256:540cdb434e35f82b95c7b18054591c1e346389fa2e4b785f981146d2858c5332"}
	}
	"packages.holos.run/gateway-api@v0": {
		upstream: {min: "1.5.0", before: "2.0.0"}
		tested: {version: "v0.2.0", digest: "sha256:c9fbe775848453a17280df8ab9f24631525d62ff23da8e35e80c66ed4c2139f7"}
	}
	"packages.holos.run/istio-base@v0": {
		upstream: {min: "1.30.0", before: "1.32.0"}
		tested: {version: "v0.3.0", digest: "sha256:079a44cc26f0212a1d2c0e0c4fa9eb63a8fd1a14c12989b27b2da87b53b3de83"}
	}
	"packages.holos.run/istio-cni@v0": {
		upstream: {min: "1.30.0", before: "1.32.0"}
		tested: {version: "v0.3.0", digest: "sha256:534d409545ce46c0a8974e05da8cd209c72cc7922be97af3750e7b41cbbccd64"}
	}
	"packages.holos.run/istiod@v0": {
		upstream: {min: "1.30.0", before: "1.32.0"}
		tested: {version: "v0.3.0", digest: "sha256:77929ebfcffd2bb00a7e1de6da11b31318c65489f5f637697d874e80ab407114"}
	}
	"packages.holos.run/ztunnel@v0": {
		upstream: {min: "1.30.0", before: "1.32.0"}
		tested: {version: "v0.3.0", digest: "sha256:73383fc7040897559c6cc0f44c29c8d356d1848d30b83ccc13fa12558af89573"}
	}
}
