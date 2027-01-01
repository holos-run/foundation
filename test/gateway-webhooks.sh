#!/usr/bin/env bash
#
# Tries the setting `webhooks` of the package ingress-gateway on a new kind cluster. The API
# server calls each webhook by URL, through the gateway, and people reach a site through the
# same gateway at another address. A TCP proxy outside the cluster stands for the internal load
# balancer: it sends every connection to the node port. Then it removes the cluster.
#
#   test/gateway-webhooks.sh
#
# It takes the packages from this repository, and needs docker, kind, kubectl and cue.

set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

# where the packages find the shared module
export CUE_REGISTRY=${CUE_REGISTRY:-packages.holos.run=quay.io/holos-run}

cluster=gateway-webhooks
proxy=$cluster-proxy
client=$cluster-client
haproxy=docker.io/library/haproxy:3.2-alpine@sha256:8599e41b8a250dbec0e12c70f3a824cd3e447354aacc0083c27cfbec8cd0bcf5
curl=docker.io/curlimages/curl:8.11.1@sha256:c1fe1679c34d9784c1b0d1e5f62ac0a79fca01fb6377cdd33e90473c6f9f9a69
# The API server looks these names up in Docker's DNS, which has them while the proxy runs.
domain=webhooks.example.com
# The addresses of the two load balancers.
public=192.0.2.1
internal=192.0.2.2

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

# render <directory> [<config>] writes the objects of a component to a file.
render() {
	(
		cd "packages/$1"
		cue export . --out json --expression "{
			apiVersion: \"v1\"
			kind:       \"List\"
			items: [for T in (#Component & {config: ${2:-_}}).taskSet.spec.tasks if T.kind == \"Resources\" for Objects in T.resources for O in Objects {O}]
		}"
	) >"$tmp/${1//\//-}.json"
}

# apply <directory>... applies the rendered components until there is no error, since an object
# can come before its CRD or its namespace, and a node port can still be in use. istiod changes
# a field of its validators, so take it back.
apply() {
	local files=() p
	for p in "$@"; do files+=(--filename "$tmp/${p//\//-}.json"); done
	retry 120 kubectl apply --server-side --force-conflicts "${files[@]}" || fail "$* does not apply"
}

# webhooks <settings> renders and applies the packages that have webhooks, each with its URL.
webhooks() {
	local p
	for p in cert-manager external-secrets trust-manager istio-base istiod; do
		render "$p" "webhooks: {url: \"https://${p/istio-base/istiod}.$domain:9443\", $1}"
	done
	apply cert-manager external-secrets trust-manager istio-base istiod
}

# gateway [<settings>] renders and applies the gateway.
gateway() {
	render ingress-gateway "{
		issuerRef: {kind: \"ClusterIssuer\", name: \"cluster-ca\"}
		listeners: {
			https: hostname: \"*.example.com\"
			sites: hostname: \"*.sites.example.com\"
		}
		service: {
			type:                  \"LoadBalancer\"
			class:                 \"example.com/public\"
			nodePort:              30443
			annotations: \"example.com/scheme\": \"public\"
			externalTrafficPolicy: \"Local\"
		}
		// So the gateway has an AuthorizationPolicy, which is for every port.
		restricted: connectors: {
			addresses: [\"198.51.100.0/24\"]
			hosts: \"api.example.com\": paths: [\"/mcp\"]
		}
		${1:-}
	}"
	apply ingress-gateway
}

# ports <service> prints what the Service opens, and to whom.
ports() {
	kubectl get service "$1" --namespace istio-ingress \
		--output jsonpath='{.spec.type} {.spec.loadBalancerClass} {.metadata.annotations.example\.com/scheme} {range .spec.ports[*]}{.port}:{.nodePort} {end}'
}

is() {
	local got
	got=$("${@:2}") || return 1
	[[ $got == "$1" ]] || { echo "it is '$got' and not '$1'" && return 1; }
}

# ask <address:port> <host> [<curl option>...] prints the status that a client outside gets.
ask() {
	docker exec "$client" curl --silent --show-error --max-time 3 --cacert /tmp/ca.crt \
		--output /dev/null --write-out '%{http_code}' --connect-to "::$1" "${@:3}" "https://$2/"
}

# closed <address:port> succeeds when nothing takes a connection there.
closed() {
	local code=0
	ask "$1" api.example.com --insecure >/dev/null 2>&1 || code=$?
	((code == 7 || code == 28)) || { echo "$1 gives the exit code $code" && return 1; }
}

declare -A bad hook
bad[cert-manager]='{apiVersion: cert-manager.io/v1, kind: Certificate, metadata: {name: bad},
  spec: {secretName: bad, issuerRef: {name: none}, privateKey: {algorithm: ECDSA, size: 384}}}'
hook[cert-manager]=webhook.cert-manager.io
bad[external-secrets]='{apiVersion: external-secrets.io/v1, kind: ExternalSecret, metadata: {name: bad}, spec: {}}'
hook[external-secrets]=validate.externalsecret.external-secrets.io
bad[trust-manager]='{apiVersion: trust.cert-manager.io/v1alpha1, kind: Bundle, metadata: {name: bad},
  spec: {sources: [{useDefaultCAs: true}, {useDefaultCAs: true}], target: {configMap: {key: a}}}}'
