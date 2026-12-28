module: "packages.holos.run/network-cilium@v0"
language: version: "v0.17.1"
source: kind:      "self"
deps: {
	"packages.holos.run/cert-manager@v0": v: "v0.1.0"
	"packages.holos.run/cilium@v0": v:       "v0.1.0"
	"packages.holos.run/cluster-ca@v0": v:   "v0.1.0"
	"packages.holos.run/coredns@v0": v:      "v0.1.0"
	"packages.holos.run/gateway-api@v0": v:  "v0.1.0"
}
custom: "holos.run/meta-package@v0": components: {
	"packages.holos.run/cert-manager@v0": {
		upstream: {min: "1.20.0", before: "2.0.0"}
		tested: {version: "v0.1.0", digest: "sha256:ebea4789d9080a113522cf570fd684ba4b52dffc802112dcc535d42611ea76ca"}
	}
	"packages.holos.run/cilium@v0": {
		upstream: {min: "1.18.0", before: "1.19.0"}
		tested: {version: "v0.1.0", digest: "sha256:514127aee5873ab3b5876c8172df48aca21c3b76ffd5f210b6816aa91200c72b"}
	}
	"packages.holos.run/cluster-ca@v0": {
		package: {min: "v0.1.0", before: "v1.0.0"}
		tested: {version: "v0.1.0", digest: "sha256:1f2e8641fb98006fa63d15434608b471e480fc2fcb5e133c2de2484a76759682"}
	}
	"packages.holos.run/coredns@v0": {
		upstream: {min: "1.48.0", before: "2.0.0"}
		tested: {version: "v0.1.0", digest: "sha256:3837bb8fa043ac831ee40c7ecaf4b024ed4778500f901766446b7735692dccc8"}
	}
	"packages.holos.run/gateway-api@v0": {
		upstream: {min: "1.5.0", before: "2.0.0"}
		tested: {version: "v0.1.0", digest: "sha256:ec4027eada6980801d5d6494bd255ef3ba3813b6066c714e1b65355aca324a9c"}
	}
}
