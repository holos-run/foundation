module: "packages.holos.run/network-cilium@v0"
language: version: "v0.17.1"
source: kind:      "self"
deps: {
	"packages.holos.run/cert-manager@v0": v: "v0.2.1"
	"packages.holos.run/cilium@v0": v:       "v0.2.0"
	"packages.holos.run/cluster-ca@v0": v:   "v0.2.0"
	"packages.holos.run/coredns@v0": v:      "v0.3.0"
	"packages.holos.run/gateway-api@v0": v:  "v0.2.0"
}
custom: "holos.run/meta-package@v0": components: {
	"packages.holos.run/cert-manager@v0": {
		upstream: {min: "1.20.0", before: "2.0.0"}
		tested: {version: "v0.2.1", digest: "sha256:aad58b02c84a6efa6d1d2f72cff50c51af24dcdea5a52098e86313dcacc7303d"}
	}
	"packages.holos.run/cilium@v0": {
		upstream: {min: "1.18.0", before: "1.19.0"}
		tested: {version: "v0.2.0", digest: "sha256:3a013450b0c4351c1befa8073e223ae6e5a2905b00b91ac0d5aa4eaee89ccbd4"}
	}
	"packages.holos.run/cluster-ca@v0": {
		package: {min: "v0.2.0", before: "v1.0.0"}
		tested: {version: "v0.2.0", digest: "sha256:a32f921e29a0f46b9e3bc64edc03918120afc3bf963f0cdf0ddd612115b1b69b"}
	}
	"packages.holos.run/coredns@v0": {
		upstream: {min: "1.48.0", before: "1.51.0"}
		tested: {version: "v0.3.0", digest: "sha256:540cdb434e35f82b95c7b18054591c1e346389fa2e4b785f981146d2858c5332"}
	}
	"packages.holos.run/gateway-api@v0": {
		upstream: {min: "1.5.0", before: "2.0.0"}
		tested: {version: "v0.2.0", digest: "sha256:c9fbe775848453a17280df8ab9f24631525d62ff23da8e35e80c66ed4c2139f7"}
	}
}
