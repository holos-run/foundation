module: "packages.holos.run/aws-load-balancer-controller@v0"
language: version: "v0.17.1"
source: kind:      "self"
deps: "packages.holos.run/package@v0": v: "v0.4.0"
custom: "holos.run/package@v0": upstream: {
	sha256:  "a221ea52eecf64f9a9006b608c029fc8c263c2a289af035d267a9c57a116aa79"
	url:     "https://aws.github.io/eks-charts/aws-load-balancer-controller-3.8.0.tgz"
	version: "3.8.0"
}
