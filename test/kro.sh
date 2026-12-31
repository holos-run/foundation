#!/usr/bin/env bash
#
# Installs the package kro on a new kind cluster. A definition makes a kind, and an instance of it
# makes its objects once KRO has the rights. Then the admission policies refuse what they should,
# and the script removes the cluster.
#
#   test/kro.sh
#
# It takes the package from this repository, and needs docker, kind, kubectl and cue.

set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

# where the packages find the shared module
export CUE_REGISTRY=${CUE_REGISTRY:-packages.holos.run=quay.io/holos-run}

cluster=foundation-kro
argo=system:serviceaccount:argocd:argocd-application-controller
kro=system:serviceaccount:kro:kro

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

# install [<directory>] applies a component of the package with its defaults, until there is no error.
install() {
	(cd packages/kro && cue export "./${1:-}" --out json --expression '{
		apiVersion: "v1"
		kind:       "List"
		items: [for T in #Component.taskSet.spec.tasks if T.kind == "Resources" for Objects in T.resources for O in Objects {O}]
	}') >"$tmp/objects.json"
	retry 60 kubectl apply --server-side --filename "$tmp/objects.json" || fail "kro ${1:-} does not apply"
	step "applied kro ${1:-}"
}

# refused <text> <command>... succeeds when the command fails and says the text.
refused() {
	local out
	if out=$("${@:2}" 2>&1); then
		printf 'not refused: %s\n' "$out" && return 1
	fi
	grep -qF -- "$1" <<<"$out" || { printf '%s\n' "$out" && return 1; }
}

is() {
	[[ $("${@:2}") == "$1" ]] || { "${@:2}" && return 1; }
}

if grep -qx "$cluster" <<<"$(kind get clusters 2>&1)"; then
	fail "the kind cluster $cluster exists already; to remove it: kind delete cluster --name $cluster"
fi

tmp=$(mktemp -d)
export KUBECONFIG=$tmp/kubeconfig # leaves the user's own file alone

finish() {
	local code=$?
	if ((code)) && [[ -s $KUBECONFIG ]]; then
		kubectl get pods --all-namespaces || true
		kubectl get resourcegraphdefinitions,graphrevisions,greetings --all-namespaces --output yaml | grep -v '^ *f:' || true
		kubectl logs --namespace kro deployment/kro --tail 40 || true
	fi >&2
	kind delete cluster --name "$cluster" || code=1
	rm -rf "$tmp"
	exit "$code"
}
trap finish EXIT
trap 'exit 130' INT

# helm.kubeVersion in package.yaml names the same version.
kind create cluster --name "$cluster" --wait 2m \
	--image kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5
step "made the cluster"

install crds
install
kubectl rollout status deployment/kro --namespace kro --timeout=2m || fail "KRO does not start"
for p in kro-definition-guard kro-write-guard; do
	kubectl wait --for=jsonpath='{.status.observedGeneration}'=1 "validatingadmissionpolicy/$p" --timeout=30s
	warnings=$(kubectl get validatingadmissionpolicy "$p" --output jsonpath='{.status.typeChecking.expressionWarnings}')
	[[ -z $warnings ]] || fail "$p has warnings: $warnings"
done
step "KRO runs"

# Argo CD's account, with the rights that it has on a cluster.
kubectl create clusterrolebinding argocd --clusterrole cluster-admin --user "$argo"
kubectl create namespace test
# A policy holds a moment after it is written.
retry 30 refused "Only Argo CD may write a ResourceGraphDefinition" kubectl create --dry-run=server --filename test/kro.yaml ||
	fail "an administrator can write a definition"
kubectl create --as "$argo" --filename test/kro.yaml || fail "Argo CD can not write a definition"
# kubectl create clusterrole wants the kind to exist.
kubectl apply --filename - <<-END
	apiVersion: rbac.authorization.k8s.io/v1
	kind: ClusterRole
	metadata: {name: greetings, labels: {rbac.kro.run/aggregate-to-controller: "true"}}
	rules: [{apiGroups: [test.example.com], resources: [greetings, greetings/status], verbs: [get, list, watch, update, patch]}]
END
retry 90 kubectl wait --for=condition=Ready resourcegraphdefinition/greeting --timeout=1s || fail "KRO does not make the kind"
step "KRO made the kind of a definition"

greeting() {
	kubectl apply --filename - <<-END
		apiVersion: test.example.com/v1alpha1
		kind: Greeting
		metadata: {name: hello, namespace: test}
		spec: {text: "$1"}
	END
}
retry 30 greeting hello || fail "nobody can make an instance"
retry 60 is hello kubectl get configmap hello --namespace test --output jsonpath='{.data.text}' || fail "KRO does not make the ConfigMap"
! kubectl get resourcequota hello --namespace test 2>/dev/null || fail "KRO makes a kind that no role gives it"
kubectl create clusterrole quotas --verb get,list,watch,create,update,patch,delete --resource resourcequotas
kubectl label clusterrole quotas rbac.kro.run/aggregate-to-controller=true
retry 120 is 3 kubectl get resourcequota hello --namespace test --output jsonpath='{.spec.hard.pods}' || fail "KRO does not make a kind that a role gives it"
greeting bye
retry 60 is bye kubectl get configmap hello --namespace test --output jsonpath='{.data.text}' || fail "KRO does not change the ConfigMap"
step "an instance makes its objects, of the kinds that KRO has rights for"

as_kro() { kubectl --as "$kro" --dry-run=server "$@"; }
made="which have the label applyset.kubernetes.io/part-of"
kubectl create configmap mine --namespace test --from-literal a=b
refused "$made" as_kro create configmap other --namespace test || fail "KRO can make an object of no instance"
refused "$made" as_kro delete configmap mine --namespace test || fail "KRO can delete an object that it did not make"
refused "$made" as_kro patch configmap mine --namespace test --type merge --patch '{"data":{"a":"c"}}' || fail "KRO can change an object that it did not make"
as_kro delete configmap hello --namespace test || fail "KRO can not delete what it made"
refused "which have the label kro.run/owned" as_kro delete customresourcedefinition graphs.kro.run || fail "KRO can delete a CRD that it did not make"
refused "KRO writes a Lease in its own namespace alone" as_kro create --filename - <<-END || fail "KRO can take the Lease of another program"
	apiVersion: coordination.k8s.io/v1
	kind: Lease
	metadata: {name: kube-scheduler, namespace: kube-system}
END
revision=$(kubectl get graphrevisions --output name | head -n 1)
[[ -n $revision ]] || fail "there is no revision"
refused "Only KRO may write a GraphRevision" kubectl delete "$revision" --as "$argo" --dry-run=server || fail "Argo CD can write a revision"
refused "Only Argo CD may write a ResourceGraphDefinition" kubectl annotate resourcegraphdefinition greeting a=b --as "$kro" --dry-run=server ||
	fail "KRO can change a definition"
step "the policies refuse what is not KRO's"

kubectl delete greeting hello --namespace test --timeout=60s || fail "KRO does not let go of an instance"
retry 60 refused NotFound kubectl get configmap hello --namespace test || fail "KRO leaves the objects of an instance behind"
kubectl get configmap mine --namespace test
kubectl delete resourcegraphdefinition greeting --as "$argo" --cascade foreground --timeout=60s || fail "a definition does not go away"
kubectl get customresourcedefinition greetings.test.example.com || fail "the kind went away with its definition"
step "KRO removes the objects with their instance, and keeps the kind"

step "PASS"
