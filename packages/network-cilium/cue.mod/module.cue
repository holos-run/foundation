module: "packages.holos.run/network-cilium@v0"
language: version: "v0.17.1"
source: kind:      "self"
deps: {
	"packages.holos.run/cert-manager@v0": v: "v0.2.2"
	"packages.holos.run/cilium@v0": v:       "v0.3.0"
	"packages.holos.run/cluster-ca@v0": v:   "v0.2.0"
	"packages.holos.run/coredns@v0": v:      "v0.3.1"
	"packages.holos.run/gateway-api@v0": v:  "v0.2.0"
}
custom: "holos.run/meta-package@v0": components: {
	"packages.holos.run/cert-manager@v0": {
		upstream: {min: "1.20.0", before: "2.0.0"}
		tested: {version: "v0.2.2", digest: "sha256:d93f29c91eb4c53f00823870128e78c68314d7b413d030108f7e6e67a6b6ae4b"}
	}
	"packages.holos.run/cilium@v0": {
		upstream: {min: "1.18.0", before: "1.21.0"}
		tested: {version: "v0.3.0", digest: "sha256:9708652bff80c76ec30ac6ba5f994e1c0e92427412d7a6011344acab46d1482d"}
	}
	"packages.holos.run/cluster-ca@v0": {
		package: {min: "v0.2.0", before: "v1.0.0"}
		tested: {version: "v0.2.0", digest: "sha256:a32f921e29a0f46b9e3bc64edc03918120afc3bf963f0cdf0ddd612115b1b69b"}
	}
	"packages.holos.run/coredns@v0": {
		upstream: {min: "1.48.0", before: "1.51.0"}
		tested: {version: "v0.3.1", digest: "sha256:91789b9e667caaef1ede43d8e6e5a85575d412d06a3c8eadd19baead36194483"}
	}
	"packages.holos.run/gateway-api@v0": {
		upstream: {min: "1.5.0", before: "2.0.0"}
		tested: {version: "v0.2.0", digest: "sha256:c9fbe775848453a17280df8ab9f24631525d62ff23da8e35e80c66ed4c2139f7"}
	}
}