hook[trust-manager]=trust.cert-manager.io
bad[istiod]='{apiVersion: networking.istio.io/v1, kind: VirtualService, metadata: {name: bad}, spec: {hosts: []}}'
hook[istiod]=validation.istio.io

# try <name> [<namespace>] sends a bad object, as a dry run. Only a webhook refuses it.
try() {
	kubectl create --dry-run=server --namespace "${2:-default}" --filename - <<<"${bad[$1]}" 2>&1
}

# says <text> <name> succeeds when the API server refuses the bad object with this text.
says() {
	local out
	if out=$(try "$2"); then
		echo "the API server takes the bad object of $2"
		return 1
	fi
	grep "$1" <<<"$out" || { printf '%s\n' "$out" && return 1; }
}

all_refused() {
	local name
	for name in "${!bad[@]}"; do says "admission webhook \"${hook[$name]}\" denied the request" "$name" || return 1; done
}

# accepted <namespace> <route> prints why the gateway takes a TLSRoute or not.
accepted() {
	kubectl get tlsroute "$2" --namespace "$1" --output jsonpath='{.status.parents[0].conditions[?(@.type=="Accepted")].reason}'
}

rolled_out() {
	local d
	for d in cert-manager/cert-manager cert-manager/cert-manager-cainjector cert-manager/cert-manager-webhook cert-manager/trust-manager \
		external-secrets/external-secrets external-secrets/external-secrets-webhook istio-system/istiod istio-ingress/ingress-istio; do
		kubectl rollout status "deployment/${d#*/}" --namespace "${d%/*}" --timeout=3m >/dev/null || return 1
	done
}

if grep -qx "$cluster" <<<"$(kind get clusters 2>&1)"; then
	fail "the kind cluster $cluster exists already; to remove it: kind delete cluster --name $cluster"
fi

tmp=$(mktemp -d)
export KUBECONFIG=$tmp/kubeconfig # leaves the user's own file alone

finish() {
	local code=$?
	if ((code)) && [[ -s $KUBECONFIG ]]; then
		kubectl get pods,services,certificates --all-namespaces --output wide || true
		kubectl get gateways,tlsroutes,httproutes --all-namespaces --output yaml || true
		kubectl get events --all-namespaces --field-selector type=Warning --sort-by .lastTimestamp | tail -n 30 || true
		kubectl logs --namespace istio-ingress deployment/ingress-istio --tail 30 || true
		docker logs --tail 30 "$proxy" || true
	fi >&2
	docker rm --force "$proxy" "$client" >/dev/null 2>&1 || true
	kind delete cluster --name "$cluster" || code=1
	rm -rf "$tmp"
	exit "$code"
}
trap finish EXIT
trap 'exit 130' INT

