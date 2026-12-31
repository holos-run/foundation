# Agents and contributors

`CLAUDE.md` is a symlink to this file.

## What this is

The converter that makes a signed CUE module package from an upstream Helm chart
or manifest, and the packages of the Holos foundation. `README.md` says what a
package is and how a release is signed.

- `cmd/holospkg/`: the command, which only reads flags and calls `convert/`.
- `convert/`: the converter, as functions that know no flags. Only
  `pullrequest.go` knows GitHub.
- `publish/`: checks a package and puts it in a registry, as functions too.
- `release/`: the script that signs and verifies with cosign. It is not Go, since
  nothing but cosign may run beside the key.
- `packages/shape/`: the shared module with the shape of a package, which a person
  wrote. A release in `v0` may break a site: see the rule below.
- `packages/cluster-ca/`, `packages/argo-cd-apps/`, `packages/ingress-gateway/`, `packages/keycloak/`: packages that a person wrote. Each imports
  the shared module in its `component.cue`.
- `packages/agent-substrate/`: a person wrote it too. `upstream.sh` in it takes the manifests of upstream from
  our fork. Don't edit the files in its `upstream/` and `crds/`.
- `packages/network-cilium/resources/`: the component `cilium-resources`, which a
  person wrote. It is a part of the module `network-cilium`, and imports the shared module too.
- `packages/network-cilium/`, `network-istio/`, `foundation-shoal/`: the
  meta-packages, which a person also writes. README.md says how to change one.
- `packages/<package>/`: any other package. A person writes `package.yaml`, and
  `holospkg convert` writes the rest. Don't edit a generated file: change
  `package.yaml` or the converter, and convert again.
- `signing-keys/`: the public key that releases are checked with. A change here
  goes together with the copy on holos.run.
- `.github/workflows/dco.yml`: the shared DCO check, which `main` requires.
- `test/`: tests of a package on a kind cluster, for one that Shoal does not test.
- `.github/workflows/test.yml`: the Go tests, `holospkg check -all`, and `test/`.
- `.github/workflows/convert.yml`: converts packages on demand and opens a pull
  request.
- `.github/workflows/release.yml`: publishes and signs a package for a tag.

## Rules

- **This repository is public.** Write no private host, address, customer or
  commercial package into it, commit messages and pull requests included.
- **No secrets** in a file, a workflow log or a repository secret. The signing
  key and the registry's login are secrets of the environment `release` alone.
- **Only the last job of `release.yml` gets the signing key.** It takes a digest, a
  module path and a version. Run no Go, no chart and no action but checkout in it.
- **Pin each action by its full commit SHA**, with the version in a comment. Each
  workflow asks only for the permissions that it needs.
- **Jobs run on GitHub's runners**, never on a runner of our own, since anybody
  can open a pull request here.
- **A package writes one file for each object**, named by the object's keys, and
  its defaults run no Kustomize and no `kubectl-slice`. So set the defaults of a
  meta-package with parameters, `annotations` and `constraints`, never with `patches`.
  Only a site sets `patches`, `noSlice`, `sliceArgs`, `artifactProducer` and a policy, and only a site or a
  meta-package `constraints`.
  `holospkg check` and `publish` refuse any other package: fix the package, not the check.
  See "One file for each object" in README.md.
- **An object has two keys,** `<apiVersion>/<kind>` and `<namespace>/<name>`, in Go, in CUE and in
  errors. The keys, the file names and the type of `constraints` are those of the policy
  of holos v1beta1, so keep them. See "Select an object" in README.md.
- **A package takes its shape from the shared module,** and never from a copy: with `shape` in its
  `package.yaml`, or with the import when you write it by hand. See "The shared shape" in
  README.md.
- **A package names each image with its digest,** in flags and in the texts of a
  `ConfigMap` too. `holospkg convert` adds the digests, and `check` and `publish` refuse
  an image without one. See "Images" in README.md.
- **A meta-package sets defaults and no fixed values**, and it leaves out what only a
  site knows. Write a `tested` version only after `test/cluster.sh` of
  holos-run/shoal passed with it.
- **`v0` may break a site, and never silently.** Within `v0` any field, default, name or output of
  the shared module or of a package may change in a new minor version, since we still look for the
  right shape. A patch version breaks nothing. The pull request shows the break, and the release notes
  give the old form, the new form and what a site changes. For the shared module,
  `TestReleaseInterface` and `TestReleaseOutput` compare it with its newest release and ask for the
  exact difference in `convert/testdata/`. From `v1` on, a break needs a new major version. Every
  boolean is `false` by default. See "What may change in v0" in README.md.
- **Test with `go test ./...` and `go run ./cmd/holospkg check -all`,** with
  `CUE_REGISTRY` as in README.md for both. The tests need `bash`, `kubectl` and Quay.io. A change of
  the converter or of its Helm or CUE version can change every package: convert
  them all again in the same pull request.
- **A package made from upstream has upstream's license.** The converter sees to it.
  When you write a package by hand, add `LICENSE`, and `upstream/LICENSE` when it
  has something of upstream.
- **A release tag is `<package>/vX.Y.Z`**, on a commit of `main`. It is permanent,
  and it starts a real release. Test with a registry of your own, as README.md says.

## Commits and pull requests

`main` takes changes by pull request only, and each must pass `dco / dco` and
`test`. Sign
every commit with GPG and give it a DCO sign-off: `git commit -s -S`. Write the
subject in the imperative, and say why in a wrapped body above the
`Signed-off-by` trailer. Merge with a merge commit or a squash, which GitHub signs.
