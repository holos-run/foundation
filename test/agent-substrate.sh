#!/usr/bin/env bash
#
# Installs the package agent-substrate on a new kind cluster, with a database and the package rustfs.
# An actor writes a word and falls asleep. Then its node is gone, and the actor wakes on another one
# with the word and with the memory that it had. Then the script removes the cluster.
#
#   test/agent-substrate.sh
#
# It takes the packages from this repository, and needs docker, kind, kubectl, cue, go, git, openssl,
# jq and curl 7.88 or later. It does not try a bucket of Cloud Storage or of Amazon.

set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

# where the packages find the shared module
export CUE_REGISTRY=${CUE_REGISTRY:-packages.holos.run=quay.io/holos-run}

cluster=foundation-agent-substrate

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

# apply <name> applies the objects on its input until there is no error, since an object can come
# before its namespace or its type.
apply() {
	cat >"$tmp/objects.json"
	retry 60 kubectl apply --server-side --filename "$tmp/objects.json" || fail "$1 does not apply"
	step "applied $1"
}

random() {
	od -An -N24 -tx1 /dev/urandom | tr -d ' \n'
}

# actor prints the state of the actor, the node of its worker, and if its last snapshot is in the bucket.
actor() {
	kubectl ate get actor word --atespace test --output json | jq --raw-output '
		.status |
		[.state, .workerAssignment.nodeName // "none", (.snapshots // [] | last.durableSnapshot.state // "none")] | join(" ")'
}

actor_is() {
	local now
	now=$(actor)
	echo "$now"
	[[ $now == $1 ]] # a pattern
}

# word [<new word>] asks the actor, which wakes it. It prints the word and the number of the start.
word() {
	curl --silent --show-error --fail --max-time 20 ${1:+--data "$1"} "http://127.0.0.1:$port/cgi-bin/word"
}

if grep -qx "$cluster" <<<"$(kind get clusters 2>&1)"; then
	fail "the kind cluster $cluster exists already; to remove it: kind delete cluster --name $cluster"
fi

tmp=$(mktemp -d)
export KUBECONFIG=$tmp/kubeconfig # leaves the user's own file alone
export PATH=$tmp/bin:$PATH
forwards=()

finish() {
	local code=$?
	((${#forwards[@]} == 0)) || kill "${forwards[@]}" 2>/dev/null || true
	if ((code)) && [[ -s $KUBECONFIG ]]; then
		kubectl get pods --all-namespaces --output wide || true
		kubectl get workerpools --all-namespaces --output yaml || true
		kubectl get events --all-namespaces --field-selector type=Warning --sort-by .lastTimestamp | tail -n 30 || true
		for pod in deployment/ate-api-server deployment/ate-controller deployment/atenet-router daemonset/atelet; do
			kubectl logs --namespace ate-system "$pod" --all-containers --tail 25 || true
		done
		kubectl logs --namespace ate-workers --selector ate.dev/worker-pool --tail 25 --prefix || true
		kubectl ate get actors --all-atespaces --output yaml || true
		cat "$tmp"/*.log || true
	fi >&2
	kind delete cluster --name "$cluster" || code=1
	chmod -R u+w "$tmp" && rm -rf "$tmp"
	exit "$code"
}
trap finish EXIT
trap 'exit 130' INT

# The programs of upstream that make the key pools and talk to the API, at the commit of the package.
commit=$(sed -n 's/^commit=//p' packages/agent-substrate/upstream.sh)
tools() {
	git init --quiet "$tmp/source"
	git -C "$tmp/source" fetch --quiet --depth 1 https://github.com/holos-run/substrate "$commit"
	git -C "$tmp/source" -c advice.detachedHead=false checkout --quiet FETCH_HEAD
	mkdir "$tmp/bin"
	go -C "$tmp/source" build -o "$tmp/bin/" ./cmd/ate-setup ./cmd/kubectl-ate
}
tools >"$tmp/tools.log" 2>&1 &
tools=$!

# The actors have two nodes for themselves. All else is on the first one, so that a node of the actors
# can go. helm.kubeVersion in each package.yaml names the same version.
kind create cluster --name "$cluster" --wait 2m --config - \
	--image kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5 <<-END
	kind: Cluster
	apiVersion: kind.x-k8s.io/v1alpha4
	nodes: [{role: control-plane}, {role: worker}, {role: worker}]
END
kubectl taint node "$cluster-control-plane" node-role.kubernetes.io/control-plane-
for node in "$cluster-worker" "$cluster-worker2"; do
	kubectl taint node "$node" example.com/pool=actors:NoSchedule
	kubectl label node "$node" example.com/pool=actors
done
step "made the cluster"

# The package rustfs without its generated keys, which need External Secrets.
render rustfs | jq '.items |= map(select(.apiVersion | contains("external-secrets") | not))' | apply rustfs
key=$(random) secret=$(random)
kubectl create secret generic rustfs-root --namespace rustfs --from-literal "RUSTFS_ACCESS_KEY=$key" \
	--from-literal "RUSTFS_SECRET_KEY=$secret" --from-literal "RUSTFS_IAM_MASTER_KEY=$(random)"

openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-384 -nodes -days 1 -subj /CN=test-ca \
	-keyout "$tmp/ca.key" -out "$tmp/ca.crt" 2>/dev/null
openssl req -newkey ec -pkeyopt ec_paramgen_curve:P-384 -nodes -subj /CN=db -keyout "$tmp/db.key" -out "$tmp/db.csr" 2>/dev/null
openssl x509 -req -in "$tmp/db.csr" -CA "$tmp/ca.crt" -CAkey "$tmp/ca.key" -days 1 \
	-extfile <(echo subjectAltName=DNS:db.test.svc) -out "$tmp/db.crt" 2>/dev/null
password=$(random)
kubectl create namespace test
kubectl create secret generic db --namespace test --from-literal "admin=$(random)" --from-literal "password=$password" \
	--from-file "tls.crt=$tmp/db.crt" --from-file "tls.key=$tmp/db.key"
kubectl apply --filename test/agent-substrate.yaml

# A site that asks for no bucket, or for two, gets no render.
config() {
	echo "{
		issuer: {url: \"https://kubernetes.default.svc.cluster.local\", private: true}
		storage: $1
		uploadDelay: \"2s\"
		suspender: true
		database: {host: \"db.test.svc\", secret: \"substrate-db\", ca: {name: \"substrate-db\", key: \"ca\"}, poolSize: 3}
		workerPools: actors: {
			replicas: 2
			labels: \"example.com/pool\": \"actors\"
			requests: {cpu: \"100m\", memory: \"512Mi\"}
			limits: memory: \"512Mi\"
			nodeSelector: \"example.com/pool\": \"actors\"
			tolerations: [{key: \"example.com/pool\", operator: \"Exists\"}]
		}
		workloads: \"apps/v1/DaemonSet\": \"ate-system/atelet\": tolerations: [{key: \"example.com/pool\", operator: \"Exists\"}]
		workloads: \"apps/v1/Deployment\": \"ate-system/ate-api-server\": replicas: 1
		workloads: \"apps/v1/Deployment\": \"ate-system/ate-idp-server\": replicas: 1
	}"
}
gcs='gcs: {bucket: "test", serviceAccount: "test@example.iam.gserviceaccount.com"}'
s3='s3: {bucket: "substrate", endpoint: "http://rustfs-svc.rustfs.svc:9000", secret: "rustfs-substrate"}'
for storage in "{}" "{$gcs, $s3}"; do
	if out=$(render agent-substrate "$(config "$storage")" 2>&1); then
		fail "the package renders with the storage $storage"
	fi
	[[ $out == storage:* ]] || fail "not the storage stopped the render: $out"
done
if render agent-substrate "$(config "{$s3, s3: regoin: \"eu\"}")" >/dev/null 2>&1; then
	fail "the package renders with a storage option that does not exist"
fi
# With AWS, each of the two ServiceAccounts that use the bucket gets a role of its own. No other one does, and
# no pod names a key.
aws='aws: {bucket: "test", region: "us-east-2", roles: {"ate-api-server": "arn:aws:iam::123456789012:role/api", atelet: "arn:aws:iam::123456789012:role/atelet"}}'
render agent-substrate "$(config "{$aws}")" >"$tmp/aws.json" || fail "the package does not render with the storage aws"
roles=$(jq --raw-output '[.items[] | select(.metadata.annotations["eks.amazonaws.com/role-arn"]) |
	"\(.kind)/\(.metadata.name)=\(.metadata.annotations["eks.amazonaws.com/role-arn"] | sub(".*/"; ""))"] | sort | join(" ")' "$tmp/aws.json")
[[ $roles == "ServiceAccount/ate-api-server=api ServiceAccount/atelet=atelet" ]] || fail "these have a role of AWS: $roles"
# EKS gives the token to each container that the pod does not name. Only the one that uses the bucket may have it.
with_token=$(jq --raw-output '[.items[] | select(.spec.template.spec.serviceAccountName | IN("ate-api-server", "atelet")) |
	.metadata.name as $pod | .spec.template | (.metadata.annotations["eks.amazonaws.com/skip-containers"] // "" | split(",")) as $skip |
	(.spec.containers + (.spec.initContainers // []))[].name | select(IN($skip[]) | not) | "\($pod)/\(.)"] | sort | join(" ")' "$tmp/aws.json")
[[ $with_token == "ate-api-server/objectstore-plugin atelet/objectstore-plugin" ]] || fail "these get the token for AWS: $with_token"
! grep -q AWS_SECRET_ACCESS_KEY "$tmp/aws.json" || fail "a pod gets a key with the storage aws"
render agent-substrate/crds | apply agent-substrate/crds
render agent-substrate "$(config "{$s3}")" | apply agent-substrate
kubectl create secret generic substrate-db --namespace ate-system --from-literal username=substrate \
	--from-literal "password=$password" --from-file "ca=$tmp/ca.crt"
kubectl create secret generic rustfs-substrate --namespace ate-system --from-literal "access-key=$key" --from-literal "secret-key=$secret"

wait "$tools" || fail "the programs of upstream do not build"
step "built ate-setup and kubectl-ate"
# The same commands as in README.md.
for pool in podcertificate-controller-cas jwt-authority-pool actor-id-ca-pool actor-id-ca-certs egress-mitm-ca-pool; do
	(cd "$tmp/source" && ate-setup create "$pool") >>"$tmp/pools.log" 2>&1 || fail "ate-setup does not make $pool"
done
step "made the key pools"

kubectl rollout status deployment --namespace rustfs --timeout=2m || fail "RustFS does not start"
kubectl port-forward --namespace rustfs service/rustfs-svc 29000:9000 >"$tmp/rustfs.log" 2>&1 &
forwards+=($!)
# The keys stay out of the arguments.
bucket() {
	curl --silent --show-error --fail --max-time 10 --request PUT --aws-sigv4 aws:amz:us-east-1:s3 --config - \
		http://127.0.0.1:29000/substrate <<<"user = \"$key:$secret\""
}
retry 30 bucket || fail "RustFS makes no bucket"
kubectl rollout status daemonset/atelet --namespace ate-system --timeout=3m || fail "atelet does not start"
kubectl wait --for=condition=Available deployment --all --namespace ate-system --timeout=3m || fail "Substrate does not start"
retry 90 kubectl wait --for=jsonpath='{.status.readyReplicas}'=2 workerpool/actors --namespace ate-workers --timeout=5s || fail "the workers do not start"
step "Substrate runs, with a worker on each of two nodes"

retry 30 kubectl ate create atespace test || fail "the API makes no atespace"
kubectl ate create actor-template --filename test/agent-substrate-actor.yaml
# The template makes a first actor and keeps its snapshot, from which each other one starts.
template_is_ready() {
	kubectl ate get actor-templates --atespace test --output json | tee /dev/stderr | grep -q goldenTag
}
retry 120 template_is_ready || fail "the template is not ready"
kubectl ate create actor word --template word --atespace test
port=28080
kubectl ate proxy actor word "$port:80" --atespace test >"$tmp/proxy.log" 2>&1 &
forwards+=($!)
retry 60 word kept || fail "the actor does not wake"
before=$(word)
[[ $before == "kept "* ]] || fail "the actor lost the word: $before"
step "an actor woke for a request, and has a word"

kubectl ate suspend actor word --atespace test
retry 60 actor_is "ACTOR_STATE_SUSPENDED none *COMPLETED" || fail "the snapshot does not reach the bucket"
step "the actor sleeps, and is in the bucket"

node=$(kubectl ate get actor word --atespace test --output json | jq --raw-output '.status.assignedNode // empty')
[[ -n $node ]] || fail "nobody knows on which node the actor slept"
docker rm --force "$node" >/dev/null
kubectl delete node "$node"
# Until Substrate knows that the worker there is gone, it can give it the actor.
worker_is_gone() {
	kubectl ate get workers --output json | tee "$tmp/workers.log" | jq --exit-status --arg node "$node" '
		[.workers[]? | select(.nodeName == $node)] | length == 0'
}
retry 150 worker_is_gone || fail "Substrate keeps the worker of the lost node"
step "the node $node is gone"
retry 120 word || fail "the actor does not wake without its node"
after=$(word)
[[ $after == "$before" ]] || fail "the actor has '$after', and had '$before'"
[[ $(actor) != *" $node "* ]] || fail "the actor is on the node that is gone"
step "the actor woke on another node, with its word and its memory"

# An actor that is awake when its worker goes away crashes, and goes back to what the bucket has.
word lost >/dev/null
kubectl delete pod --namespace ate-workers --all --force --grace-period 0
retry 90 actor_is "ACTOR_STATE_CRASHED *" || fail "the actor without a worker did not crash"
kubectl ate revert actor word --atespace test
retry 120 word || fail "the actor does not wake after its revert"
after=$(word)
[[ $after == "$before" ]] || fail "the actor has '$after' after its revert, and had '$before'"
step "an actor crashed with its worker, and went back to what the bucket has"

# The Deployment that puts actors to sleep, as before the cluster is turned off. Nothing is awake at first.
suspender() {
	kubectl scale deployment/ate-suspender --namespace ate-system --replicas "$1" &&
		kubectl rollout status deployment/ate-suspender --namespace ate-system --timeout=2m
}
kept=$(word saved)
kept=$(word)
[[ $kept == "saved "* && $(actor) == "ACTOR_STATE_RUNNING "* ]] || fail "the actor is not awake with its new word: $kept"
suspender 1 || fail "the suspender is not ready"
now=$(actor)
[[ $now == "ACTOR_STATE_SUSPENDED none "*COMPLETED ]] || fail "the suspender is ready, and the actor is $now"
suspender 0
kubectl delete pod --namespace ate-workers --all --force --grace-period 0
retry 120 word || fail "the actor does not wake after the suspender"
after=$(word)
[[ $after == "$kept" ]] || fail "the actor has '$after' after the suspender, and had '$kept'"
step "the suspender put an awake actor to sleep, and the actor lost nothing"

step "PASS"
