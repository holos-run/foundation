#!/usr/bin/env bash
#
# Tries the settings `webhooks` of the packages that have them, on a new kind cluster. A TCP
# proxy outside the cluster stands for the load balancer of a control plane that can't reach
# the pods. The cluster starts while the proxy does not run, and then the API server calls
# each webhook through it. Then it removes the cluster.
#
#   test/webhooks.sh
#
# It takes the packages from this repository, and needs docker, kind, kubectl, cue and jq.

set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

# where the packages find the shared module
export CUE_REGISTRY=${CUE_REGISTRY:-packages.holos.run=quay.io/holos-run}

cluster=foundation-webhooks
proxy=$cluster-proxy
haproxy=docker.io/library/haproxy:3.2-alpine@sha256:8599e41b8a250dbec0e12c70f3a824cd3e447354aacc0083c27cfbec8cd0bcf5
# The controller's image, by the package's own digest, from our copy, since public.ecr.aws often
# answers GitHub's runners with 429 Too Many Requests. README.md says how to refresh the copy.
upstream=public.ecr.aws/eks/aws-load-balancer-controller
mirror=quay.io/holos-run/mirror/aws-load-balancer-controller
# The API server looks these names up in Docker's DNS, which has them while the proxy runs.
domain=webhooks.example.com
vpc=vpc-00000000000000000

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

# webhooks <template of the settings> renders the packages that have webhooks. URL in the
# template stands for the URL of the package. istio-base has that of istiod.
webhooks() {
	local p
	for p in cert-manager external-secrets trust-manager istio-base istiod; do
		render "$p" "webhooks: ${1//URL/\"https://${p/istio-base/istiod}.$domain:9443\"}" >"$tmp/$p.json" &
	done
	p=aws-load-balancer-controller
	# None of this exists in AWS. The controller starts without asking.
	render "$p" "{
		webhooks: ${1//URL/\"https://$p.$domain:9443\"}
		values: {
			clusterName: \"example\"
			region:      \"us-east-1\"
			vpcId:       \"$vpc\"
			roleARN:     \"arn:aws:iam::111122223333:role/example\"
		}
	}" | sed "s|\"$upstream:|\"$mirror:|" >"$tmp/$p.json" &
	wait
	apply cert-manager external-secrets trust-manager istio-base istiod aws-load-balancer-controller
}

# apply <name>... applies the rendered components until there is no error, since an object
# can come before its CRD or its namespace. istiod changes a field of its validators, so
# take it back.
apply() {
	local files=() p
	for p in "$@"; do files+=(--filename "$tmp/$p.json"); done
	retry 120 kubectl apply --server-side --force-conflicts "${files[@]}" || fail "the packages do not apply"
}

# try <name> [<namespace>] sends a bad object, as a dry run. Only a webhook refuses it.
try() {
	kubectl create --dry-run=server --namespace "${2:-default}" --filename - <<<"${bad[$1]}" 2>&1
}

# exempt succeeds when the AWS Load Balancer Controller itself gets a bad TargetGroupBinding past
# its webhook, which can be behind a load balancer that waits for such an object.
exempt() {
	kubectl create --dry-run=server --namespace default --filename - \
		--as system:serviceaccount:kube-system:aws-load-balancer-controller <<<"${bad[TargetGroupBinding]}"
}

# refused <name> succeeds when the webhook itself refuses the bad object.
refused() {
	local out
	if out=$(try "$1"); then
		echo "the API server takes the bad $1"
		return 1
	fi
	grep "admission webhook \"${hook[$1]}\" denied the request" <<<"$out" || { printf '%s\n' "$out" && return 1; }
}

# policies prints the failure policy of each webhook configuration.
policies() {
	kubectl get validatingwebhookconfigurations,mutatingwebhookconfigurations --output json |
		jq --raw-output '.items[] | .metadata.name as $n | .webhooks[] | "\($n) \(.failurePolicy)"' | sort -u
}

validators_fail() {
	[[ $(policies | grep -cE '^(istio-validator-istio-system|istiod-default-validator) Fail$') == 2 ]] || { policies && return 1; }
}

