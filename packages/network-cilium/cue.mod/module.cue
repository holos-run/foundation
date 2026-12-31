module: "packages.holos.run/network-cilium@v0"
language: version: "v0.17.1"
source: kind:      "self"
deps: {
	"packages.holos.run/cert-manager@v0": v: "v0.7.0"
	"packages.holos.run/cilium@v0": v:       "v0.7.0"
	"packages.holos.run/cluster-ca@v0": v:   "v0.5.0"
	"packages.holos.run/coredns@v0": v:      "v0.6.0"
	"packages.holos.run/gateway-api@v0": v:  "v0.5.0"
	"packages.holos.run/shape@v0": v:        "v0.5.0"
}
custom: "holos.run/meta-package@v0": components: {
	"packages.holos.run/cert-manager@v0": {
		upstream: {min: "1.20.0", before: "2.0.0"}
		tested: {version: "v0.7.0", digest: "sha256:a85cd5be2aec67729f1964298364ff8b401f8589fa9a310de7049118bf50538f"}
	}
	"packages.holos.run/cilium@v0": {
		upstream: {min: "1.18.0", before: "1.21.0"}
		tested: {version: "v0.7.0", digest: "sha256:0962aa00f9f38e5058471be3ffb33144c4d30fc6a9c7aa153d4916e706e872c2"}
	}
	"packages.holos.run/cluster-ca@v0": {
		package: {min: "v0.5.0", before: "v1.0.0"}
		tested: {version: "v0.5.0", digest: "sha256:9cbe060198668e719921d26c6194702b03569a10ca6eebed329903758de671d0"}
	}
	"packages.holos.run/coredns@v0": {
		upstream: {min: "1.48.0", before: "1.51.0"}
		tested: {version: "v0.6.0", digest: "sha256:916bd474871df05eeade9d205af8ede9f93405614d9539420c3ffa033e964af4"}
	}
	"packages.holos.run/gateway-api@v0": {
		upstream: {min: "1.5.0", before: "2.0.0"}
		tested: {version: "v0.5.0", digest: "sha256:bbb463043a6b079982f0c549be0511862433b1617a0ce2b8d9990f05017636e7"}
	}
	"packages.holos.run/shape@v0": tested: {version: "v0.5.0", digest: "sha256:4ce9831ab874dba30fa59aea810203d85c72c7626e7106d71db1dd88d24de658"}
}
