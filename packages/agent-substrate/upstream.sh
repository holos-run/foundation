#!/usr/bin/env bash
#
# Takes the manifests of Agent Substrate from the fork at one commit, as one file for each object, into
# upstream/ and crds/. For a new version, change commit here, and the version and the digests in
# images.cue. The files have no comments: those of upstream are in manifests/ate-install of the fork.
#
#   packages/agent-substrate/upstream.sh
#
# It needs git, kubectl and holos.

set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")"

commit=682b19fa0891321fce6f02d5d3761537d5cf7648

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

git -C "$tmp" init --quiet source
git -C "$tmp/source" fetch --quiet --depth 1 https://github.com/holos-run/substrate "$commit"
git -C "$tmp/source" -c advice.detachedHead=false checkout --quiet FETCH_HEAD

# ate-setup, the installer of upstream, applies the same files. This leaves out the database, which a
# site brings, the monitoring of GKE, and what gives an actor the Secrets of Kubernetes.
cat >"$tmp/source/manifests/ate-install/kustomization.yaml" <<'EOF'
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - ate-api-server.yaml
  - ate-idp-server.yaml
  - ate-controller.yaml
  - atelet.yaml
  - atenet-router.yaml
  - ate-otel-config.yaml
  - ate-system-networkpolicies.yaml
  - atenet-egress.yaml
  - pod-certificate-controller.yaml
  - sandboxconfig-validation.yaml
  - sandboxconfig-gvisor.yaml
  - generated/role.yaml
  - generated/ate.dev_sandboxconfigs.yaml
  - generated/ate.dev_workerpools.yaml
patches:
  - target: {kind: NetworkPolicy, name: postgres}
    patch: '{$patch: delete, apiVersion: v1, kind: NetworkPolicy, metadata: {name: all}}'
EOF
kubectl kustomize "$tmp/source/manifests/ate-install" >"$tmp/all.yaml"

rm -f upstream/*.yaml crds/*.yaml
holos kubectl-slice --quiet --input-file "$tmp/all.yaml" --output-dir upstream \
	--template '{{.kind}}_{{.metadata.name}}.yaml'
for crd in sandboxconfigs workerpools; do
	mv "upstream/CustomResourceDefinition_$crd.ate.dev.yaml" "crds/$crd.ate.dev.yaml"
done
cp "$tmp/source/LICENSE" upstream/LICENSE