# helm.kubeVersion in each package.yaml names the same version.
kind create cluster --name "$cluster" \
	--image kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5
step "made the cluster"
node=$(docker inspect "$cluster-control-plane" --format '{{.NetworkSettings.Networks.kind.IPAddress}}')

# 1. A new cluster: no webhook answers, and the gateway is for people alone.
for p in cert-manager/crds external-secrets/crds trust-manager/crds gateway-api cluster-ca; do render "$p"; done
apply cert-manager/crds external-secrets/crds trust-manager/crds gateway-api
webhooks 'optional: true'
apply cluster-ca
gateway
retry 240 rolled_out || fail "a package does not start while no webhook answers"
retry 30 is "LoadBalancer example.com/public public 15021:$(kubectl get service ingress-istio --namespace istio-ingress --output jsonpath='{.spec.ports[0].nodePort}') 443:30443 " \
	ports ingress-istio || fail "istiod's Service does not have the settings"
out=$(try cert-manager) || fail "a webhook answers without a way to it: $out"
step "the gateway runs, and has one Service"

# 2. The same gateway takes webhooks. istiod gives the node port back, and ingress-public takes it.
settings="webhooks: {
	servers: {
		\"cert-manager\": {hostname: \"cert-manager.$domain\", namespace: \"cert-manager\", service: \"cert-manager-webhook\"}
		\"external-secrets\": {hostname: \"external-secrets.$domain\", namespace: \"external-secrets\", service: \"external-secrets-webhook\"}
		\"trust-manager\": {hostname: \"trust-manager.$domain\", namespace: \"cert-manager\", service: \"trust-manager\"}
		istiod: {hostname: \"istiod.$domain\", namespace: \"istio-system\", service: \"istiod\"}
	}
	service: {class: \"example.com/internal\", nodePort: 30943, annotations: \"example.com/scheme\": \"internal\"}
}"
gateway "$settings"
is "LoadBalancer example.com/public public 443:30443 " ports ingress-public || fail "the public Service is wrong"
is "LoadBalancer example.com/internal internal 9443:30943 " ports ingress-webhooks || fail "the internal Service is wrong"
retry 30 is "ClusterIP   15021: 443: 9443: " ports ingress-istio || fail "istiod's Service is wrong"
kubectl wait --for=condition=Programmed gateway/ingress --namespace istio-ingress --timeout=1m >/dev/null || fail "there is no gateway"
step "the gateway has a Service for each port"

# What a cloud does: it gives each load balancer an address.
kubectl patch service ingress-public --namespace istio-ingress --subresource status --type merge \
	--patch "{\"status\": {\"loadBalancer\": {\"ingress\": [{\"ip\": \"$public\"}]}}}" >/dev/null
kubectl patch service ingress-webhooks --namespace istio-ingress --subresource status --type merge \
	--patch "{\"status\": {\"loadBalancer\": {\"ingress\": [{\"ip\": \"$internal\"}]}}}" >/dev/null
cat >"$tmp/haproxy.cfg" <<END
defaults
  mode tcp
  timeout connect 5s
  timeout client 10s
  timeout server 1m
listen webhooks
  bind :9443
  server node $node:30943
END
aliases=()
for name in "${!bad[@]}"; do aliases+=(--network-alias "$name.$domain"); done
docker create --name "$proxy" --network kind "${aliases[@]}" "$haproxy" >/dev/null
docker cp --quiet "$tmp/haproxy.cfg" "$proxy:/usr/local/etc/haproxy/haproxy.cfg"
docker start "$proxy" >/dev/null
retry 120 all_refused || fail "a webhook does not refuse a bad object"
step "every webhook answers through the gateway"

webhooks 'optional: false'
retry 60 all_refused || fail "a required webhook does not refuse a bad object"
retry 60 kubectl apply --filename test/ingress-gateway.yaml || fail "the webhook of trust-manager does not take a good Bundle"
kubectl wait --for=condition=Ready pod --all --namespace test --timeout=2m >/dev/null || fail "there is no certificate authority, or no site"
step "every webhook is required, and good objects pass"

# 3. Each port is open at its own address alone.
docker run --detach --name "$client" --network kind --user root --cap-add NET_ADMIN --entrypoint sleep "$curl" infinity >/dev/null
docker exec "$client" ip route add 192.0.2.0/30 via "$node"
kubectl get configmap cluster-ca --namespace test --output jsonpath='{.data.ca\.crt}' | docker exec --interactive "$client" tee /tmp/ca.crt >/dev/null
retry 60 is 200 ask "$public:443" api.example.com || fail "the site does not answer at the public address"
is 200 ask "$node:30443" page.sites.example.com || fail "the site does not answer at the node port"
# cert-manager signs its own certificate, and answers a GET with an error.
retry 30 ask "$internal:9443" "cert-manager.$domain" --insecure || fail "no webhook answers at the internal address"
closed "$public:9443" || fail "the port of the webhooks is open at the public address"
closed "$internal:443" || fail "the port of the site is open at the internal address"
# *.example.com is for this name too. The gateway ends TLS with its own certificate, and has no route.
is 404 ask "$public:443" "cert-manager.$domain" --insecure || fail "the public address knows the name of a webhook"
step "port 443 is open at the public address alone, and port 9443 at the internal one"

# allowed closes port 443 to everybody here, and leaves the webhooks open.
gateway "$settings, allowed: [\"203.0.113.0/24\"]"
retry 30 is 403 ask "$public:443" api.example.com || fail "a client that is not in allowed reaches the site"
all_refused || fail "allowed closes the way to the webhooks"
gateway "$settings"
retry 30 is 200 ask "$public:443" api.example.com || fail "the site does not come back"
step "allowed leaves the webhooks open"

# 4. A namespace without a webhook gets no route. The label of the other listeners does not help.
kubectl label namespace default holos.run/ingress=platform >/dev/null
kubectl apply --filename - >/dev/null <<END
apiVersion: gateway.networking.k8s.io/v1
kind: TLSRoute
metadata: {name: stranger, namespace: default}
spec:
  parentRefs: [{name: ingress, namespace: istio-ingress, sectionName: webhooks}]
  hostnames: [stranger.$domain]
  rules: [{backendRefs: [{name: kubernetes, port: 443}]}]
END
retry 30 is NotAllowedByListeners accepted default stranger || fail "a namespace without a webhook has a route"
is Accepted accepted istio-system istiod || fail "the route of istiod is not accepted"
code=0
ask "$internal:9443" "stranger.$domain" --insecure >/dev/null 2>&1 || code=$?
((code == 35)) || fail "the name of the stranger does not end the connection, but the exit code is $code"
step "only a namespace with a webhook has a route"

# 5. The way is broken while the webhooks are required. The gateway and istiod start again all the
# same, and the certificates of the gateway can be changed.
docker stop "$proxy" >/dev/null
retry 30 says "failed calling webhook" cert-manager || fail "a required webhook that does not answer does not stop the request"
out=$(try cert-manager istio-ingress) || fail "the namespace of the gateway needs cert-manager's webhook: $out"
kubectl delete pod --all --namespace istio-system --wait >/dev/null
kubectl delete pod --all --namespace istio-ingress --wait >/dev/null
retry 120 rolled_out || fail "the gateway does not start without the webhooks"
docker start "$proxy" >/dev/null
retry 60 all_refused || fail "the webhooks do not come back"
step "the gateway starts without the webhooks, and then they answer again"

step "PASS"
