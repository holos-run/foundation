module: "packages.holos.run/foundation-shoal@v0"
language: version: "v0.17.1"
source: kind:      "self"
deps: {
	"packages.holos.run/cert-manager@v0": v:   "v0.1.0"
	"packages.holos.run/cilium@v0": v:         "v0.1.0"
	"packages.holos.run/cluster-ca@v0": v:     "v0.1.0"
	"packages.holos.run/coredns@v0": v:        "v0.1.0"
	"packages.holos.run/gateway-api@v0": v:    "v0.1.0"
	"packages.holos.run/istio-base@v0": v:     "v0.1.0"
	"packages.holos.run/istio-cni@v0": v:      "v0.1.0"
	"packages.holos.run/istiod@v0": v:         "v0.1.0"
	"packages.holos.run/network-cilium@v0": v: "v0.1.0"
	"packages.holos.run/network-istio@v0": v:  "v0.1.0"
	"packages.holos.run/ztunnel@v0": v:        "v0.1.0"
}
custom: "holos.run/meta-package@v0": components: {
	"packages.holos.run/cert-manager@v0": tested: {version: "v0.1.0", digest: "sha256:ebea4789d9080a113522cf570fd684ba4b52dffc802112dcc535d42611ea76ca"}
	"packages.holos.run/cilium@v0": tested: {version: "v0.1.0", digest: "sha256:514127aee5873ab3b5876c8172df48aca21c3b76ffd5f210b6816aa91200c72b"}
	"packages.holos.run/cluster-ca@v0": tested: {version: "v0.1.0", digest: "sha256:1f2e8641fb98006fa63d15434608b471e480fc2fcb5e133c2de2484a76759682"}
	"packages.holos.run/coredns@v0": tested: {version: "v0.1.0", digest: "sha256:3837bb8fa043ac831ee40c7ecaf4b024ed4778500f901766446b7735692dccc8"}
	"packages.holos.run/gateway-api@v0": tested: {version: "v0.1.0", digest: "sha256:ec4027eada6980801d5d6494bd255ef3ba3813b6066c714e1b65355aca324a9c"}
	"packages.holos.run/istio-base@v0": tested: {version: "v0.1.0", digest: "sha256:5ec914c71ffdf21d87d7ebbc83c791715d410758f7473e3fc00b1044022cdc4c"}
	"packages.holos.run/istio-cni@v0": tested: {version: "v0.1.0", digest: "sha256:3dd705e845319b1eb9989f57e9021d751f53dea14ab8aef1f8100a02b6b5ed49"}
	"packages.holos.run/istiod@v0": tested: {version: "v0.1.0", digest: "sha256:29b95dc75a0661b85e228dffa3e278fd99cff048af35ee6a34586305a38e3f1c"}
	"packages.holos.run/network-cilium@v0": {
		package: {min: "v0.1.0", before: "v0.2.0"}
		tested: {version: "v0.1.0", digest: "sha256:1a1f9a569d24b0769804cc104692a76ddde5a4b8cef46ae5aeb9ddcb8e4f21ab"}
	}
	"packages.holos.run/network-istio@v0": {
		package: {min: "v0.1.0", before: "v0.2.0"}
		tested: {version: "v0.1.0", digest: "sha256:7faa5ebaefd3aa5bb9821dd056fe90d9132984651a0c206fb13790dd3754df57"}
	}
	"packages.holos.run/ztunnel@v0": tested: {version: "v0.1.0", digest: "sha256:710d38b8aaa17cb23697b4216edb8057a8d3262c30d534c4df8ef3a85e63c4af"}
}
