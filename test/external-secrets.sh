#!/usr/bin/env bash
#
# Installs the package external-secrets on a new kind cluster, with the packages that it
# needs, and makes a Secret with a generated password. Then it removes the cluster.
#
#   test/external-secrets.sh
#
# It takes the packages from this repository, and needs docker, kind, kubectl and cue.

set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

# for a package that imports the shared module
export CUE_REGISTRY=${CUE_REGISTRY:-packages.holos.run=quay.io/holos-run}

cluster=foundation-external-secrets

step() {
	printf '%4ds  %s\n' "$SECONDS" "$*"
}

fail() {
	step "FAIL: $*" >&2
	exit 1
}

# retry <seconds> <command> runs the command until it succeeds. After that time it
# prints the command's last output and fails.
retry() {
	local end=$((SECONDS + $1)) out
	shift
	until out=$("$@" 2>&1); do
		if ((SECONDS >= end)); then
			printf '%s\n' "$out" >&2
			return 1
		fi
		sleep 2
	done
}

# render <package> [<directory>] prints the objects of a component with its defaults.
render() (
	cd "packages/$1"
	cue export "./${2:-}" --out json --expression '{
		apiVersion: "v1"
		kind:       "List"
		items: [for T in #Component.taskSet.spec.tasks if T.kind == "Resources" for Objects in T.resources for O in Objects {O}]
	}'
)

# install <package> [<directory>] applies a component until there is no error, since an
# object can come before its namespace or its webhook.
install() {
	render "$@" >"$tmp/objects.json"
	retry 120 kubectl apply --server-side --filename "$tmp/objects.json" || fail "$* does not apply"
	step "applied $*"
}

secret_is_made() {
	kubectl wait --for=condition=Ready externalsecret/password --namespace test --timeout=1s &&
		password=$(kubectl get secret password --namespace test --output jsonpath='{.data.password}' | base64 --decode) &&
		[[ $password =~ ^[a-zA-Z0-9]{42}$ ]]
}

if grep -qx "$cluster" <<<"$(kind get clusters 2>&1)"; then
	fail "the kind cluster $cluster exists already; to remove it: kind delete cluster --name $cluster"
fi

tmp=$(mktemp -d)
export KUBECONFIG=$tmp/kubeconfig # leaves the user's own file alone

finish() {
	local code=$?
	if ((code)) && [[ -s $KUBECONFIG ]]; then
		kubectl get pods,certificates --all-namespaces || true
		kubectl get events --all-namespaces --field-selector type=Warning --sort-by .lastTimestamp | tail -n 30 || true
		kubectl logs --namespace external-secrets deployment/external-secrets --tail 30 || true
	fi >&2
	kind delete cluster --name "$cluster" || code=1
	rm -rf "$tmp"
	exit "$code"
}
trap finish EXIT
trap 'exit 130' INT

# helm.kubeVersion in each package.yaml names the same version.
kind create cluster --name "$cluster" --wait 2m \
	--image kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5
step "made the cluster"

install cert-manager crds
install cert-manager
install cluster-ca
install external-secrets crds
install external-secrets
kubectl rollout status deployment --namespace external-secrets --timeout=3m ||
	fail "external-secrets does not start"
step "external-secrets runs"

# Every ExternalSecret goes through the webhook, and the API server refuses it when it
# does not trust the certificate.
retry 60 kubectl apply --filename test/external-secrets.yaml || fail "the webhook does not answer"
retry 60 secret_is_made || fail "there is no Secret with a generated password"
step "an ExternalSecret made a Secret with a generated password"

# The same ExternalSecret, with nothing to read.
if out=$(kubectl patch externalsecret password --namespace test --type merge --patch '{"spec": {"dataFrom": null}}' 2>&1); then
	fail "the webhook takes an ExternalSecret that reads nothing"
fi
[[ $out == *"denied the request"* ]] || fail "not the webhook refused it: $out"
step "the webhook refuses an ExternalSecret that reads nothing"

step "PASS"
