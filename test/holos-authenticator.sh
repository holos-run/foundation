#!/usr/bin/env bash
#
# Installs the packages holos-controller and holos-authenticator on a new kind cluster, with a
# Keycloak and the packages that they need. People sign in as they do in a browser, and use kubectl
# through the gateway with the token. Their groups in Git say what they may do. Then it removes the cluster.
#
#   test/holos-authenticator.sh
#
# It takes the packages from this repository, and needs docker, kind, kubectl, cue, jq and openssl.

set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

# where the packages find the shared module
export CUE_REGISTRY=${CUE_REGISTRY:-packages.holos.run=quay.io/holos-run}

cluster=foundation-authenticator
node=$cluster-control-plane
issuer=https://login.example.com/realms/default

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

# install (<directory> <config>)... renders components at the same time, and applies them until there
# is no error, since an object can come before its type, its namespace or its webhook.
install() {
	local files=() pids=() names=() file p
	while (($#)); do
		file=$tmp/${1//\//-}.json
		render "$1" "$2" >"$file" &
		pids+=($!) files+=(--filename "$file") names+=("$1")
		shift 2
	done
	for p in "${pids[@]}"; do wait "$p" || fail "a component does not render"; done
	retry 180 kubectl apply --server-side --force-conflicts "${files[@]}" || fail "${names[*]} do not apply"
	step "applied ${names[*]}"
}

# keycloak <people> installs the package with these people, as a sync of Argo CD does.
keycloak() {
	kubectl delete job keycloak-realm --namespace keycloak --ignore-not-found >/dev/null
	install keycloak "{
		hostname: \"login.example.com\"
		gateway: {name: \"ingress\", namespace: \"istio-ingress\"}
		resources: requests: {cpu: \"100m\", memory: \"700Mi\"}
		database: {
			host: \"keycloak-db-rw.keycloak.svc\"
			name: \"app\"
			secret: \"keycloak-db-app\"
			ca: {name: \"keycloak-db-ca\", key: \"ca.crt\"}
		}
		adminSecret: \"keycloak-admin\"
		realm: settings: displayName: \"Test\"
		controller: true
		groups: [\"platform/owners\", \"platform/viewers\", \"platform/others\"]
		people: $1
	}"
}

# realm_follows <time> waits until the realm is as Git says.
realm_follows() {
	kubectl wait --for=condition=Complete job/keycloak-realm --namespace keycloak --timeout="$1" || fail "the realm is not as Git says"
	step "the realm is as Git says"
}

# kcadm <argument>... asks the server as the client of the package.
kcadm() {
	kubectl exec --namespace keycloak keycloak-0 --container keycloak -- /opt/keycloak/bin/kcadm.sh "$@" --config /tmp/kcadm.config
}

login() {
	kubectl exec --stdin --namespace keycloak keycloak-0 --container keycloak -- bash -c '
		read -r KC_CLI_CLIENT_SECRET; export KC_CLI_CLIENT_SECRET
		/opt/keycloak/bin/kcadm.sh config credentials --server http://localhost:8080 --realm master --client admin --config /tmp/kcadm.config
	' <<<"$secret"
}

# login_as <username> prints the answer with the tokens of a person. It does what the plugin
# kubelogin and a browser do.
login_as() {
	local verifier challenge
	verifier=$(openssl rand -hex 32)
	challenge=$(printf %s "$verifier" | openssl dgst -sha256 -binary | base64 | tr '+/' '-_' | tr -d '=')
	docker exec --interactive "$node" bash -s -- "$issuer" "$1" "$verifier" "$challenge" <<-'END'
		set -euo pipefail
		read -r password </password
		jar=$(mktemp) && trap 'rm "$jar"' EXIT
		ask() { curl --silent --show-error --max-time 10 --cacert /ca.crt --cookie "$jar" --cookie-jar "$jar" "$@"; }
		page=$(ask --get "$1/protocol/openid-connect/auth" --data client_id=kubectl --data response_type=code \
			--data-urlencode 'scope=openid' --data-urlencode redirect_uri=http://localhost:8000 \
			--data code_challenge_method=S256 --data "code_challenge=$4")
		form=$(grep -o 'action="[^"]*"' <<<"$page" | head -n 1 | cut -d '"' -f 2 | sed 's/&amp;/\&/g')
		[[ -n $form ]] || { echo "there is no form to sign in" >&2 && exit 1; }
		to=$(ask --output /dev/null --write-out '%{redirect_url}' --data "username=$2" --data-urlencode "password=$password" "$form")
		[[ $to == http://localhost:8000*code=* ]] || { echo "$2 gets no code" >&2 && exit 1; }
		code=${to##*code=}
		ask --data grant_type=authorization_code --data client_id=kubectl --data "code=${code%%&*}" \
			--data-urlencode redirect_uri=http://localhost:8000 --data "code_verifier=$3" "$1/protocol/openid-connect/token"
	END
}

# signs_in <username> puts the ID token of a person in token[<username>].
declare -A token
signs_in() {
	answer=$(login_as "$1") || return 1
	token[$1]=$(jq --exit-status --raw-output .id_token <<<"$answer")
}

# claims <username> prints what the token of a person says.
claims() {
	local part
	part=$(cut -d . -f 2 <<<"${token[$1]}" | tr '_-' '/+')
	while ((${#part} % 4)); do part+='='; done
	base64 --decode <<<"$part"
}

# as <username> <argument>... runs kubectl as a person, through the gateway.
as() {
	docker exec "$node" kubectl --kubeconfig /dev/null --server https://k8s.example.com \
		--certificate-authority /ca.crt --token "${token[$1]}" --request-timeout 10s "${@:2}"
}

# refused <text> <command>... succeeds when the command fails and says the text.
refused() {
	local out
	if out=$("${@:2}" 2>&1); then
		printf 'not refused: %s\n' "$out" && return 1
	fi
	grep -qiF -- "$1" <<<"$out" || { printf '%s\n' "$out" && return 1; }
}

# status <curl option>... prints the status of a request to the API server for a list of the Nodes.
status() {
	docker exec "$node" curl --silent --max-time 10 --cacert /ca.crt --output /dev/null --write-out '%{http_code}' \
		"$@" https://k8s.example.com/api/v1/nodes
}

is() {
	[[ $("${@:2}") == "$1" ]] || { "${@:2}" && return 1; }
}

# in_group <username> <groups> signs a person in, and compares the groups in the token.
in_group() {
	signs_in "$1" && [[ $(claims "$1" | jq --compact-output '.groups // [] | sort') == "$2" ]] || { claims "$1" && return 1; }
}

# joins <username> <groups> does so until they are the same. retry runs in a shell of its own, so the
# token is not here before the person signs in once more.
joins() {
	retry 60 in_group "$@" && in_group "$@"
}

if grep -qx "$cluster" <<<"$(kind get clusters 2>&1)"; then
	fail "the kind cluster $cluster exists already; to remove it: kind delete cluster --name $cluster"
fi

tmp=$(mktemp -d)
export KUBECONFIG=$tmp/kubeconfig # leaves the user's own file alone

finish() {
	local code=$?
	if ((code)) && [[ -s $KUBECONFIG ]]; then
		kubectl get pods,services,certificates,externalsecrets --all-namespaces || true
		kubectl get instances.keycloak.holos.run,groups.keycloak.holos.run,groupmemberships,clients,backends --all-namespaces --output yaml || true
		kubectl get gateways,tlsroutes,httproutes --all-namespaces --output yaml | grep -v '^ *f:' || true
		kubectl get events --all-namespaces --field-selector type=Warning --sort-by .lastTimestamp | tail -n 30 || true
		kubectl logs --namespace keycloak job/keycloak-realm --tail 20 || true
		kubectl logs --namespace holos-controller deployment/holos-controller-manager --tail 30 || true
		kubectl logs --namespace holos-authenticator deployment/holos-authenticator --tail 30 || true
		kubectl logs --namespace holos-authenticator deployment/k8s-istio --tail 30 || true
	fi >&2
	kind delete cluster --name "$cluster" || code=1
	rm -rf "$tmp"
	exit "$code"
}
trap finish EXIT
trap 'exit 130' INT

# Each replica has a node of its own. helm.kubeVersion in each package.yaml names the same version.
kind create cluster --name "$cluster" --wait 2m --config - \
	--image kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5 <<-END
	kind: Cluster
	apiVersion: kind.x-k8s.io/v1alpha4
	nodes: [{role: control-plane}, {role: worker}, {role: worker}]
END
step "made the cluster"

install cert-manager/crds _ trust-manager/crds _ external-secrets/crds _ cloudnative-pg/crds _ keycloak-operator/crds _ \
	holos-controller/crds _ holos-authenticator/crds _ gateway-api _ istio-base _
install cert-manager _ cluster-ca _ trust-manager _ external-secrets _ cloudnative-pg _ keycloak-operator _ \
	istiod "{options: {authenticator: true, clusterCA: true}}" istio-cni _ ztunnel _ holos-controller _
# istiod waits for the Bundle.
retry 120 kubectl apply --filename test/holos-authenticator.yaml || fail "a webhook does not answer"
ada='ada: {email: "ada@example.com", givenName: "Ada", familyName: "Lovelace", groups: ["platform/owners", "platform/others"]}'
bob='bob: {email: "bob@example.com", givenName: "Bob", familyName: "Example", groups: ["platform/viewers"]}'
eve='eve: {email: "eve@example.com", givenName: "Eve", familyName: "Example", groups: ["platform/owners"]}'
# The server takes the longest to start, so the rest comes meanwhile.
kubectl label namespace keycloak holos.run/ingress=platform
secret=$(openssl rand -hex 24)
password=$(openssl rand -hex 24)
kubectl create secret generic keycloak-admin --namespace keycloak --from-literal client-id=admin --from-file client-secret=<(printf %s "$secret")
keycloak "{$ada, $bob, $eve}"
install ingress-gateway '{
	issuerRef: {kind: "ClusterIssuer", name: "cluster-ca"}
	listeners: https: hostname: "*.example.com"
	listeners: k8s: {hostname: "k8s.example.com", passthrough: true}
}'

# In the cluster, both names have the address of the gateway.
kubectl get configmap coredns --namespace kube-system --output json |
	jq '.data.Corefile |= sub("ready\n"; "ready\n    rewrite name regex (login|k8s)[.]example[.]com ingress-istio.istio-ingress.svc.cluster.local answer auto\n")' |
	kubectl replace --filename -
kubectl rollout restart deployment/coredns --namespace kube-system

install holos-authenticator "{
	hostname: \"k8s.example.com\"
	issuer: \"$issuer\"
	users: [\"ada@example.com\", \"bob@example.com\"]
	groups: {\"/platform/owners\": \"cluster-admin\", \"/platform/viewers\": \"view\"}
	gateway: {name: \"ingress\", namespace: \"istio-ingress\"}
	trustBundle: configMap: \"cluster-ca\"
	backends: robot: {
		port: 8444
		issuer: \"$issuer\"
		audience: \"kubectl\"
		callers: [{namespace: \"test\", podLabels: app: \"robot\"}]
		groups: [\"/platform/viewers\"]
		claims: typ: [\"ID\"]
		extra: \"example.com/client\": \"azp\"
	}
	replicas: 2
}"
realm_follows 5m
# The controller trusts the certificate authority of the cluster, as README.md says. It starts again
# with this, so it asks for the realm at once.
kubectl patch deployment holos-controller-manager --namespace holos-controller --patch-file test/holos-controller-ca.yaml
kubectl wait --for=condition=Ready instances.keycloak.holos.run,groups.keycloak.holos.run,groupmemberships --all --namespace keycloak --timeout=2m ||
	fail "the controller does not fill the groups"
kubectl wait --for=condition=Ready clients.keycloak.holos.run/kubectl --namespace holos-authenticator --timeout=1m || fail "there is no client for kubectl"
step "the controller filled the groups and made the client"

kubectl wait --for=condition=Programmed gateway --all --all-namespaces --timeout=1m || fail "there is no gateway"
for d in istio-ingress/ingress-istio holos-authenticator/k8s-istio holos-authenticator/holos-authenticator; do
	kubectl rollout status "deployment/${d#*/}" --namespace "${d%/*}" --timeout=2m || fail "$d does not start"
done
[[ $(kubectl get pods --namespace holos-authenticator --output json |
	jq '[.items[] | select(.metadata.labels.app == null) | [.metadata.labels["app.kubernetes.io/name"], .metadata.labels["gateway.networking.k8s.io/gateway-name"], .spec.nodeName]] | unique | length') == 4 ]] ||
	fail "two replicas are on one node"
# The authenticator started before the realm was there, and asks for its keys less and less often.
kubectl rollout restart deployment/holos-authenticator --namespace holos-authenticator
kubectl rollout status deployment/holos-authenticator --namespace holos-authenticator --timeout=2m || fail "the authenticator does not start again"
kubectl wait --for=condition=Ready backend/kubernetes backend/robot --namespace holos-authenticator --timeout=1m || fail "the authenticator does not get the keys of the realm"
login
for name in ada bob eve; do
	kcadm set-password -r default --username "$name" --new-password "$password"
done
address=$(kubectl get service ingress-istio --namespace istio-ingress --output jsonpath='{.spec.clusterIP}')
docker exec "$node" sh -c "echo '$address login.example.com k8s.example.com' >>/etc/hosts"
kubectl get configmap cluster-ca --namespace default --output jsonpath='{.data.ca\.crt}' | docker exec --interactive "$node" tee /ca.crt >/dev/null
docker exec --interactive "$node" tee /password <<<"$password" >/dev/null

joins ada '["/platform/others","/platform/owners"]' || fail "Ada does not sign in with their groups"
in_group bob '["/platform/viewers"]' || fail "Bob does not sign in with their group"
in_group eve '["/platform/owners"]' || fail "Eve does not sign in with their group"
# An access token of Ada that has kubectl in its audience, as another client could get one.
id=$(kcadm get clients -r default -q clientId=kubectl --fields id --format csv --noquotes)
kcadm create "clients/$id/protocol-mappers/models" -r default -s name=test -s protocol=openid-connect \
	-s protocolMapper=oidc-audience-mapper -s 'config."included.custom.audience"=kubectl' -s 'config."access.token.claim"=true'
signs_in ada
access=$(jq --raw-output .access_token <<<"$answer")
[[ $(cut -d . -f 2 <<<"$access" | tr '_-' '/+' | base64 --decode 2>/dev/null) == *'"aud":'*'"kubectl"'*'"typ":"Bearer"'* ]] ||
	fail "the access token does not have the audience kubectl"
step "people sign in, and their token has the groups that Git gives them"

retry 60 as ada create namespace made-by-ada || fail "an owner can not change the cluster"
who=$(as ada auth whoami --output json | jq --compact-output '.status.userInfo | [.username, (.groups | sort)]')
[[ $who == '["oidc:ada@example.com",["oidc:/platform/owners","system:authenticated"]]' ]] || fail "the API server sees Ada as $who"
as bob get pods --all-namespaces >/dev/null || fail "a viewer can not read the cluster"
refused 'User "oidc:bob@example.com" cannot create' as bob create namespace made-by-bob || fail "a viewer can change the cluster"
refused forbidden as bob get secrets --all-namespaces || fail "a viewer can read the Secrets"
pod=$(kubectl get pods --namespace test --selector app=stranger --output name)
[[ $(as ada exec --namespace test "$pod" -- echo hello) == hello ]] || fail "an owner can not run a command in a pod"
step "the group of a person is their role on the cluster"

ok=$(status --header "Authorization: Bearer ${token[ada]}")
[[ $ok == 200 ]] || fail "Ada gets $ok for the Nodes"
bearer="Authorization: Bearer ${token[bob]}"
declare -A bad=(
	["no token"]=""
	["a token that was changed"]="${bearer%????????}AAAAAAAA"
	["somebody who is not in the list of users"]="Authorization: Bearer ${token[eve]}"
	["an access token"]="Authorization: Bearer $access"
	["a token of the cluster"]="Authorization: Bearer $(kubectl create token default)"
)
for name in "${!bad[@]}"; do
	got=$(status --header "${bad[$name]}")
	[[ $got == 40[13] ]] || fail "$name gets $got"
done
for header in "Impersonate-User: oidc:ada@example.com" "Impersonate-User: system:admin" "Impersonate-Group: system:masters" \
	"Impersonate-Extra-a: b" "X-Impersonate-Groups: system:masters" "X-Impersonate-Groups: oidc:/platform/owners"; do
	got=$(status --header "$bearer" --header "$header")
	[[ $got == 40[13] ]] || fail "Bob gets $got with the header $header"
done
# These are not limits of the gateway but of the account behind it. kubectl auth can-i can't ask for
# them, since the API has no resource users.
may_become() {
	kubectl create --output json --filename - <<-END | jq .status.allowed
		apiVersion: authorization.k8s.io/v1
		kind: SubjectAccessReview
		spec:
		  user: system:serviceaccount:holos-authenticator:holos-authenticator-impersonator
		  resourceAttributes: {verb: impersonate, resource: $1, name: "$2"}
	END
}
is true may_become users oidc:ada@example.com || fail "the impersonator can not become Ada"
is true may_become groups oidc:/platform/owners || fail "the impersonator can not become an owner"
is false may_become users oidc:eve@example.com || fail "the impersonator can become anybody"
is false may_become groups system:masters || fail "the impersonator can become system:masters"
step "nobody gets more by a header, or in without a token of the people"

# The answer of the authenticator has the token of that account.
asks() {
	kubectl exec --namespace "$1" "deployment/$2" -- curl --silent --max-time 5 --http2-prior-knowledge --output /dev/null \
		--write-out '%{http_code}' http://holos-authenticator.holos-authenticator:9000/
}
retry 30 asks holos-authenticator gateway || fail "the account of the gateway does not reach the authenticator"
if got=$(asks test stranger); then
	fail "another pod reaches the authenticator, which answers $got"
fi
step "only the gateway reaches the authenticator"

# calls <deployment> <username> <url> [<curl option>]... asks the API server with the token of a person.
calls() {
	kubectl exec --stdin --namespace test "deployment/$1" -- sh -c '
		read -r token; exec curl --silent --max-time 10 --cacert /ca/ca.crt --write-out "\n%{http_code}" --header "Authorization: Bearer $token" "$@"
	' sh "$3" "${@:4}" <<<"${token[$2]}"
}
says() {
	local out
	out=$(calls "${@:2}" || true)
	[[ $(tail -n 1 <<<"$out") == "$1" ]] || { printf '%s\n' "$out" | tail -c 600 && return 1; }
}
robot=https://k8s-robot.holos-authenticator.svc
retry 60 says 200 robot bob $robot/api/v1/pods || fail "the robot does not reach the API server"
who=$(calls robot bob $robot/apis/authentication.k8s.io/v1/selfsubjectreviews --header "Content-Type: application/json" \
	--data '{"apiVersion":"authentication.k8s.io/v1","kind":"SelfSubjectReview"}' | sed '$d' |
	jq --compact-output '.status.userInfo | [.username, (.groups | sort), .extra["example.com/client"]]')
[[ $who == '["oidc:bob@example.com",["oidc:/platform/viewers","system:authenticated"],["kubectl"]]' ]] || fail "the API server sees the robot as $who"
as bob get services >/dev/null || fail "Bob can not read the Services"
says 403 robot bob $robot/api/v1/services || fail "the robot can do what only Bob can"
says 403 robot ada $robot/api/v1/pods || fail "the robot can act as an owner"
says 401 robot bob $robot/api/v1/pods --header "Authorization: Bearer $(kubectl create token default)" || fail "the robot gets in with another token"
# Each host has its own port, and only the caller reaches the port of the robot.
gateway=k8s-istio.holos-authenticator.svc
says 403 robot bob https://k8s.example.com/api/v1/pods --connect-to "::$gateway:443" --header "Host: k8s-robot.holos-authenticator.svc" ||
	fail "the port for everybody serves the host of the robot"
says 403 robot bob $robot/api/v1/pods --header "Host: k8s.example.com" || fail "the port of the robot serves another host"
kubectl exec --namespace test deployment/robot -- curl --silent --insecure --max-time 5 --output /dev/null $robot || fail "the robot does not reach its port"
if kubectl exec --namespace test deployment/stranger -- curl --silent --insecure --max-time 5 --output /dev/null $robot; then
	fail "another pod reaches the port of the robot"
fi
step "a server in the cluster acts as a person, for what its account may do as one"

for selector in app.kubernetes.io/name=holos-authenticator gateway.networking.k8s.io/gateway-name=k8s; do
	kubectl delete "$(kubectl get pods --namespace holos-authenticator --selector "$selector" --output name | head -n 1)" --namespace holos-authenticator --wait=false
	retry 20 as ada get nodes || fail "nobody reaches the API server while one replica is away"
done
step "kubectl goes on while a replica is away"

# istiod gets the keys of the realm over the certificate authority of the cluster.
kubectl apply --filename - <<-END
	apiVersion: security.istio.io/v1
	kind: RequestAuthentication
	metadata: {name: test, namespace: istio-ingress}
	spec:
	  targetRefs: [{group: gateway.networking.k8s.io, kind: Gateway, name: ingress}]
	  jwtRules: [{issuer: "$issuer", jwksUri: "$issuer/protocol/openid-connect/certs"}]
END
realm() {
	docker exec "$node" curl --silent --max-time 10 --cacert /ca.crt --output /dev/null --write-out '%{http_code}' --header "$1" "$issuer"
}
retry 30 is 401 realm "${bad["a token that was changed"]}" || fail "the gateway does not check a token"
retry 30 is 200 realm "Authorization: Bearer ${token[ada]}" || fail "istiod does not get the keys of the realm"
kubectl delete requestauthentication test --namespace istio-ingress
step "istiod trusts the certificate authority of the cluster"

# Bob leaves the last group with a member, and Ada becomes a viewer.
ada='ada: {email: "ada@example.com", givenName: "Ada", familyName: "Lovelace", groups: ["platform/viewers"]}'
bob='bob: {email: "bob@example.com", givenName: "Bob", familyName: "Example"}'
keycloak "{$ada, $bob, $eve}"
realm_follows 2m
joins bob '[]' || fail "Bob is still in the group"
joins ada '["/platform/viewers"]' || fail "Ada is not in the new group"
refused forbidden as bob get pods || fail "Bob still has a role on the cluster"
as ada get pods >/dev/null || fail "Ada has no role on the cluster"
refused forbidden as ada delete namespace made-by-ada || fail "Ada still is an owner"
step "a change of a group in Git changes the role at the next sign-in"

step "PASS"
