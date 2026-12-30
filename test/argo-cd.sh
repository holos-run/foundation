#!/usr/bin/env bash
#
# Lets the packages argo-cd and argo-cd-apps take over a new kind cluster on which everything
# was applied by hand, and tries what they promise. Then it removes the cluster.
#
#   test/argo-cd.sh
#
# It takes the packages from this repository, and needs docker, kind, kubectl, cue, jq, git
# and ssh-keygen. The Git server is a container beside the cluster.

set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."

# for a package that imports the shared module
export CUE_REGISTRY=${CUE_REGISTRY:-packages.holos.run=quay.io/holos-run}

cluster=foundation-argo-cd
server=$cluster-git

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

# render <component> <package> <#Component with a config> writes the objects of a
# component where a site has them.
render() {
	mkdir -p "$site/deploy/$1"
	(cd "packages/$2" && cue export . --out json --expression "{
		apiVersion: \"v1\"
		kind:       \"List\"
		items: [for T in ($3).taskSet.spec.tasks if T.kind == \"Resources\" for Objects in T.resources for O in Objects {O}]
	}") >"$site/deploy/$1/objects.json"
}

# push <message> commits the site.
push() {
	git -C "$site" add --all
	git -C "$site" -c user.name=test -c user.email=test@example.com -c commit.gpgsign=false -c core.hooksPath=/dev/null \
		commit --quiet --message "$1"
	git -C "$site" bundle create --quiet "$tmp/site.bundle" main
	docker cp --quiet "$tmp/site.bundle" "$server:/tmp/site.bundle"
	docker exec --user git "$server" git --git-dir /site.git fetch --quiet --force /tmp/site.bundle main:main
	revision=$(git -C "$site" rev-parse HEAD)
	kubectl annotate application --all --namespace argocd argocd.argoproj.io/refresh=normal --overwrite >/dev/null
}

# apply applies files by hand, the way that Argo CD does.
apply() {
	kubectl apply --server-side --field-manager=argocd-controller "$@"
}

# synced <application>... succeeds when each has the last commit and is Healthy.
synced() {
	local a
	for a; do
		kubectl get application "$a" --namespace argocd --output json |
			jq --exit-status --arg r "$revision" '.status | .sync.status == "Synced" and .sync.revision == $r and .health.status == "Healthy" and .operationState.phase != "Running"' >/dev/null || {
			kubectl get applications --namespace argocd
			return 1
		}
	done
}

get() {
	kubectl get --namespace demo "$@"
}

is() {
	[[ $("${@:2}") == "$1" ]]
}

if grep -qx "$cluster" <<<"$(kind get clusters 2>&1)"; then
	fail "the kind cluster $cluster exists already; to remove it: kind delete cluster --name $cluster"
fi

tmp=$(mktemp -d)
site=$tmp/site
export KUBECONFIG=$tmp/kubeconfig # leaves the user's own file alone

finish() {
	local code=$?
	if ((code)) && [[ -s $KUBECONFIG ]]; then
		kubectl get pods --all-namespaces || true
		kubectl get events --all-namespaces --field-selector type=Warning --sort-by .lastTimestamp | tail -n 30 || true
		kubectl get applications --namespace argocd --output json |
			jq '.items[] | {name: .metadata.name, sync: .status.sync.status, health: .status.health, conditions: .status.conditions, operation: .status.operationState.message}' || true
		kubectl logs --namespace argocd statefulset/argocd-application-controller --tail 30 || true
	fi >&2
	kind delete cluster --name "$cluster" || code=1
	docker rm --force "$server" >/dev/null || code=1
	rm -rf "$tmp"
	exit "$code"
}
trap finish EXIT
trap 'exit 130' INT

# helm.kubeVersion in each package.yaml names the same version.
kind create cluster --name "$cluster" --wait 2m \
	--image kindest/node:v1.37.0@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5
step "made the cluster"

ssh-keygen -q -t ed25519 -N '' -f "$tmp/key"
docker build --quiet --tag "$server" - >/dev/null <<-'EOF'
	FROM alpine:3.22
	RUN apk add --no-cache git openssh-server && ssh-keygen -A && \
	  adduser -D -s /usr/bin/git-shell git && passwd -u git && \
	  mkdir /home/git/.ssh && git init --quiet --bare --initial-branch main /site.git && chown -R git /site.git
	CMD ["/usr/sbin/sshd", "-D", "-e"]
EOF
docker run --detach --name "$server" --network kind "$server" >/dev/null
docker cp --quiet "$tmp/key.pub" "$server:/home/git/.ssh/authorized_keys"
docker exec "$server" sh -c 'chown -R git /home/git/.ssh && chmod -R go= /home/git/.ssh'
url=ssh://git@$(docker inspect "$server" --format '{{.NetworkSettings.Networks.kind.IPAddress}}')/site.git

# The site has the layers base, which is never pruned, and management, which is.
git init --quiet --initial-branch main "$site"
keep='"argocd.argoproj.io/sync-options": "Prune=false,Delete=false"'
render argo-cd-crds argo-cd/crds '#Component'
render argo-cd argo-cd "#Component & {annotations: $keep}"
render argo-cd-apps argo-cd-apps "#Component & {config: {
	repoURL: \"$url\"
	applications: base: components: [\"demo\"]
	applications: management: {
		components: [\"argo-cd-crds\", \"argo-cd\", \"extra\"]
		prune: true
		ignoreDifferences: [{kind: \"Secret\", name: \"token\", namespace: \"demo\", jsonPointers: [\"/data\"]}]
	}
}}"
mkdir "$site/deploy/demo" "$site/deploy/extra"
cp test/argo-cd/{demo,left}.yaml "$site/deploy/demo/"
cp test/argo-cd/{pruned,kept,token}.yaml "$site/deploy/extra/"

retry 60 apply --recursive --filename "$site/deploy/demo" --filename "$site/deploy/extra" \
	--filename "$site/deploy/argo-cd-crds" --filename "$site/deploy/argo-cd" || fail "the site does not apply"
kubectl rollout status deployment,statefulset --namespace argocd --timeout=4m >/dev/null || fail "Argo CD does not start"
kubectl rollout status deployment/demo --namespace demo --timeout=2m >/dev/null || fail "the demo does not start"
step "applied everything by hand"
before=$(kubectl get pods --all-namespaces --output json |
	jq '[.items[] | select(.metadata.ownerReferences[0].kind != "Job") | [.metadata.uid, .status.containerStatuses[0].restartCount]] | sort')

# insecure: the host key of the server is new each time.
kubectl create secret generic site --namespace argocd --from-literal=type=git --from-literal=url="$url" \
	--from-literal=insecure=true --from-file=sshPrivateKey="$tmp/key"
kubectl label secret site --namespace argocd argocd.argoproj.io/secret-type=repository
push "The site"
apply --filename <(jq '.items |= map(select(.kind == "AppProject" or .metadata.name == "root"))' "$site/deploy/argo-cd-apps/objects.json")
retry 180 synced root base management || fail "an Application is not Synced and Healthy"
after=$(kubectl get pods --all-namespaces --output json |
	jq '[.items[] | select(.metadata.ownerReferences[0].kind != "Job") | [.metadata.uid, .status.containerStatuses[0].restartCount]] | sort')
[[ $before == "$after" ]] || fail "a pod changed when Argo CD took over"
step "Argo CD took over, and no pod restarted"

kubectl scale deployment/demo --namespace demo --replicas=2
retry 60 is 1 get deployment demo --output jsonpath='{.spec.replicas}' || fail "a change by hand stays"
step "a change by hand is put back"

# A person fills the Secret that Git has without data. Another object of the same
# Application then changes, so that a sync runs.
kubectl patch secret token --namespace demo --type merge --patch '{"stringData": {"token": "test"}}'
sed -i 's/value: one/value: two/' "$site/deploy/extra/pruned.yaml"
push "Change a ConfigMap"
retry 90 synced root base management || fail "a new commit is not Synced"
is two get configmap pruned --output jsonpath='{.data.value}' || fail "a new commit is not applied"
is dGVzdA== get secret token --output jsonpath='{.data.token}' || fail "a sync changed data that Argo CD should leave alone"
step "a sync applies a commit, and leaves the data of the Secret alone"

rm "$site/deploy/extra/pruned.yaml" "$site/deploy/extra/kept.yaml" "$site/deploy/demo/left.yaml"
push "Remove three objects"
retry 90 is "" get configmap pruned --ignore-not-found --output name || fail "management does not prune"
retry 60 is "$revision" kubectl get application base --namespace argocd --output jsonpath='{.status.sync.revision}' || fail "base has no new commit"
sleep 10
get configmap kept left >/dev/null || fail "Argo CD pruned what it must keep"
step "only the layer with prune deletes, and not an object with Prune=false"

# What argocd app delete does: the finalizer asks to delete the objects too.
kubectl patch application base --namespace argocd --type merge \
	--patch '{"metadata": {"finalizers": ["resources-finalizer.argocd.argoproj.io"]}}'
uid=$(kubectl get application base --namespace argocd --output jsonpath='{.metadata.uid}')
kubectl delete application base --namespace argocd --timeout=1m
get deployment demo >/dev/null || fail "deleting an Application deleted its objects"
new_application() {
	[[ $(kubectl get application base --namespace argocd --output jsonpath='{.metadata.uid}') != "$uid" ]]
}
retry 60 new_application || fail "root does not make the Application again"
step "an Application leaves its objects when it is deleted, and root makes it again"

step "PASS"
