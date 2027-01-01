#!/usr/bin/env bash
#
# Installs the packages ingress-gateway and trust-manager on a new kind cluster, with the
# packages that they need. It asks the gateway as a client in the cluster, and as a load
# balancer outside that sends the PROXY protocol header. Then it removes the cluster.
#
#   test/ingress-gateway.sh
#
# It takes the packages from this repository, and needs docker, kind, kubectl and cue. The
# network of kind obeys a NetworkPolicy.

set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

# where the packages find the shared module
export CUE_REGISTRY=${CUE_REGISTRY:-packages.holos.run=quay.io/holos-run}

cluster=foundation-ingress-gateway
balancer=$cluster-balancer
curl=docker.io/curlimages/curl:8.11.1@sha256:c1fe1679c34d9784c1b0d1e5f62ac0a79fca01fb6377cdd33e90473c6f9f9a69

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

# render <directory> [<config>] prints the objects of a component.
render() (
	cd "packages/$1"
	cue export . --out json --expression "{
		apiVersion: \"v1\"
		kind:       \"List\"
		items: [for T in (#Component & {config: ${2:-_}}).taskSet.spec.tasks if T.kind == \"Resources\" for Objects in T.resources for O in Objects {O}]
	}"
)

# install <directory> [<config>] applies a component until there is no error, since an
# object can come before its namespace or its webhook.
install() {
	render "$@" >"$tmp/objects.json"
	retry 120 kubectl apply --server-side --filename "$tmp/objects.json" || fail "$1 does not apply"
	step "applied $1"
}

# inside <port> <url> [<curl option>...] prints the status that a pod gets from the Service of the
# gateway.
inside() {
	kubectl exec --namespace test client -- curl --silent --show-error --max-time 3 --cacert /ca/ca.crt \
		--output /dev/null --write-out '%{http_code}' --connect-to "::ingress-istio.istio-ingress:$1" "${@:3}" "https://$2"
}

# outside <client> <url> [<curl option>...] prints the answer that the load balancer gets when it
# names that client in the header.
outside() {
	docker exec "$balancer" curl --silent --show-error --max-time 3 --cacert /tmp/ca.crt \
		--connect-to "::$pod:8443" --haproxy-clientip "$1" "${@:3}" "https://$2"
}

# status <want> <client> <url> [<curl option>...] compares the status of the answer.
status() {
	local got
	got=$(outside "${@:2}" --output /dev/null --write-out '%{http_code}') || fail "no answer to ${*:2}"
	[[ $got == "$1" ]] || fail "${*:2} gives $got and not $1"
}

if grep -qx "$cluster" <<<"$(kind get clusters 2>&1)"; then
	fail "the kind cluster $cluster exists already; to remove it: kind delete cluster --name $cluster"
fi

tmp=$(mktemp -d)
export KUBECONFIG=$tmp/kubeconfig # leaves the user's own file alone

finish() {
	local code=$?
	if ((code)) && [[ -s $KUBECONFIG ]]; then
		kubectl get pods,services,certificates --all-namespaces || true
		kubectl get gateways,httproutes,bundles --all-namespaces --output yaml || true
		kubectl get events --all-namespaces --field-selector type=Warning --sort-by .lastTimestamp | tail -n 30 || true
		kubectl logs --namespace istio-ingress deployment/ingress-istio --tail 30 || true
	fi >&2
	docker rm --force "$balancer" >/dev/null 2>&1 || true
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

docker run --detach --name "$balancer" --network kind --user root --cap-add NET_ADMIN --entrypoint sleep "$curl" infinity >/dev/null
address() {
	docker inspect "$1" --format '{{.NetworkSettings.Networks.kind.IPAddress}}'
}
docker exec "$balancer" ip route add "$(kubectl get nodes --output jsonpath='{.items[0].spec.podCIDR}')" via "$(address "$cluster-control-plane")"

install cert-manager/crds
install cert-manager
install cluster-ca
install trust-manager/crds
install trust-manager
install gateway-api
install istio-base
install istiod
# gateway [<settings>] installs the gateway.
gateway() {
	install ingress-gateway "{
		issuerRef: {kind: \"ClusterIssuer\", name: \"cluster-ca\"}
		listeners: {
			https: hostname: \"*.example.com\"
			sites: hostname: \"*.sites.example.com\"
			pass: {hostname: \"pass.example.com\", passthrough: true}
		}
		proxyProtocol: from: [\"$(address "$balancer")/32\"]
		restricted: connectors: {
			addresses: [\"198.51.100.0/24\"]
			hosts: \"api.example.com\": paths: [\"/mcp\"]
			hosts: \"login.example.com\": {paths: [\"/upload/*\"], methods: [\"POST\"]}
		}
		${1:-}
	}"
}
# 203.0.113.0/24 has everybody else, and 198.51.100.0/24 the clients that reach some paths alone.
gateway
retry 60 kubectl apply --filename test/ingress-gateway.yaml || fail "the webhook of trust-manager does not answer"
kubectl wait --for=condition=Programmed gateway/ingress --namespace istio-ingress --timeout=2m || fail "there is no gateway"
kubectl rollout status deployment/ingress-istio --namespace istio-ingress --timeout=2m || fail "the gateway does not start"
kubectl wait --for=condition=Ready pod --all --namespace test --timeout=2m || fail "the client has no certificate authority"
step "the gateway runs"

pod=$(kubectl get endpointslices --namespace istio-ingress --selector kubernetes.io/service-name=gateway-pods --output jsonpath='{.items[0].endpoints[0].addresses[0]}')
kubectl get configmap cluster-ca --namespace test --output jsonpath='{.data.ca\.crt}' | docker exec --interactive "$balancer" tee /tmp/ca.crt >/dev/null

is() {
	[[ $("${@:2}") == "$1" ]]
}
retry 30 is 200 inside 443 api.example.com/ || fail "a pod gets no answer over TLS"
is 200 inside 443 page.sites.example.com/ || fail "a pod does not reach a name under sites"
retry 60 is 200 inside 443 pass.example.com/ || fail "the TLS of a listener with passthrough does not reach the Service"
is 404 inside 443 stranger.example.com/ || fail "a namespace without the label has a route"
step "a pod reaches the gateway, and trusts it by the Bundle"

retry 30 outside 203.0.113.7 api.example.com/ >/dev/null || fail "the load balancer gets no answer"
code=0
inside 8443 api.example.com/ --haproxy-clientip 203.0.113.7 >/dev/null 2>&1 || code=$?
((code == 28)) || fail "a pod gets no timeout on the port of the load balancer, but the exit code $code"
if docker exec "$balancer" curl --silent --max-time 3 --cacert /tmp/ca.crt --connect-to "::$pod:8443" https://api.example.com/; then
	fail "the port of the load balancer takes a connection without the header"
fi
step "only the load balancer reaches its port, and only with the header"

# The second address is one that the client claims by itself.
got=$(outside 203.0.113.7 'api.example.com/header?key=X-Forwarded-For' --header 'X-Forwarded-For: 198.51.100.7')
[[ $got == *203.0.113.7 ]] || fail "the application sees $got and not the address of the client"
status 200 203.0.113.7 login.example.com/admin
status 200 203.0.113.7 page.sites.example.com/
status 200 203.0.113.7 pass.example.com/
if outside 198.51.100.7 pass.example.com/ >/dev/null 2>&1; then
	fail "a restricted client reaches a listener with passthrough"
fi
status 200 198.51.100.7 api.example.com/mcp
status 200 198.51.100.7 api.example.com:443/mcp
status 200 198.51.100.7 login.example.com/upload/a --request POST
status 403 198.51.100.7 login.example.com/upload/a
status 403 198.51.100.7 login.example.com/admin
status 403 198.51.100.7 api.example.com/
status 403 198.51.100.7 api.example.com/mcp/
status 403 198.51.100.7 api.example.com/mcp/../admin --path-as-is
status 403 198.51.100.7 login.example.com/upload/../admin --path-as-is --request POST
status 403 198.51.100.7 login.example.com/upload/%2e%2e/admin --path-as-is --request POST
status 403 198.51.100.7 page.sites.example.com/
status 403 198.51.100.7 login.example.com/admin --header 'X-Forwarded-For: 203.0.113.7'
status 403 198.51.100.7 api.example.com/mcp --header 'Host: login.example.com'
step "a restricted client reaches its paths alone"

# Now everybody else is refused. 192.0.2.0/24 has the strangers.
gateway "allowed: [\"203.0.113.0/24\", \"$(kubectl get nodes --output jsonpath='{.items[0].spec.podCIDR}')\"], traceRefusals: true"
refused() {
	outside 192.0.2.7 api.example.com/ | grep -q '^Request ID: '
}
retry 30 refused || fail "a stranger gets no 403 with an ID"
# The stranger claims another address and an ID by itself.
outside 192.0.2.7 'api.example.com/a?token=secret' --include \
	--header 'X-Forwarded-For: 203.0.113.7' --header 'X-Request-Id: forged' | tr -d '\r' >"$tmp/refusal"
id=$(sed -n 's/^x-request-id: //p' "$tmp/refusal")
[[ $(head -n 1 "$tmp/refusal") == *403* && $id == *-*-*-*-* ]] || fail "no 403 with an ID: $(<"$tmp/refusal")"
grep -qx "Request ID: $id" "$tmp/refusal" || fail "the text has another ID than the header: $(<"$tmp/refusal")"
if outside 192.0.2.8 pass.example.com/ >/dev/null 2>&1; then
	fail "a stranger reaches a listener with passthrough"
fi
status 200 203.0.113.7 api.example.com/allowed
status 200 203.0.113.7 pass.example.com/
status 200 198.51.100.7 api.example.com/mcp
status 403 198.51.100.7 api.example.com/
is 200 inside 443 api.example.com/ || fail "a pod is refused"

# logged <jq filter> succeeds when a line of the log has it.
logged() {
	kubectl logs --namespace istio-ingress deployment/ingress-istio | grep '^{' >"$tmp/log"
	jq --exit-status --slurp "any($1)" "$tmp/log"
}
retry 30 logged ".[]; .request_id == \"$id\" and .client_address == \"192.0.2.7\" and .host == \"api.example.com\" and .path == \"/a\"" ||
	fail "the log does not have the address for the ID $id: $(<"$tmp/log")"
retry 30 logged '.[]; .client_address == "192.0.2.8" and .server_name == "pass.example.com"' ||
	fail "the log does not have the refused connection: $(<"$tmp/log")"
if grep -e secret -e forged -e 203.0.113 "$tmp/log"; then
	fail "the log has a token, a forged ID or a client that was not refused"
fi
step "a stranger gets an ID, and the log has its address"

step "PASS"
