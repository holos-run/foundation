module: "packages.holos.run/foundation-shoal@v0"
language: version: "v0.17.1"
source: kind:      "self"
deps: {
	"packages.holos.run/cert-manager@v0": v:   "v0.2.2"
	"packages.holos.run/cilium@v0": v:         "v0.3.0"
	"packages.holos.run/cluster-ca@v0": v:     "v0.2.0"
	"packages.holos.run/coredns@v0": v:        "v0.3.1"
	"packages.holos.run/gateway-api@v0": v:    "v0.2.0"
	"packages.holos.run/istio-base@v0": v:     "v0.4.0"
	"packages.holos.run/istio-cni@v0": v:      "v0.4.0"
	"packages.holos.run/istiod@v0": v:         "v0.4.0"
	"packages.holos.run/network-cilium@v0": v: "v0.3.0"
	"packages.holos.run/network-istio@v0": v:  "v0.3.0"
	"packages.holos.run/ztunnel@v0": v:        "v0.4.0"
}
custom: "holos.run/meta-package@v0": components: {
	"packages.holos.run/cert-manager@v0": tested: {version: "v0.2.2", digest: "sha256:d93f29c91eb4c53f00823870128e78c68314d7b413d030108f7e6e67a6b6ae4b"}
	"packages.holos.run/cilium@v0": tested: {version: "v0.3.0", digest: "sha256:9708652bff80c76ec30ac6ba5f994e1c0e92427412d7a6011344acab46d1482d"}
	"packages.holos.run/cluster-ca@v0": tested: {version: "v0.2.0", digest: "sha256:a32f921e29a0f46b9e3bc64edc03918120afc3bf963f0cdf0ddd612115b1b69b"}
	"packages.holos.run/coredns@v0": tested: {version: "v0.3.1", digest: "sha256:91789b9e667caaef1ede43d8e6e5a85575d412d06a3c8eadd19baead36194483"}
	"packages.holos.run/gateway-api@v0": tested: {version: "v0.2.0", digest: "sha256:c9fbe775848453a17280df8ab9f24631525d62ff23da8e35e80c66ed4c2139f7"}
	"packages.holos.run/istio-base@v0": tested: {version: "v0.4.0", digest: "sha256:61bff312523581211984bf1ed04c1fd672ebe34f3f7e116c0cfcb2b657ab62d8"}
	"packages.holos.run/istio-cni@v0": tested: {version: "v0.4.0", digest: "sha256:e8829bf30b9f8ddcf6c77b06bf5a33211551aaad0cdef91bd8cbe5e9d0f85662"}
	"packages.holos.run/istiod@v0": tested: {version: "v0.4.0", digest: "sha256:4035404a90c39168b02bc92a0e7bf6daafcb38a12ac43547601816ef3445475a"}
	"packages.holos.run/network-cilium@v0": {
		package: {min: "v0.3.0", before: "v0.4.0"}
		tested: {version: "v0.3.0", digest: "sha256:162b52157600a15ea46d7a47d574c3bf03845fbf83d442d9ada592d499e619d9"}
	}
	"packages.holos.run/network-istio@v0": {
		package: {min: "v0.3.0", before: "v0.4.0"}
		tested: {version: "v0.3.0", digest: "sha256:d146bbd81e1e1cdc893b5df3161e1806834d933731d9dcd527e1c2663a4e4a57"}
	}
	"packages.holos.run/ztunnel@v0": tested: {version: "v0.4.0", digest: "sha256:71004658a5b8dda4d6e7095e7127945a298b113051475f39e2884fb44c02baed"}
}
