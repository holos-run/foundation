#!/usr/bin/env bash
#
# Installs the packages keycloak-operator and keycloak on a new kind cluster, with a database of
# CloudNativePG and the packages that they need. It signs a person in, loses a server, and changes the
# list of people. Then it removes the cluster.
#
#   test/keycloak.sh
#
# It takes the packages from this repository, and needs docker, kind, kubectl, cue and jq.

set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

# where the packages find the shared module
export CUE_REGISTRY=${CUE_REGISTRY:-packages.holos.run=quay.io/holos-run}

cluster=foundation-keycloak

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

# keycloak <people> installs the package with these people, as a sync of Argo CD does.
keycloak() {
	kubectl delete job keycloak-realm --namespace keycloak --ignore-not-found >/dev/null
	install keycloak "{
		hostname: \"login.example.com\"
		gateway: {name: \"ingress\", namespace: \"istio-ingress\"}
		replicas: 2
		resources: requests: {cpu: \"100m\", memory: \"700Mi\"}
		database: {
			host: \"keycloak-db-rw.keycloak.svc\"
			name: \"app\"
			secret: \"keycloak-db-app\"
			ca: {name: \"keycloak-db-ca\", key: \"ca.crt\"}
		}
		adminSecret: \"keycloak-admin\"
		realm: settings: displayName: \"Test\"
		people: $1
	}"
	kubectl wait --for=condition=Complete job/keycloak-realm --namespace keycloak --timeout="$2" || fail "the realm is not as Git says"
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

# token <client> <username> <password> prints what the server answers to a password.
token() {
	kubectl exec --namespace test client -- curl --silent --show-error --max-time 10 \
		--data grant_type=password --data scope=openid --data "client_id=$1" --data "username=$2" --data-urlencode "password=$3" \
		http://keycloak-service.keycloak:8080/realms/default/protocol/openid-connect/token
}

signs_in() {
	token test ada "$password" | jq --exit-status 'has("access_token")'
}

answers() {
	token "${@:2}" | grep -qF "$1"
}

# connections prints how the servers reach the database: TLS or not, and how many connections.
connections() {
	kubectl exec --namespace keycloak keycloak-db-1 --container postgres -- psql --tuples-only --no-align --command \
		"SELECT ssl, count(*) FROM pg_stat_ssl JOIN pg_stat_activity USING (pid) WHERE usename = 'app' GROUP BY ssl"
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
		kubectl get keycloaks,clusters.postgresql.cnpg.io --all-namespaces --output yaml || true
		kubectl get events --all-namespaces --field-selector type=Warning --sort-by .lastTimestamp | tail -n 30 || true
		kubectl logs --namespace keycloak deployment/keycloak-operator --tail 20 || true
		kubectl logs --namespace keycloak keycloak-0 --tail 40 || true
		kubectl logs --namespace keycloak job/keycloak-realm --tail 20 || true
	fi >&2
	kind delete cluster --name "$cluster" || code=1
	rm -rf "$tmp"
	exit "$code"
}
trap finish EXIT
trap 'exit 130' INT

# A field that the package ignored would let a person sign in whom the site means to stop. The config
# is in a file, as a site has it, since CUE takes any field in an --expression.
person() (
	cp -r packages/keycloak "$tmp/person"
	trap 'rm -r "$tmp/person"' EXIT
	cd "$tmp/person"
	echo "package keycloak
	_site: #Component & {config: #Example & {people: ada: {$1}}}" >site.cue
	cue export . --out json --expression _site.taskSet.spec.tasks 2>&1
)
person "disabled: true" | grep -qF '\"enabled\":false' || fail "a person who is disabled can sign in"
for field in "enabled: false" 'firstName: "Ada"' 'lastName: "Lovelace"'; do
	if out=$(person "$field"); then
		fail "the package takes a person with $field, which it does not know"
	fi
	[[ $out == *"people.ada.${field%%:*}: field not allowed"* ]] || fail "not the field stopped the render: $out"
done
step "a person has no field that the package does not know"

# Each server has a node of its own. helm.kubeVersion in each package.yaml names the same version.
kind create cluster --name "$cluster" --wait 2m --config - \
	--image kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5 <<-END
	kind: Cluster
	apiVersion: kind.x-k8s.io/v1alpha4
	nodes: [{role: control-plane}, {role: worker}, {role: worker}]
END
step "made the cluster"

install cert-manager/crds
install cert-manager
install cluster-ca
install cloudnative-pg/crds
install cloudnative-pg
install gateway-api
install keycloak-operator/crds
install keycloak-operator
secret=$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')
password=$(od -An -N24 -tx1 /dev/urandom | tr -d ' \n')
kubectl create secret generic keycloak-admin --namespace keycloak --from-literal client-id=admin --from-file client-secret=<(printf %s "$secret")
kubectl rollout status deployment --namespace cnpg-system --timeout=3m || fail "the operator of the database does not start"
retry 60 kubectl apply --filename test/keycloak.yaml || fail "the webhook of the database does not answer"

ada='ada: {email: "ada@example.com", givenName: "Ada", familyName: "Lovelace", admin: true}'
bob='bob: {email: "bob@example.com", givenName: "Bob"}'
keycloak "{$ada, $bob}" 6m
kubectl wait --for=condition=Ready keycloak/keycloak --namespace keycloak --timeout=2m || fail "the servers are not ready"
[[ $(connections) == t\|* ]] || fail "a server reaches the database without TLS: $(connections)"
step "two servers run, and reach the database over TLS"

login
[[ $(kcadm get realms/default | jq '.bruteForceProtected and .enabled') == true ]] || fail "the realm takes any number of passwords"
[[ $(kcadm get roles/default-roles-default/composites -r default) == *'"offline_access"'* ]] || fail "a person gets no offline_access"
kcadm create clients -r default -s clientId=test -s publicClient=true -s directAccessGrantsEnabled=true
kcadm set-password -r default --username ada --new-password "$password"
kcadm set-password -r default --username bob --new-password "$password" --temporary
signs_in >/dev/null || fail "Ada does not sign in"
answers "not fully set up" test bob "$password" || fail "Bob keeps the password that he was given"
answers unauthorized_client admin-cli ada "$password" || fail "the client admin-cli takes a password"
got=$(kubectl exec --namespace test client -- curl --silent --output /dev/null --write-out '%{http_code}' --json '{"redirect_uris": ["https://app.example.com/"]}' \
	http://keycloak-service.keycloak:8080/realms/default/clients-registrations/openid-connect)
[[ $got == 403 ]] || fail "a stranger who registers a client gets $got and not 403"
step "a person signs in, and only through a client that may take a password"

node=$(kubectl get pod keycloak-0 --namespace keycloak --output jsonpath='{.spec.nodeName}')
[[ $(kubectl get pod keycloak-1 --namespace keycloak --output jsonpath='{.spec.nodeName}') != "$node" ]] || fail "both servers are on one node"
uid=$(kubectl get pod keycloak-0 --namespace keycloak --output jsonpath='{.metadata.uid}')
kubectl delete pod keycloak-0 --namespace keycloak --wait=false
retry 30 signs_in || fail "nobody signs in while one server is away"
is_new() {
	[[ $(kubectl get pod keycloak-0 --namespace keycloak --output jsonpath='{.metadata.uid}') != "$uid" ]]
}
retry 60 is_new || fail "the server does not come back"
kubectl wait --for=condition=Ready pod/keycloak-0 --namespace keycloak --timeout=2m || fail "the server does not start again"
step "the account stays when a server is lost"

# The realm runs already, so this is the way of every later change.
keycloak "{${ada/admin: true/disabled: true}, $bob}" 2m
answers "Account disabled" test ada "$password" || fail "Ada still signs in"
answers "not fully set up" test bob "$password" || fail "the change took the password of Bob"
login
id=$(kcadm get users -r default -q username=ada -q exact=true --fields id --format csv --noquotes)
[[ $(kcadm get "users/$id/role-mappings" -r default) != *realm-admin* ]] || fail "Ada still administers the realm"
step "a change in Git reaches the people of a realm that runs"

step "PASS"