injected() {
	kubectl run probe --dry-run=server --output json --image=example.com/none --namespace injected |
		jq --exit-status '[.spec.containers, .spec.initContainers] | add | any(.name == "istio-proxy")'
}

rolled_out() {
	local d
	for d in cert-manager/cert-manager cert-manager/cert-manager-cainjector cert-manager/cert-manager-webhook \
		cert-manager/trust-manager external-secrets/external-secrets external-secrets/external-secrets-webhook istio-system/istiod \
		kube-system/aws-load-balancer-controller; do
		kubectl rollout status "deployment/${d#*/}" --namespace "${d%/*}" --timeout=3m >/dev/null || return 1
	done
}

declare -A bad hook
bad[Certificate]='{apiVersion: cert-manager.io/v1, kind: Certificate, metadata: {name: bad},
  spec: {secretName: bad, issuerRef: {name: none}, privateKey: {algorithm: ECDSA, size: 384}}}'
hook[Certificate]=webhook.cert-manager.io
bad[ExternalSecret]='{apiVersion: external-secrets.io/v1, kind: ExternalSecret, metadata: {name: bad}, spec: {}}'
hook[ExternalSecret]=validate.externalsecret.external-secrets.io
bad[SecretStore]='{apiVersion: external-secrets.io/v1, kind: SecretStore, metadata: {name: bad},
  spec: {provider: {vault: {server: "https://vault.example.com", auth: {appRole: {path: a, roleId: b, secretRef: {name: c, namespace: other}}}}}}}'
hook[SecretStore]=validate.secretstore.external-secrets.io
bad[ClusterSecretStore]='{apiVersion: external-secrets.io/v1, kind: ClusterSecretStore, metadata: {name: bad},
  spec: {provider: {vault: {server: "https://vault.example.com", auth: {appRole: {path: a, secretRef: {name: c}}}}}}}'
hook[ClusterSecretStore]=validate.clustersecretstore.external-secrets.io
bad[Bundle]='{apiVersion: trust.cert-manager.io/v1alpha1, kind: Bundle, metadata: {name: bad},
  spec: {sources: [{useDefaultCAs: true}, {useDefaultCAs: true}], target: {configMap: {key: a}}}}'
hook[Bundle]=trust.cert-manager.io
bad[VirtualService]='{apiVersion: networking.istio.io/v1, kind: VirtualService, metadata: {name: bad}, spec: {hosts: []}}'
hook[VirtualService]=validation.istio.io
# The label takes it to the other validator of istiod too. Both refuse it, and the API
# server names the one that answers first, so this one can need a few tries.
bad[Revision]='{apiVersion: networking.istio.io/v1, kind: VirtualService, metadata: {name: bad, labels: {istio.io/rev: default}}, spec: {hosts: []}}'
hook[Revision]=rev.validation.istio.io
bad[TargetGroupBinding]='{apiVersion: elbv2.k8s.aws/v1beta1, kind: TargetGroupBinding, metadata: {name: bad},
  spec: {serviceRef: {name: a, port: 80}}}'
hook[TargetGroupBinding]=mtargetgroupbinding.elbv2.k8s.aws
# Every field that the mutating webhook would ask AWS for is there, so the other one refuses it.
bad[NodeSelector]="{apiVersion: elbv2.k8s.aws/v1beta1, kind: TargetGroupBinding, metadata: {name: bad},
  spec: {serviceRef: {name: a, port: 80}, targetGroupARN: a, targetGroupProtocol: TCP, targetType: ip,
    ipAddressType: ipv4, vpcID: $vpc, nodeSelector: {matchLabels: {a: b}}}}"
hook[NodeSelector]=vtargetgroupbinding.elbv2.k8s.aws

# says <text> succeeds when the API server refuses the bad Certificate with this text. A
# change of a webhook reaches the API server a moment later.
says() {
	local out
	if out=$(try Certificate); then
		echo "the API server takes the bad Certificate"
		return 1
	fi
	grep "$1" <<<"$out" || { printf '%s\n' "$out" && return 1; }
}

# seen <name> succeeds when the proxy has the end of a connection to this name.
seen() {
	docker logs "$proxy" 2>&1 | grep -E "^$1\.$domain $1 [1-9]"
}

all_refused() {
	local name
	for name in "${!bad[@]}"; do refused "$name" || return 1; done
}

