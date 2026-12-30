module: "packages.holos.run/foundation-shoal@v0"
language: version: "v0.17.1"
source: kind:      "self"
deps: {
	"packages.holos.run/cert-manager@v0": v:   "v0.4.0"
	"packages.holos.run/cilium@v0": v:         "v0.5.0"
	"packages.holos.run/cluster-ca@v0": v:     "v0.4.0"
	"packages.holos.run/coredns@v0": v:        "v0.5.0"
	"packages.holos.run/gateway-api@v0": v:    "v0.4.0"
	"packages.holos.run/istio-base@v0": v:     "v0.6.0"
	"packages.holos.run/istio-cni@v0": v:      "v0.7.0"
	"packages.holos.run/istiod@v0": v:         "v0.6.0"
	"packages.holos.run/network-cilium@v0": v: "v0.5.0"
	"packages.holos.run/network-istio@v0": v:  "v0.5.0"
	"packages.holos.run/package@v0": v:        "v0.3.0"
	"packages.holos.run/ztunnel@v0": v:        "v0.6.0"
}
custom: "holos.run/meta-package@v0": components: {
	"packages.holos.run/cert-manager@v0": tested: {version: "v0.4.0", digest: "sha256:15b17749e2495f6edfe84570d6a520af3601e1656742e37d9e16b5e8b2b50def"}
	"packages.holos.run/cilium@v0": tested: {version: "v0.5.0", digest: "sha256:f22b9faa2ca7aa6af28cda42b8d893ac7a8c75761247f8fa3b1184a8a03f29c0"}
	"packages.holos.run/cluster-ca@v0": tested: {version: "v0.4.0", digest: "sha256:b66fe87770479b8fafb9d8d59e5afcb70a7a0a0141995b87f4274b5ff37f3ff5"}
	"packages.holos.run/coredns@v0": tested: {version: "v0.5.0", digest: "sha256:55a820459552a5097fe6cad058911ef72f317a759e39e92d38ff8aa620ded92b"}
	"packages.holos.run/gateway-api@v0": tested: {version: "v0.4.0", digest: "sha256:7d8afec928d28e3a7d6b5fc74f903d79561d756ca78097512f4462c8c4e16847"}
	"packages.holos.run/istio-base@v0": tested: {version: "v0.6.0", digest: "sha256:f488f43d0b2a3bdc4ef8321d5281e859b10915082c82683d4ca087cf5887c08a"}
	"packages.holos.run/istio-cni@v0": tested: {version: "v0.7.0", digest: "sha256:021f9b45c5868f048fe96de185d8d2b0fa6bc3f540885955b269a30ffefae9d9"}
	"packages.holos.run/istiod@v0": tested: {version: "v0.6.0", digest: "sha256:b8b915458718248be7c435cd38619b2978251c3838f0f43f851723a079d27dbd"}
	"packages.holos.run/network-cilium@v0": {
		package: {min: "v0.5.0", before: "v0.6.0"}
		tested: {version: "v0.5.0", digest: "sha256:9ebd78fe0695490a0a30b46129dfcd1b0532b7605ecf2781eba421c6bf3bc375"}
	}
	"packages.holos.run/network-istio@v0": {
		package: {min: "v0.5.0", before: "v0.6.0"}
		tested: {version: "v0.5.0", digest: "sha256:d0c6ed8f9b1fd47da1ca9b1685ea847dd27331f6ce6b519c6e45a62a7f5245d9"}
	}
	"packages.holos.run/package@v0": tested: {version: "v0.3.0", digest: "sha256:f4dc046df109828a6c4fc08a7efe1f64f5b6b78a425e3a346794c619ac34e386"}
	"packages.holos.run/ztunnel@v0": tested: {version: "v0.6.0", digest: "sha256:761f4cff69051b60f0d8f9cbfd5f49c78eea25c36bd6afebe3458852fe830048"}
}
