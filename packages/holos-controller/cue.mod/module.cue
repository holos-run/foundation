module: "packages.holos.run/holos-controller@v0"
language: version: "v0.17.1"
source: kind:      "self"
deps: "packages.holos.run/shape@v0": v: "v0.5.0"
custom: "holos.run/package@v0": upstream: {
	sha256:  "61cf7aa76b3ba6c19969ee147bdcf8acdcf29e9016c691b799e12f4ab80ba590"
	url:     "https://raw.githubusercontent.com/holos-run/controller/v0.33.5/config/deploy/holos-controller/manager.yaml"
	version: "0.33.5"
}