if grep -qx "$cluster" <<<"$(kind get clusters 2>&1)"; then
	fail "the kind cluster $cluster exists already; to remove it: kind delete cluster --name $cluster"
fi

tmp=$(mktemp -d)
export KUBECONFIG=$tmp/kubeconfig # leaves the user's own file alone

finish() {
	local code=$?
	if ((code)) && [[ -s $KUBECONFIG ]]; then
		kubectl get pods --all-namespaces --output wide || true
		policies || true
		kubectl get events --all-namespaces --field-selector type=Warning --sort-by .lastTimestamp | tail -n 30 || true
		docker logs --tail 30 "$proxy" || true
	fi >&2
	docker rm --force "$proxy" >/dev/null 2>&1 || true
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

for p in cert-manager/crds external-secrets/crds trust-manager/crds aws-load-balancer-controller/crds cluster-ca; do
	render "$p" >"$tmp/${p//\//-}.json" &
done
wait
apply cert-manager-crds external-secrets-crds trust-manager-crds aws-load-balancer-controller-crds

# 1. No proxy runs, so no webhook answers. A new cluster starts all the same.
webhooks '{url: URL, optional: true}'
apply cluster-ca
retry 240 rolled_out || fail "a package does not start while no webhook answers"
[[ $(policies | cut -d ' ' -f 2 | sort -u) == Ignore ]] || fail "a webhook is required: $(policies)"
for name in "${!bad[@]}"; do
	out=$(try "$name") || fail "the API server refuses the bad $name while no webhook answers: $out"
done
step "every package runs, and no webhook answers"

# Without the flag, the same cluster is stuck.
kubectl patch validatingwebhookconfiguration cert-manager-webhook --type json \
	--patch '[{"op": "replace", "path": "/webhooks/0/failurePolicy", "value": "Fail"}]' >/dev/null
stopped="failed calling webhook \"webhook.cert-manager.io\".*$domain"
retry 60 says "$stopped" || fail "a required webhook that does not answer does not stop the request"
out=$(says "$stopped") || fail "the refusal does not stay: $out"
step "a required webhook that does not answer stops the request: ${out#*: }"

# 2. The proxy sends each name to the node port of its server. TLS passes through.
kubectl apply --filename - >/dev/null <<'EOF'
apiVersion: v1
kind: List
items:
  - apiVersion: v1
    kind: Service
    metadata: {name: test-cert-manager, namespace: cert-manager}
    spec:
      type: NodePort
      selector: {app.kubernetes.io/name: webhook, app.kubernetes.io/instance: cert-manager}
      ports: [{port: 10250, nodePort: 30001}]
  - apiVersion: v1
    kind: Service
    metadata: {name: test-trust-manager, namespace: cert-manager}
    spec:
      type: NodePort
      selector: {app: trust-manager}
      ports: [{port: 6443, nodePort: 30002}]
  - apiVersion: v1
    kind: Service
    metadata: {name: test-external-secrets, namespace: external-secrets}
    spec:
      type: NodePort
      selector: {app.kubernetes.io/name: external-secrets-webhook}
      ports: [{port: 10250, nodePort: 30003}]
  - apiVersion: v1
    kind: Service
    metadata: {name: test-istiod, namespace: istio-system}
    spec:
      type: NodePort
      selector: {app: istiod}
      ports: [{port: 15017, nodePort: 30004}]
  - apiVersion: v1
    kind: Service
    metadata: {name: test-aws-load-balancer-controller, namespace: kube-system}
    spec:
      type: NodePort
      selector: {app.kubernetes.io/name: aws-load-balancer-controller}
      ports: [{port: 9443, nodePort: 30005}]
  - apiVersion: v1
    kind: Namespace
    metadata: {name: injected, labels: {istio-injection: enabled}}
EOF
cat >"$tmp/haproxy.cfg" <<EOF
global
  log stdout format raw local0
defaults
  mode tcp
  timeout connect 5s
  timeout client 10s
  timeout server 1m
frontend webhooks
  bind :9443
  log global
  log-format "%[var(sess.sni)] %b %B"
  tcp-request inspect-delay 5s
  tcp-request content set-var(sess.sni) req.ssl_sni
  tcp-request content accept if { req.ssl_hello_type 1 }
  use_backend cert-manager if { req.ssl_sni cert-manager.$domain wrong.$domain }
  use_backend trust-manager if { req.ssl_sni trust-manager.$domain }
  use_backend external-secrets if { req.ssl_sni external-secrets.$domain }
  use_backend istiod if { req.ssl_sni istiod.$domain }
  use_backend aws-load-balancer-controller if { req.ssl_sni aws-load-balancer-controller.$domain }
backend cert-manager
  server node $cluster-control-plane:30001
backend trust-manager
  server node $cluster-control-plane:30002
backend external-secrets
  server node $cluster-control-plane:30003
backend istiod
  server node $cluster-control-plane:30004
backend aws-load-balancer-controller
  server node $cluster-control-plane:30005
EOF
aliases=()
for name in cert-manager external-secrets trust-manager istiod aws-load-balancer-controller wrong; do aliases+=(--network-alias "$name.$domain"); done
docker create --name "$proxy" --network kind "${aliases[@]}" "$haproxy" >/dev/null
docker cp --quiet "$tmp/haproxy.cfg" "$proxy:/usr/local/etc/haproxy/haproxy.cfg"
docker start "$proxy" >/dev/null
step "started the proxy"

retry 120 all_refused || fail "a webhook does not refuse a bad object"
retry 60 injected || fail "istiod does not inject a sidecar"
step "every webhook answers through the proxy"
for name in cert-manager external-secrets trust-manager istiod aws-load-balancer-controller; do
	retry 60 seen "$name" || fail "the proxy saw no call for $name"
done
docker logs "$proxy" 2>&1 | cut -d ' ' -f 1,2 | sort | uniq -c

# istiod tries again after a minute at most.
retry 90 validators_fail || fail "istiod does not require its validators"
step "istiod changed its own validators from Ignore to Fail"

# 3. A person makes the webhooks required.
webhooks '{url: URL}'
[[ $(policies | cut -d ' ' -f 2 | sort -u) == Fail ]] || fail "a webhook is not required: $(policies)"
retry 60 all_refused || fail "a webhook does not refuse a bad object"
# cert-manager issues a certificate, so it takes good objects, and the mutating webhook
# writes who asked.
cat >"$tmp/good.yaml" <<'EOF'
apiVersion: cert-manager.io/v1
kind: Certificate
metadata: {name: good, namespace: default}
spec:
  secretName: good
  dnsNames: [good.example.com]
  privateKey: {algorithm: ECDSA, size: 384}
  issuerRef: {group: cert-manager.io, kind: ClusterIssuer, name: cluster-ca}
EOF
retry 60 kubectl apply --filename "$tmp/good.yaml" || fail "a good Certificate does not apply"
kubectl wait --for=condition=Ready certificate/good --timeout=1m >/dev/null || fail "cert-manager does not issue a certificate"
user=$(kubectl get certificaterequests --output jsonpath='{.items[0].spec.username}')
[[ $user == system:serviceaccount:cert-manager:cert-manager ]] || fail "the mutating webhook did not write the user: $user"
retry 60 exempt || fail "the AWS Load Balancer Controller asks its own webhook"
step "every webhook is required and answers"

# 4. The certificate does not have this name, although the same server answers.
kubectl patch validatingwebhookconfiguration cert-manager-webhook --type json \
	--patch "[{\"op\": \"replace\", \"path\": \"/webhooks/0/clientConfig/url\", \"value\": \"https://wrong.$domain:9443/validate\"}]" >/dev/null
wrong="x509: certificate is valid for .*, not wrong.$domain"
retry 60 says "$wrong" || fail "the API server does not refuse the name of the server"
out=$(says "$wrong") || fail "the API server calls a server without the right name: $out"
step "the API server refuses a wrong name: ${out#*: }"

# 5. Back to the Services, without the proxy. The patch above owns the URL, so an apply takes
# it back first. Without that, the next apply leaves the URL beside the Service.
webhooks '{url: URL}'
webhooks '{}'
docker rm --force "$proxy" >/dev/null
retry 60 all_refused || fail "a webhook does not answer at its Service"
step "every webhook answers at its Service again"

step "PASS"
