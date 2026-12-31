#!/usr/bin/env bash
#
# Installs the package cilium with its option clusterPool on a new kind cluster whose control
# plane gives no Node a range of pod addresses. Pods on two nodes reach each other with
# addresses that Cilium's operator gave. Then it removes the cluster.
#
#   test/cilium.sh
#
# It takes the packages from this repository, and needs docker, kind, kubectl and cue.

set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

# where the packages find the shared module
export CUE_REGISTRY=${CUE_REGISTRY:-packages.holos.run=quay.io/holos-run}

cluster=foundation-cilium
# not the range of kind, and a size that is not the chart's default
range=10.77.0.0/16
size=25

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

# install <directory> [<config>] applies a component until there is no error, since an
# object can come before the CRD that it needs.
install() {
	(
		cd "packages/$1"
		cue export . --out json --expression "{
			apiVersion: \"v1\"
			kind:       \"List\"
			items: [for T in (#Component & {config: ${2:-_}}).taskSet.spec.tasks if T.kind == \"Resources\" for Objects in T.resources for O in Objects {O}]
		}"
	) >"$tmp/objects.json"
	retry 60 kubectl apply --server-side --filename "$tmp/objects.json" || fail "$1 does not apply"
	step "applied $1"
}

if grep -qx "$cluster" <<<"$(kind get clusters 2>&1)"; then
	fail "the kind cluster $cluster exists already; to remove it: kind delete cluster --name $cluster"
fi

tmp=$(mktemp -d)
export KUBECONFIG=$tmp/kubeconfig # leaves the user's own file alone

finish() {
	local code=$?
	if ((code)) && [[ -s $KUBECONFIG ]]; then
		kubectl get nodes,pods --all-namespaces --output wide || true
		kubectl get ciliumnodes --output yaml || true
		kubectl get events --all-namespaces --field-selector type=Warning --sort-by .lastTimestamp | tail -n 30 || true
		kubectl logs --namespace kube-system deployment/cilium-operator --tail 30 || true
	fi >&2
	kind delete cluster --name "$cluster" || code=1
	rm -rf "$tmp"
	exit "$code"
}
trap finish EXIT
trap 'exit 130' INT

# helm.kubeVersion in each package.yaml names the same version. kubeadm turns on
# allocate-node-cidrs, since kind gives it a range for pods.
kind create cluster --name "$cluster" \
	--image kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5 \
	--config - <<EOF
apiVersion: kind.x-k8s.io/v1alpha4
kind: Cluster
networking:
  disableDefaultCNI: true
  kubeProxyMode: none
kubeadmConfigPatches:
  - |
    kind: ClusterConfiguration
    controllerManager:
      extraArgs:
        - {name: allocate-node-cidrs, value: "false"}
nodes: [{role: control-plane}, {role: worker}, {role: worker}]
EOF
step "made the cluster"

ranges=$(kubectl get nodes --output jsonpath='{range .items[*]}{.spec.podCIDR}{.spec.podCIDRs}{end}')
[[ -z $ranges ]] || fail "the Nodes have the ranges $ranges"
step "no Node has a range"

# Hubble's certificates need the type alone. Nothing issues them here, so its relay does
# not start, and Cilium does not wait for it.
install cert-manager/crds
install cilium "{
	values: k8sServiceHost: \"$cluster-control-plane\"
	options: clusterPool: ipam: operator: {
		clusterPoolIPv4PodCIDRList: \"$range\"
		clusterPoolIPv4MaskSize:    $size
	}
}"
kubectl rollout status daemonset/cilium --namespace kube-system --timeout=4m || fail "Cilium does not start"
kubectl wait --for=condition=Ready node --all --timeout=1m || fail "a Node is not ready"

# One pod on each worker. They keep off the control plane by its taint.
kubectl apply --filename - <<'EOF'
apiVersion: apps/v1
kind: DaemonSet
metadata: {name: web, namespace: default}
spec:
  selector: {matchLabels: {app: web}}
  template:
    metadata: {labels: {app: web}}
    spec:
      containers:
        - name: web
          image: registry.k8s.io/e2e-test-images/agnhost:2.53@sha256:99c6b4bb4a1e1df3f0b3752168c89358794d02258ebebc26bf21c29399011a85
          args: [netexec, --http-port=8080]
          readinessProbe: {httpGet: {path: /healthz, port: 8080}}
EOF
kubectl rollout status daemonset/web --timeout=2m || fail "the pods do not start"

ranges=$(kubectl get nodes --output jsonpath='{range .items[*]}{.spec.podCIDR}{.spec.podCIDRs}{end}')
[[ -z $ranges ]] || fail "the Nodes have the ranges $ranges now"

ranges=$(kubectl get ciliumnodes --output jsonpath='{range .items[*]}{.metadata.name} {.spec.ipam.podCIDRs[*]}{"\n"}{end}')
printf '%s\n' "$ranges"
[[ $(grep -cE " 10\.77\.[0-9]+\.[0-9]+/$size\$" <<<"$ranges") == 3 ]] || fail "the operator did not give each node one range"
[[ $(cut -d ' ' -f 2 <<<"$ranges" | sort -u | wc -l) == 3 ]] || fail "two nodes have the same range"
step "the operator gave each node a range of its own"

pods=$(kubectl get pods --selector app=web --output jsonpath='{range .items[*]}{.metadata.name} {.status.podIP} {.spec.nodeName}{"\n"}{end}')
printf '%s\n' "$pods"
[[ $(cut -d ' ' -f 3 <<<"$pods" | sort -u | wc -l) == 2 ]] || fail "the pods are not on two nodes"
while read -r from _ node; do
	while read -r to address other; do
		[[ $from != "$to" ]] || continue
		[[ $address == 10.77.* ]] || fail "$to has the address $address, which is not in $range"
		got=$(kubectl exec "$from" -- curl --silent --show-error --max-time 5 "http://$address:8080/hostname" </dev/null) || fail "$from on $node does not reach $to on $other"
		[[ $got == "$to" ]] || fail "$from asked $to, and $got answered"
		step "$from on $node reaches $to on $other at $address"
	done <<<"$pods"
done <<<"$pods"

step "PASS"
