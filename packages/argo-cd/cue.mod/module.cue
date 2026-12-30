module: "packages.holos.run/argo-cd@v0"
language: version: "v0.17.1"
source: kind:      "self"
deps: "packages.holos.run/package@v0": v: "v0.2.0"
custom: "holos.run/package@v0": upstream: {
	sha256:  "7968492da54e6185dfcdb87d51b15cea29b8a07025e263111d20bc77a2e5fb43"
	url:     "https://github.com/argoproj/argo-helm/releases/download/argo-cd-10.20.14/argo-cd-10.20.14.tgz"
	version: "10.20.14"
}
