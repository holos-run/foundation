module: "packages.holos.run/foundation-shoal@v0"
language: version: "v0.17.1"
source: kind:      "self"
deps: {
	"packages.holos.run/cert-manager@v0": v:   "v0.7.0"
	"packages.holos.run/cilium@v0": v:         "v0.7.0"
	"packages.holos.run/cluster-ca@v0": v:     "v0.5.0"
	"packages.holos.run/coredns@v0": v:        "v0.6.0"
	"packages.holos.run/gateway-api@v0": v:    "v0.5.0"
	"packages.holos.run/istio-base@v0": v:     "v0.8.0"
	"packages.holos.run/istio-cni@v0": v:      "v0.8.0"
	"packages.holos.run/istiod@v0": v:         "v0.8.0"
	"packages.holos.run/network-cilium@v0": v: "v0.7.0"
	"packages.holos.run/network-istio@v0": v:  "v0.7.0"
	"packages.holos.run/shape@v0": v:          "v0.5.0"
	"packages.holos.run/ztunnel@v0": v:        "v0.7.0"
}
custom: "holos.run/meta-package@v0": components: {
	"packages.holos.run/cert-manager@v0": tested: {version: "v0.7.0", digest: "sha256:a85cd5be2aec67729f1964298364ff8b401f8589fa9a310de7049118bf50538f"}
	"packages.holos.run/cilium@v0": tested: {version: "v0.7.0", digest: "sha256:0962aa00f9f38e5058471be3ffb33144c4d30fc6a9c7aa153d4916e706e872c2"}
	"packages.holos.run/cluster-ca@v0": tested: {version: "v0.5.0", digest: "sha256:9cbe060198668e719921d26c6194702b03569a10ca6eebed329903758de671d0"}
	"packages.holos.run/coredns@v0": tested: {version: "v0.6.0", digest: "sha256:916bd474871df05eeade9d205af8ede9f93405614d9539420c3ffa033e964af4"}
	"packages.holos.run/gateway-api@v0": tested: {version: "v0.5.0", digest: "sha256:bbb463043a6b079982f0c549be0511862433b1617a0ce2b8d9990f05017636e7"}
	"packages.holos.run/istio-base@v0": tested: {version: "v0.8.0", digest: "sha256:c0e74e56450b65ee468480a8f57cc27ea783089f6a111b49d477535b32939cd0"}
	"packages.holos.run/istio-cni@v0": tested: {version: "v0.8.0", digest: "sha256:d60ace6a80d619a4b1cce9b36c1ff0f6352ec8a12287186d36023b082c8915f7"}
	"packages.holos.run/istiod@v0": tested: {version: "v0.8.0", digest: "sha256:d5959bf3c57c455e6b15ddc6754ba4556381bbdefcc92304b54043ad68cd04c0"}
	"packages.holos.run/network-cilium@v0": {
		package: {min: "v0.7.0", before: "v0.8.0"}
		tested: {version: "v0.7.0", digest: "sha256:c85dae946a04b61bbe044588d8fc8c2f254643fe4d1f7c82a9f62fd2b8ae8571"}
	}
	"packages.holos.run/network-istio@v0": {
		package: {min: "v0.7.0", before: "v0.8.0"}
		tested: {version: "v0.7.0", digest: "sha256:69ac4ddc5cd86c5e70de219e92e36d3a7e76adb5696602c50313611a48e7e76c"}
	}
	"packages.holos.run/shape@v0": tested: {version: "v0.5.0", digest: "sha256:4ce9831ab874dba30fa59aea810203d85c72c7626e7106d71db1dd88d24de658"}
	"packages.holos.run/ztunnel@v0": tested: {version: "v0.7.0", digest: "sha256:0d497bb4508775a24210489555a2fd83fe66ddc7cc57aca3bfe5adfac564d33f"}
}
