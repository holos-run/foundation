# Agents and contributors

`CLAUDE.md` is a symlink to this file.

## What this is

The converter that makes a signed CUE module package from an upstream Helm chart
or manifest, and the packages of the Holos foundation. `README.md` says what a
package is and how a release is signed.

- `cmd/holospkg/`: the command, which only reads flags and calls `convert/`.
- `convert/`: the converter, as functions that know no flags. Only
  `pullrequest.go` knows GitHub. `component.cue` goes into every package whose
  `package.yaml` has no `shape`.
- `publish/`: checks a package and puts it in a registry, as functions too.
- `release/`: the script that signs and verifies with cosign. It is not Go, since
  nothing but cosign may run beside the key.
- `packages/package/`: the shared module with the shape of a package, which a person
  wrote. It takes the place of `convert/component.cue`, one package at a time, so change a
  rule that both have in both. A new field goes only here. Its releases stay compatible: see
  the rule below.
- `packages/cluster-ca/`, `packages/argo-cd-apps/`: packages that a person wrote. Each imports
  the shared module in its `component.cue`.
- `packages/network-cilium/resources/`: the component `cilium-resources`, which a
  person wrote. It is a part of the module `network-cilium`, and its `component.cue` is a
  copy of `convert/component.cue`, so change both.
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
  meta-package with parameters, `annotations` and `annotationsFor`, never with `patches`.
  Only a site sets `patches`, `constraints`, `slice`, `noSlice`, `sliceArgs` and `artifactProducer`.
  `holospkg check` and `publish` refuse any other package: fix the package, not the check.
  See "One file for each object" in README.md.
- **An object has two keys,** `<apiVersion>/<kind>` and `<namespace>/<name>`, in Go, in CUE and in
  errors. The keys, the file names and the type of `constraints` are those of the platform policies
  of holos v1beta1, so keep them. See "Select an object" in README.md.
- **A new package imports the shared module from the start,** with `shape` in its
  `package.yaml`, or with the import when you write it by hand. See "The shared shape" in
  README.md.
- **A package names each image with its digest,** in flags and in the texts of a
  `ConfigMap` too. `holospkg convert` adds the digests, and `check` and `publish` refuse
  an image without one. See "Images" in README.md.
- **A meta-package sets defaults and no fixed values**, and it leaves out what only a
  site knows. Write a `tested` version only after `test/cluster.sh` of
  holos-run/shoal passed with it.
- **The shared module stays compatible.** A site gets one `v0` of it for all its packages. So
  `v0` only gains optional fields, a changed default or a narrower type is a new major version,
  and every boolean is `false` by default. The output stays the same, apart from a bug fix with
  its exact difference in `convert/testdata/`. `TestReleaseInterface` and `TestReleaseOutput`
  compare the module with its newest release, in the jobs `test` and `release`. See "What may
  change in v0" in README.md.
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
