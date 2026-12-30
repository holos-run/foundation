#!/usr/bin/env bash
#
# Installs the packages cloudnative-pg and rustfs on a new kind cluster, with the packages
# that they need. It writes a row into a database and an object into a bucket, replaces the
# pods, and reads both again. Then it removes the cluster.
#
#   test/data-services.sh
#
# It takes the packages from this repository, and needs docker, kind, kubectl, cue, jq
# and curl 7.88 or later.

set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

# for a package that imports the shared module
export CUE_REGISTRY=${CUE_REGISTRY:-packages.holos.run=quay.io/holos-run}

cluster=foundation-data-services
forward=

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

# sql <query> asks the database as its superuser, in its pod.
sql() {
	kubectl exec --namespace test db-1 --container postgres -- psql --no-psqlrc --tuples-only --no-align --command "$1" app
}

# s3 <method> <path> [<curl option>...] calls RustFS through a port-forward of its own, with
# the generated keys, which stay out of the arguments.
s3() {
	local method=$1 path=$2 keys
	shift 2
	keys=$(kubectl get secret rustfs-root --namespace rustfs --output go-template='{{.data.RUSTFS_ACCESS_KEY | base64decode}}:{{.data.RUSTFS_SECRET_KEY | base64decode}}') || return
	curl --silent --show-error --fail --max-time 10 --request "$method" --aws-sigv4 aws:amz:us-east-1:s3 \
		--config - "$@" "http://127.0.0.1:$port$path" <<<"user = \"$keys\""
}

# forward takes a free port, since another program can have any fixed one, such as a
# port-forward to another cluster.
forward() {
	: >"$tmp/forward" # without the port of the last one
	kubectl port-forward --namespace rustfs service/rustfs-svc :9000 >"$tmp/forward" 2>&1 &
	forward=$!
	retry 30 grep -q '^Forwarding from 127.0.0.1:' "$tmp/forward" || fail "there is no way to RustFS"
	port=$(sed -n 's/^Forwarding from 127.0.0.1:\([0-9]*\) .*/\1/p' "$tmp/forward")
	retry 30 curl --silent --fail --max-time 2 "http://127.0.0.1:$port/health/ready" || fail "RustFS does not answer"
}

if grep -qx "$cluster" <<<"$(kind get clusters 2>&1)"; then
	fail "the kind cluster $cluster exists already; to remove it: kind delete cluster --name $cluster"
fi

tmp=$(mktemp -d)
export KUBECONFIG=$tmp/kubeconfig # leaves the user's own file alone

finish() {
	local code=$?
	[[ -z $forward ]] || kill "$forward" 2>/dev/null || true
	if ((code)) && [[ -s $KUBECONFIG ]]; then
		kubectl get pods,persistentvolumeclaims --all-namespaces || true
		kubectl get certificates,externalsecrets,clusters.postgresql.cnpg.io --all-namespaces || true
		kubectl get events --all-namespaces --field-selector type=Warning --sort-by .lastTimestamp | tail -n 30 || true
		kubectl logs --namespace cnpg-system deployment/cloudnative-pg --tail 30 || true
		kubectl logs --namespace rustfs deployment/rustfs --tail 30 || true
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

install cloudnative-pg crds
install cloudnative-pg
install rustfs
kubectl rollout status deployment --namespace cnpg-system --timeout=3m || fail "the operator does not start"
step "the operator of CloudNativePG runs"

# The webhooks go through the certificate that cert-manager made. The API server refuses the
# Cluster when it does not trust it.
retry 60 kubectl apply --filename test/data-services.yaml || fail "the webhook does not answer"
if out=$(kubectl patch cluster.postgresql.cnpg.io db --namespace test --type merge --patch '{"spec": {"storage": {"size": "much"}}}' 2>&1); then
	fail "the webhook takes a database with a size that is no size"
fi
# This text is in the code of the webhook, and not in the CRD.
[[ $out == *"Size value isn't valid"* ]] || fail "not the webhook refused it: $out"
step "the webhook refuses a wrong database"
if kubectl get secret cnpg-ca-secret --namespace cnpg-system >/dev/null 2>&1; then
	fail "the operator made a certificate authority of its own"
fi

kubectl wait --for=condition=Ready cluster.postgresql.cnpg.io/db --namespace test --timeout=3m || fail "the database does not start"
sql "CREATE TABLE test AS SELECT 'kept' AS word" || fail "the database takes no write"
pod=$(kubectl get pod db-1 --namespace test --output jsonpath='{.metadata.uid}')
kubectl delete pod db-1 --namespace test
row_is_there() {
	[[ $(kubectl get pod db-1 --namespace test --output jsonpath='{.metadata.uid}') != "$pod" ]] &&
		[[ $(sql "SELECT word FROM test") == kept ]]
}
retry 120 row_is_there || fail "the row is gone with the pod"
step "a new pod of the database has the row"

kubectl rollout status deployment --namespace rustfs --timeout=3m || fail "RustFS does not start"
forward
[[ $(curl --silent --output /dev/null --write-out '%{http_code}' --request PUT "http://127.0.0.1:$port/test") == 403 ]] ||
	fail "RustFS makes a bucket for somebody without a key"
s3 PUT /test || fail "RustFS makes no bucket"
s3 PUT /test/word --data-binary kept || fail "RustFS takes no object"
kill "$forward"
forward=
kubectl delete pod --namespace rustfs --selector app.kubernetes.io/name=rustfs
kubectl rollout status deployment --namespace rustfs --timeout=3m || fail "RustFS does not start again"
forward
[[ $(s3 GET /test/word) == kept ]] || fail "the object is gone with the pod"
step "a new pod of RustFS has the object"

# The keys belong to the data on the volume, so a new ExternalSecret must not change them.
kubectl get secret rustfs-root --namespace rustfs --output jsonpath='{.data}' >"$tmp/keys"
[[ $(jq length "$tmp/keys") == 3 ]] || fail "RustFS does not have three keys"
kubectl delete externalsecret rustfs-root --namespace rustfs
install rustfs
kubectl wait --for=condition=Ready externalsecret/rustfs-root --namespace rustfs --timeout=1m ||
	fail "the new ExternalSecret is not ready"
kubectl get secret rustfs-root --namespace rustfs --output jsonpath='{.data}' | cmp - "$tmp/keys" ||
	fail "a new ExternalSecret changes the keys"
step "the keys stay when the ExternalSecret is made again"

step "PASS"
