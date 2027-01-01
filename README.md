# The Holos foundation

The open source foundation of [Holos](https://holos.run), as signed CUE module
packages, and the converter that makes a package from an upstream Helm chart or
manifest. It replaces [holos-run/distro](https://github.com/holos-run/distro), which is from
before the packages were signed. The distro stays until this repository has each component
that is still needed.

## What is open source, and what needs a subscription

- **The foundation is open source**, under the Apache License 2.0. It has one release
  channel, the regular one. Security fixes come in the latest version of a package, which is
  the only one supported.
- **Static sites is free** with an account in the [Holos](https://holos.run) console, so that
  you can see what a capability is.
- **A subscription** to Holos Distributes, Inc. adds the other capabilities, the Capability
  Studio, and a stable release channel with security fixes for older versions.

The Capability Studio is how a platform team designs, signs and delivers capabilities of its
own, and decides which publishers its clusters trust. The Studio and the stable channel are
planned, and not available yet. No capability is in this repository.

## Packages

A package is a CUE module named `packages.holos.run/<package>`. The modules are
on Quay.io, and one line tells CUE where:

```shell
export CUE_REGISTRY=packages.holos.run=quay.io/holos-run
```

`packages.holos.run` is only a name in the modules. It has no DNS record.

### Use a package

A package is a function: `config` goes in, and a Holos `taskSet` comes out.

```cue
import "packages.holos.run/coredns"

components: "coredns": coredns.#Component & {
	config: values: service: clusterIP: "10.96.0.10"
	config: workloads: "apps/v1/Deployment": "kube-system/coredns": {
		replicas: 2
		containers: coredns: limits: memory: "256Mi"
	}
	annotations: "argocd.argoproj.io/sync-wave": "-5"
}
```

- `config` has the parameters, and `#Config` lists them with upstream's values.
  Images, requests, limits, replicas, node selectors and tolerations are there by
  rule, by the [two keys](#workloads) of the workload and the name of the container. A
  request or limit of `null` leaves it out.
- `annotations` go on every object that has no value for them.
- `constraints` add fields to the objects that you [select](#select-an-object), such as an
  annotation or a label, and [check](#constraints) what the package sets.
- `patches` are strategic merge patches for what no parameter does, on the objects that you select.
- `buildContext` and `noSlice` are for the files of a component with patches, as
  described [below](#one-file-for-each-object).

A required parameter has no default, since only the site knows the value. Without
it, the render stops and names it. Cilium's `k8sServiceHost` is one.

A package has one component, except `cert-manager`, `trust-manager`, `external-secrets`,
`argo-cd`, `cloudnative-pg`, `keycloak-operator`, `holos-controller`, `holos-authenticator`, `kro`,
`agent-substrate` and `aws-load-balancer-controller`. Their CRDs are a component of their own, so that a site can deploy them first. All have the same
fields:

```cue
import (
	"packages.holos.run/cert-manager/crds"
	"packages.holos.run/cert-manager:cert_manager"
)

components: "cert-manager-crds": crds.#Component & {
	annotations: "argocd.argoproj.io/sync-wave": "-10"
}
components: "cert-manager": cert_manager.#Component
```

A cert-manager `Certificate` must name an ECDSA P-384 key. Any other algorithm, or
none, stops the render.

### Select an object

`constraints`, `patches` and [`config: workloads`](#workloads) select an object by two keys. A
[policy](#policy) has the same two.

| Key | Form | Examples |
| --- | --- | --- |
| Kind | `<apiVersion>/<kind>` | `networking.istio.io/v1/Gateway`, `v1/Service` |
| Name | `<namespace>/<name>`, or `<name>` for an object that has no namespace | `istio-system/public`, `istio-system` |

```cue
components: "coredns": coredns.#Component & {
	constraints: "v1/Service": "kube-system/kube-dns": metadata: annotations: "example.com/owner": "net"
	constraints: [=~"^rbac\\.authorization\\.k8s\\.io/"]: [_]: metadata: annotations: "example.com/owner": "security"
}
```

- **A key selects one object, and a CUE pattern each object that it matches.** `[_]` matches every
  key. Start a pattern with `^` and end it with `$`, since CUE matches anywhere in the key:
  `[=~"^networking\\.istio\\.io/[^/]+/Gateway$"]` is Istio's `Gateway` in every version.
- **The kind alone, such as `Certificate`, is no key.** The render stops, and the error shows the
  form. But a pattern of the kind alone, `["Certificate"]`, selects nothing and gives no error, so
  write `[=~"/Certificate$"]`.
- **CUE unifies the settings of an object,** whichever keys they are under. So a site can override
  the default of a meta-package with the exact key or with a pattern.
- **A key that is no pattern has to select an object,** or the render stops. That holds for a kind
  without a name under it too. A pattern may select nothing, and nothing tells you, since CUE does
  not show a pattern to the package. An optional key, such as `"v1/Secret"?`, may select nothing too.
- **The version is not part of what an object is.** The API server has one object for all versions of
  a group, so a package that has the same group, kind, namespace and name in two versions is refused.
- **A package gives each namespaced object its namespace,** since it cannot know which kinds have one.
  An object without a namespace has its bare name as the key.

The names under `applications`, `loadBalancerIPPools` and `l2AnnouncementPolicies` make objects and select none.

### Workloads

`config: workloads` has the usual settings of each workload of a package, by the same two keys. It
sets a value, and [`constraints`](#constraints) checks the result:

```cue
components: "coredns": coredns.#Component & {
	config: workloads: "apps/v1/Deployment": "kube-system/coredns": replicas: 2
	constraints: "apps/v1/Deployment": "kube-system/coredns": {spec: {replicas: >=2, ...}, ...}
}
```

- **A constraint cannot change a value that upstream has,** such as the replicas. Another value stops
  the render.
- **A misspelled key stops the render** with `field not allowed`, and so does the kind alone.
- **A pattern sets each workload that it matches,** and nothing when it matches none:
  `config: workloads: [=~"/Deployment$"]: [_]: replicas: 2`. The render stops when one of them does not
  have the setting, such as the replicas of a `DaemonSet`, or a container that the pattern names.
- **The version is in the key.** So when upstream moves a workload to a new API version, a setting under
  the old key stops the render.
- A workload is a `Deployment`, `StatefulSet` or `DaemonSet` of the group `apps`, or a `Job` or
  `CronJob` of the group `batch`.

### Constraints

A constraint is unified with each object that it selects. So it can add a field, give a value where
the package has none, and check a value:

```cue
components: "coredns": coredns.#Component & {
	constraints: {
		// Add a label to every object.
		[_]: [_]: metadata: labels: team: "net"
		// Add one only where the package sets none.
		[_]: [_]: metadata: labels: tier: *"platform" | string
		// Check a value.
		["apps/v1/Deployment"]: [_]: {spec: {replicas: >=2, ...}, ...}
	}
}
```

- **It never overrides.** A value that differs from the package's stops the render, and the error
  names the object and the field. To override, use `config` or `patches`.
- **It cannot add to a list,** such as a container. That is a patch.
- **It wins over `annotations`,** which fill in what neither the object nor its constraint has. So one
  object can have an annotation other than that of its component:

  ```cue
  annotations: "argocd.argoproj.io/sync-wave": "-5"
  constraints: "v1/Service": "kube-system/kube-dns": metadata: annotations: "argocd.argoproj.io/sync-wave": "-4"
  ```

  A constraint that takes the annotation from another field of the object, such as `"wave-\(name)"`, needs
  a component without that annotation in `annotations`, or the render stops.
- **It checks the annotations too, and not the patches,** so a patch can undo what it checked. A check
  of what is written is for a [policy](#policy).
- **Give each supported version of a kind a constraint of its own,** optional, since a package can
  move to another version. A field that a version forbids gets a value of another type that says why.
  The error of `_|_` would not name the object:

  ```cue
  constraints: {
  	"example.com/v1alpha1/Widget"?: [_]: {spec: {mode?: {"Forbidden in v1alpha1": _}, ...}, ...}
  	"example.com/v1alpha2/Widget"?: [_]: {spec: {mode!: string, ...}, ...}
  }
  ```

- `annotations: null` and `labels: null` in an object of upstream count as absent.
- **They are for a site.** A meta-package sets them [only as defaults](#change-a-meta-package), so a
  site can set another value. To set constraints for all components of a meta-package at once:
  `_foundation: config: components: [string]: constraints: {...}`.

### Policy

A policy has the last word on every file of a component, whatever made the file. Holos unifies it with
each final object, after the patches and after [your own steps](#add-a-step-of-your-own), and writes
the result. When a policy refuses an object, the render stops, names the object, the field and the line
of the policy, and writes nothing. It needs `holos` v0.110.0 or later, and the
[shared shape](#the-shared-shape).

The policy belongs to the site and not to a package. Set it once, on the final `TaskSet` in the
directory that renders each component:

```cue
// component/component.cue
package holos

// holos sets these tags for each component.
_name:         string @tag(holos_component_name)
_path:         string @tag(holos_component_path)
_buildContext: string @tag(holos_build_context)

holos: _components[_name]
holos: spec: policy: _policy

_policy: object: {
	// Forbid a field.
	["v1/Secret"]: [_]: {
		data?: [string]:       error("no data in Git, use an ExternalSecret")
		stringData?: [string]: error("no data in Git, use an ExternalSecret")
	}
	// Add a label to every object.
	[_]: [_]: metadata: labels: team: "net"
	// Give a default where the file has no value, and check the value.
	["apps/v1/Deployment"]: [_]: spec: replicas: *2 | >=1
	// Pin the images of each workload.
	[=~"^apps/v1/(Deployment|DaemonSet|StatefulSet)$"]: [_]: spec: template: spec: {
		containers:      _pinned
		initContainers?: _pinned
	}
}

// One rule for a list of any length. containers: [{...}] fits only one container.
_pinned: [...{image: =~"@sha256:[0-9a-f]{64}$" | error("pin the image by digest"), ...}]
```

`_components` has the `TaskSet` of each component, by name. That works for every package, for every
component of a meta-package and for a `TaskSet` of your own.

- **Don't set it through a package or a meta-package,** such as with
  `config: components: [string]: taskSet: spec: policy: _policy`. The result is the same, but CUE then marks
  the policy as closed by a definition, and Holos evaluates every component a second time.
- **Always use keys in brackets.** A plain key makes an entry of its own in every component, also in one
  without such an object.
- **Give each field one default at most.** A narrower rule sets a fixed value, not another default.
- **`field?:` checks a field that can be absent, and `field:` adds it.**
- **`error()` is the form for "forbidden".** Holos prints its text, and never a value of a `Secret`.
- **A misspelled field, such as `_limits.raedy`, stops the render when the rule selects an object,** and so
  does a condition that CUE cannot decide. Before that nothing reports it. So try a new rule on an object
  that it should refuse. A misspelled name, such as `_limts`, always stops the render.
- **A `Command` task that validates runs before the policy,** so it does not see what the policy adds.
- **A file that is no Kubernetes object needs `artifact: type:`** in a component with a policy, such as
  `type: "settings"`. No package here writes one. A step of your own can.
- `policyMode: "Required"` on the platform stops the render of a component without a policy. A component
  with `policyMode: "Optional"` can go without. Then a rule of the other components that names one of its
  objects selects nothing, and gives a warning.

[The tutorial](https://github.com/holos-run/holos/blob/v0.110.0/doc/hugo/v1beta1/tutorial/policy.md) has a small site with a policy, and
the errors that it gives.

**To start with a policy,** raise `holos` first, then the shared shape and the packages. Render, and see
that no file changes. Then add one rule at a time and read the difference. A rule that adds a field also
writes the file with another indentation, so read it with `git diff -w`. Set
`policyMode: "Required"` last.

### Which field to use

Holos and the package apply the fields in this order:

| Stage | Field | Use it to | Can it change a value of the package? |
| --- | --- | --- | --- |
| 1 | `config` | set what the package offers as a parameter | yes, through the parameter |
| 2 | `constraints` | add to chosen objects, or check them, before the patches | no, a conflict stops the render |
| 3 | `annotations` | give every object an annotation where neither the object nor its constraint has one | no |
| 4 | `patches` | override what the package made, with Kustomize | yes |
| 5 | tasks of your own, with `artifactProducer: "Caller"` | do any other step on the files | yes |
| 6 | `holos: spec: policy`, on the final `TaskSet` | have the last word on every file | no, a conflict stops the render |

**Use a policy for what has to be true of the committed file.** Use `constraints` to give one object its
own value before `annotations` and the patches, such as a sync wave. A policy comes after `annotations`
and would conflict with the wave that they set.

A key that selects nothing does not do the same in both:

| Key | `constraints` | `policy` |
| --- | --- | --- |
| plain, `"apps/v1/Deployment": "a/b":` | stops the render | a warning |
| an exact name in brackets, `["apps/v1/Deployment"]: ["a/b"]:` | nothing | a warning |
| an exact kind in brackets, `["apps/v1/Deployment"]: [_]:` | nothing | an info line that names the kind |
| a regular expression, or `[_]`, as the kind | nothing | nothing |

### One file for each object

A package writes one file for each object, named by its [two keys](#select-an-object) with `_` for each
slash: `<component>/<apiVersion>_<kind>_<namespace>_<name>.yaml`, such as
`coredns/apps_v1_Deployment_kube-system_coredns.yaml` or `coredns/v1_Service_kube-system_kube-dns.yaml`.
An object without a namespace leaves that part out. So the file names of a pull request say which
objects changed, and a new API version of an object renames its file. The package does this itself, and it runs neither Kustomize nor
[`kubectl-slice`](https://github.com/patrickdappollonio/kubectl-slice) unless the site sets `patches`:

| The site sets | Tasks for the objects | Files |
| --- | --- | --- |
| no `patches` | one `Resources` and one `Artifact` task for each object | one for each object |
| `patches` | the same tasks, with one `Kustomize` task and `holos kubectl-slice` between them | one for each object, with the same names |
| `patches` and `noSlice: true` | the same `Resources` tasks, one `Kustomize` task, one `Artifact` task | `<component>/resources.yaml` |

`patches` without `noSlice` also need the `buildContext`, which holos gives to each component of a
site in a tag:

```cue
import (
	"encoding/json"
	"packages.holos.run/cert-manager:cert_manager"
)

_buildContext: string @tag(holos_build_context)

components: "cert-manager": cert_manager.#Component & {
	patches: "apps/v1/Deployment": "cert-manager/cert-manager": spec: template: spec: priorityClassName: "system-cluster-critical"
	buildContext: json.Unmarshal(_buildContext)
}
```

Kustomize writes YAML with another indentation. So the first patch of a component
changes the text of all its files once.

### Images

A package names each image with its tag and its digest, such as
`coredns/coredns:1.14.7@sha256:...`. That holds for a flag, and for a template in a
`ConfigMap` that a program makes pods from, such as those of `istiod`. A container
runtime goes by the digest, so the signature of the package also covers what is in the
images. It is the digest of the index for all platforms.

`images.gen.yaml` in a package lists the digests that upstream doesn't give. A site
that sets an image itself, such as one in its own registry, gives the digest too.

Istio's settings for the variant of a proxy, `imageType` and the annotation
`sidecar.istio.io/proxyImageType`, do nothing with a digest. To run another proxy
image, name the whole of it in the annotation `sidecar.istio.io/proxyImage`.

### Options

Some packages have options, which a site turns on with a bool, or with the values that only the
site knows. An option sets several chart values that belong together, and it can change what no
parameter can, such as the containers of a pod. All are off by default. Cilium has three, `istiod` has two, and `istio-cni` and `cert-manager` have one:

| Package | Option | What it is for |
| --- | --- | --- |
| `cilium` | `talos` | Talos Linux, which mounts the cgroups itself and refuses the kernel capability `SYS_MODULE`, which Cilium asks for |
| `cilium` | `clusterPool` | a control plane that gives a Node no range of pod addresses: [Cilium does it](#addresses-for-pods) |
| `cilium` | `l2Announcements` | a network that takes no routes from the cluster: Cilium answers ARP for the addresses of `LoadBalancer` Services |
| `cert-manager` | `publicNameservers` | a cluster whose DNS answers names of a public zone itself, and issues certificates for them with a DNS challenge |
| `istio-cni` | `gke` | Google Kubernetes Engine, which keeps CNI plugins in another directory, and needs a `ResourceQuota` in the namespace of `istio-cni` and `ztunnel` |
| `istiod` | `authenticator` | [`kubectl` with a person's account](#kubectl-with-a-persons-account), and each other `AuthorizationPolicy` with the provider `holos-authenticator` |
| `istiod` | `clusterCA` | a `RequestAuthentication` whose issuer has a certificate of the package `cluster-ca`. istiod does not start before the `ConfigMap` `cluster-ca` is in `istio-system`, so make the [`Bundle`](#certificate-authorities-for-every-namespace) first |

```cue
import "packages.holos.run/cilium"

components: "cilium": cilium.#Component & {
	config: options: {talos: true, l2Announcements: true}
	config: values: {
		// KubePrism, the API server's address on each Talos node.
		k8sServiceHost: "localhost"
		k8sServicePort: 7445
	}
}
```

### Webhooks behind a URL

The API server asks a webhook before it writes some objects. It calls the webhook's Service, so it has to
reach the pods. A managed control plane can't always do that, such as the one of Amazon EKS with Cilium's
overlay. `cert-manager`, `external-secrets`, `trust-manager`, `istiod`, `istio-base` and
`aws-load-balancer-controller` have two settings for such a cluster:

```cue
_optional: true

components: "cert-manager": cert_manager.#Component & {
	config: webhooks: {url: "https://cert-manager.webhooks.example.com:9443", optional: _optional}
}
components: "istiod": istiod.#Component & {
	config: webhooks: {url: "https://istiod.webhooks.example.com:9443", optional: _optional}
}
components: "istio-base": istio_base.#Component & {
	config: webhooks: {url: "https://istiod.webhooks.example.com:9443", optional: _optional}
}
```

- **`url` stands for the Service.** Each webhook adds its own path. The package puts the name into the
  certificate of the server, and the authority of that certificate reaches the API server as before.
- **The site makes the way from the URL to the pods.** The package `ingress-gateway` has a
  [setting for it](#the-way-into-a-cluster). In any other way, TLS has to pass through to the pod too. A
  gateway can tell the servers apart by the name, so give each package a name of its own. The API server
  looks the name up in the DNS of the control plane, not in that of the cluster.
- **`istio-base` has a webhook and no server.** Give it the URL of `istiod`.
- **`optional: true` lets a new cluster start** before that way exists: the failure policy is `Ignore`. An
  object is then written also when the webhook doesn't answer, so nothing checks it. A
  `CertificateRequest` lacks the user who asked, and a pod gets no sidecar. Take the setting away as soon
  as each webhook answers.
- **A webhook that doesn't answer costs time.** When the name has no address, the API server goes on
  at once. When packets get lost, it waits for the timeout of the webhook, which is up to 30 seconds for
  cert-manager.
- **istiod makes its validators required itself,** as soon as one of them refuses its test object. That
  holds with `optional: true` too, and it never goes back. So Argo CD has to leave this field alone, or
  both change it back and forth. The packages `istiod` and `istio-base` have the `ignoreDifferences` that
  the `Application` needs, and the list is empty without `optional`:

  ```cue
  components: "argo-cd-apps": argo_cd_apps.#Component & {
  	config: applications: networking: ignoreDifferences: [
  		for C in [components.istiod, components."istio-base"] for I in C.argoCD.ignoreDifferences {I}
  	]
  }
  ```

  The `Application` also needs the sync option `RespectIgnoreDifferences=true`. Without it, each sync
  writes `Ignore` again. `argo-cd-apps` always sets it. A site that writes its own `Application` takes
  `argoCD.syncOptions` of the component too.

- **A conversion webhook of a CRD** gets neither setting. It has no failure policy, since the API server
  can't read an object that it can't convert. None of these packages has one, and the converter refuses a
  new version that brings one.

`cloudnative-pg` has webhooks too, and not these settings.

### Addresses for pods

Each node has a range of pod addresses. By default, the control plane writes it to the Node, and
Cilium reads it there: its mode is `kubernetes`. The controller manager needs `--allocate-node-cidrs`
for that, and Amazon EKS has no setting for it. While `spec.podCIDR` of a Node is empty, Cilium waits,
and no pod there gets an address. For such a control plane, the option `clusterPool` lets Cilium's
operator give the ranges, in the mode `cluster-pool`:

```cue
components: "cilium": cilium.#Component & {
	config: options: clusterPool: ipam: operator: {
		clusterPoolIPv4PodCIDRList: "10.244.0.0/16"
		clusterPoolIPv4MaskSize:    24
	}
}
```

Only the site knows both values, so the render stops without one of them. These allow 256 nodes with
254 addresses each. `kubectl get ciliumnodes` shows the range of each node, and the Node stays without
one.

- **The range must not overlap another network.** That is the network of the nodes, such as the VPC,
  the range of Services, and the networks of your other clusters. The package can't check it, and
  nodes can lose their connection to each other when it does.
- **The size is the length of a prefix,** so a larger number is a smaller range. It has to be larger
  than the one of the range for all pods, and at most 29. The package doesn't check that.
- **To get more addresses, add a range** behind the first, with a space between them. Never change a
  range or the size that a cluster has. The operator reads the ranges when it starts, so restart it:
  `kubectl --namespace kube-system rollout restart deployment/cilium-operator`.
- **The mode can't change on a running cluster** without making all its pods again, and Cilium
  advises against it. Choose it before the first node, and make a new cluster to change it.

### Volumes from Ceph

`ceph-csi-rbd` gives a cluster volumes from a Ceph cluster that exists already. It has the
CSI driver for RBD, and the StorageClass `ceph-rbd`, which is the default one.

```cue
import "packages.holos.run/ceph-csi-rbd:ceph_csi_rbd"

components: "ceph-csi-rbd": ceph_csi_rbd.#Component & {
	config: values: {
		// The addresses of the monitors, with commas between them.
		monitors: "192.0.2.1:6789,192.0.2.2:6789,192.0.2.3:6789"
		storageClass: {
			clusterID: "00000000-0000-0000-0000-000000000000" // what ceph fsid prints
			pool:      "example-rbd"
		}
	}
}
```

- **The driver makes no pool and no user in Ceph.** Make both first. The user needs the
  capabilities `mon 'profile rbd'`, `osd 'profile rbd pool=<pool>'` and
  `mgr 'profile rbd pool=<pool>'`, so it reaches the images of that pool alone.
- **The user's key comes from the site**, in the Secret `csi-rbd-secret` of the namespace
  `ceph-csi-rbd`. It has the keys `userID`, the name without `client.`, and `userKey`.
- **The processors decide the version.** The image of ceph-csi 3.18 and later needs
  x86-64-v3, which has AVX2. This package stays on 3.17.
- **The namespace allows privileged pods**, since the driver mounts volumes on the nodes.
  Nothing else belongs there.
- **Kubernetes cannot change the pool of a StorageClass.** To use another pool, delete the
  StorageClass and apply the new one. The volumes that exist stay in their pool, so let
  the user reach both pools for as long as there are any.
- The driver takes port 8080 on each node for its metrics. Set another one with
  `config: values: nodeplugin: httpMetrics: containerPort`.
- To make another class the default one, patch this one, since a constraint cannot change what the
  package sets:
  `patches: "storage.k8s.io/v1/StorageClass": "ceph-rbd": metadata: annotations: "storageclass.kubernetes.io/is-default-class": "false"`.
- It has no snapshots. The container that makes them is left out, since it needs the types
  of the snapshot controller.

### Secrets from generators and stores

`external-secrets` has [External Secrets](https://external-secrets.io), which makes a `Secret`
from a store outside the cluster or from a generator, such as a new password. It needs the
packages `cert-manager` and `cluster-ca`, which issue the certificate of its webhook. Its CRDs
are a component of their own, as those of cert-manager are:

```cue
import (
	"packages.holos.run/external-secrets/crds"
	"packages.holos.run/external-secrets:external_secrets"
)

components: "external-secrets-crds": crds.#Component
components: "external-secrets": external_secrets.#Component
```

- **Apply it server-side.** Two of its CRDs are close to the size that the annotation of
  `kubectl apply` can have, and a later version can pass it.
- **It has no store.** A `SecretStore` or a generator comes from the site.
- **Whoever can make an `ExternalSecret` in a namespace can use its stores and generators,**
  and also every `ClusterGenerator` and every `ClusterSecretStore`. The Kubernetes roles
  `edit` and `admin` can make one, and a `PushSecret`, which writes to a store. So limit a
  `ClusterSecretStore` to its namespaces with `conditions`.
- `edit` and `admin` cannot change a store or a generator. For that, bind the ClusterRole
  `external-secrets-platform-admin`.
- The controller elects a leader, so a site can set more than one replica.
- While the webhook does not run, the API server refuses to change or delete an
  `ExternalSecret` or a store. The Secrets that exist stay. The webhook has one replica, and
  a site can set more.

### The way into a cluster

`ingress-gateway` has one `Gateway` of Istio, and the certificates of its names. It needs the packages
`gateway-api`, `istiod` and `cert-manager`.

```cue
import "packages.holos.run/ingress-gateway:ingress_gateway"

components: "ingress-gateway": ingress_gateway.#Component & {
	config: {
		listeners: https: hostname: "*.example.com"
		service: type: "LoadBalancer"
		letsEncrypt: {
			staging: true
			cloudflareToken: {name: "cloudflare-api-token", key: "token"}
		}
	}
}
```

An application attaches an `HTTPRoute` to the `Gateway` `ingress` of the namespace `istio-ingress`.
Its namespace needs the label `holos.run/ingress: platform`. Whoever can set that label can answer on
every name of the listener, so `namespaceLabels` of the listener can ask for others.

- **Each listener has a certificate of its own.** A browser uses one connection for all names of a
  certificate, and a listener answers 404 for the names of another one.
- **`letsEncrypt` proves the names with DNS records at Cloudflare,** so Let's Encrypt does not have to
  reach the gateway. The site makes the `Secret` with the token in `istio-ingress`. The token can change
  every record of its zone.
- **Start with `staging: true`.** The limits of the real server are easy to reach, and then you wait
  up to a week. A change to the real server issues the certificates again.
- **`issuerRef` takes any other issuer,** such as the `ClusterIssuer` `cluster-ca`.
- **When the cluster's own DNS answers these names,** cert-manager does not see its records at
  Cloudflare. Turn on its [option](#options) `publicNameservers`.
- **A pod that stops goes on for 20 seconds,** in which its clients find another one.
- **Set `replicas` and never scale the `Deployment`,** which istiod makes and puts back.

**Behind a load balancer that ends no TLS,** such as haproxy in TCP mode, the gateway sees the address
of the load balancer and not that of the client. `proxyProtocol` opens a second port, 8443, for one that
sends the [PROXY protocol](https://www.haproxy.org/download/3.0/doc/proxy-protocol.txt) header:

```cue
config: proxyProtocol: from: ["192.0.2.10/32"]
```

- **It connects to the pods themselves,** whose addresses the headless `Service` `gateway-pods` has.
- **Whoever reaches that port can claim any address.** So a `NetworkPolicy` lets in the addresses in
  `from` alone. It does nothing on a cluster whose network does not obey such policies. A program in the
  network of a node can reach the pods of that node anyway.
- Each listener is there twice, as `https` and `https-proxy`. A route that names no `sectionName` is on both.
- **Give each `requestRedirect` a `port` of 443,** or a client behind the load balancer is sent to port
  8443.

**`restricted` is for clients that may reach some paths alone,** such as a service whose customers
share its addresses. Everybody else reaches every path:

```cue
config: restricted: connectors: {
	addresses: ["198.51.100.0/24"]
	hosts: "api.example.com": paths: ["/mcp"]
	hosts: "upload.example.com": {paths: ["/upload/*"], methods: ["POST"]}
}
```

It needs the address of the client, so the render stops without `proxyProtocol`, unless the `service`
has the type `LoadBalancer` and `externalTrafficPolicy: "Local"`. With that policy the network has to
send connections only to nodes that have a pod.

**`allowed` closes the gateway to everybody else,** while its port can be open to the internet. With
`traceRefusals`, a refused client gets an ID to send you, and the log of the gateway has the address for it:

```cue
config: {
	// People, and the pods of the cluster.
	allowed: ["203.0.113.0/24", "10.244.0.0/16"]
	traceRefusals: true
}
```

```console
$ curl https://api.example.com/
RBAC: access denied
Request ID: 2df1744b-2fad-47e4-ab4b-52f84875a866
$ kubectl logs --namespace istio-ingress deployment/ingress-istio | grep 2df1744b-2fad-47e4-ab4b-52f84875a866
{"client_address":"198.51.100.7","host":"api.example.com","method":"GET","path":"/","request_id":"2df1744b-2fad-47e4-ab4b-52f84875a866",...}
```

- **Name the pods in `allowed`** when they use the names of the gateway. `allowed` needs the address of the
  client, as `restricted` does.
- **A client in `restricted` reaches its own paths,** in `allowed` or not.
- **The port of `webhooks` stays open to all addresses.** A webhook that the control plane can't reach
  stops changes in the whole cluster. So keep that port inside, as before.
- **A listener with `passthrough` closes the connection.** The client gets no ID, but the log has its address
  and the name that it asked for.
- **A name that no listener has** also closes the connection, and leaves no line.
- The log has refusals alone, and the path without its query. Every other answer also has the header
  `x-request-id`. The ID of a client on the internet is replaced, and one with a private address can
  choose its own.

**`passthrough` leaves the TLS to a Service behind the gateway,** which then has the certificate. A
`TLSRoute` names that Service:

```cue
config: listeners: k8s: {hostname: "k8s.example.com", passthrough: true}
```

The gateway sees nothing of such a request, so `restricted` closes the listener to its `addresses`,
and `allowed` to everybody else.

**`webhooks` is for a control plane that can't reach the pods,** such as the one of Amazon EKS with
Cilium's overlay. The gateway is then the way to the [webhooks behind a URL](#webhooks-behind-a-url). It
takes them on port 9443, and people stay on port 443:

```cue
config: {
	service: {type: "LoadBalancer", class: "example.com/lb", annotations: "example.com/scheme": "public"}
	webhooks: {
		servers: "cert-manager": {
			hostname:  "cert-manager.webhooks.example.com"
			namespace: "cert-manager"
			service:   "cert-manager-webhook"
		}
		servers: istiod: {
			hostname:  "istiod.webhooks.example.com"
			namespace: "istio-system"
			service:   "istiod"
		}
		service: {class: "example.com/lb", address: "<private address>", annotations: "example.com/scheme": "internal"}
	}
}
```

| Service | Type | Ports | For |
| --- | --- | --- | --- |
| `ingress-public` | `LoadBalancer`, and there is none when `service` has another type | 443 | people |
| `ingress-webhooks` | `LoadBalancer` | 9443 | the control plane |
| `ingress-istio`, which istiod makes | `ClusterIP` | both | the cluster itself |

- **TLS passes through to the webhook,** which the gateway finds by the name in TLS. Each server gets a
  `TLSRoute` in its namespace, so that namespace has to exist. The other packages have
  `external-secrets-webhook` in `external-secrets`, `trust-manager` in `cert-manager`, and
  `aws-load-balancer-webhook-service` in `kube-system`.
- **Only the namespaces in `servers` can attach a `TLSRoute`.** The gateway goes by their names and not by
  a label that someone can set.
- **Limit who reaches port 9443.** A webhook doesn't ask who calls it. The default load balancer of a cloud
  can be on the internet, so the render stops until `webhooks: service` has a `class`, `annotations` or an
  `address`. Whether they keep it inside is for you to check. Also limit the port in the firewall.
  The `NetworkPolicy` that comes with `proxyProtocol` leaves this port open too.
- **Each load balancer has settings of its own:** `class`, `annotations`, `address`, `nodePort` and
  `externalTrafficPolicy`. The first `service` also has them without `webhooks`. Some clouds, such as
  AWS, take a fixed address from an annotation and not from `address`.
- **The gateway starts without the webhooks.** cert-manager's validation is off in the namespace
  `istio-ingress`, so its certificates can be changed while the way is broken. cert-manager's other webhook
  writes who asked into each `CertificateRequest`, so a new certificate still waits for it when it is
  required. istiod checks the objects of Istio there too.
- **An existing load balancer gets another address.** It belongs to `ingress-istio`, which becomes a
  `ClusterIP`, and `ingress-public` asks for a new one. A fixed `nodePort` is in use until istiod has
  changed its own Service. So an apply of `ingress-public` fails until then: apply again, or give it
  another port.
- **The status of the `Gateway` has no public address,** only the name of `ingress-istio`. Take the address
  from `ingress-public`, also for a program that makes DNS records.
- **`restricted` closes port 9443 to its `addresses`,** since a path means nothing there. Leave the control
  plane out of them.

### Load balancers on AWS

`aws-load-balancer-controller` has the
[AWS Load Balancer Controller](https://kubernetes-sigs.github.io/aws-load-balancer-controller/), which makes
a Network Load Balancer for a `Service`. It needs the packages `cert-manager` and `cluster-ca`, which issue
the certificate of its webhook. Its CRDs are a component of their own:

```cue
import (
	aws_lb_crds "packages.holos.run/aws-load-balancer-controller/crds"
	"packages.holos.run/aws-load-balancer-controller:aws_load_balancer_controller"
)

components: "aws-load-balancer-controller-crds": aws_lb_crds.#Component
components: "aws-load-balancer-controller": aws_load_balancer_controller.#Component & {
	config: values: {
		clusterName: "example"
		region:      "us-east-1"
		vpcId:       "vpc-00000000000000000"
		roleARN:     "arn:aws:iam::111122223333:role/example-load-balancers"
	}
}
```

- **A `Service` has to name the class** `service.k8s.aws/nlb` in `loadBalancerClass`. No webhook writes it, so
  a fault of the controller stops no other `Service`. Without a class, Amazon EKS makes an old load balancer
  of its own.
- **A load balancer is internal,** unless the `Service` has the annotation
  `service.beta.kubernetes.io/aws-load-balancer-scheme: internet-facing`.
  [Upstream's list](https://github.com/kubernetes-sigs/aws-load-balancer-controller/blob/v3.8.0/docs/guide/service/annotations.md)
  has the other annotations, such as those for the subnets, the security groups and a fixed address.
- **The targets are nodes,** by the node port of the `Service`. A pod of Cilium's overlay has no address in
  the VPC, so the controller refuses a `Service` that asks for targets by IP.
- **The site makes the role in AWS,** and the package holds no key. The trust policy of the role names the
  OIDC issuer of the cluster, the audience `sts.amazonaws.com` and the subject
  `system:serviceaccount:kube-system:aws-load-balancer-controller`. EKS gives a pod its token when the pod
  starts, so restart the `Deployment` after a change of `roleARN`.
- **The permissions are in
  [upstream's policy](https://github.com/kubernetes-sigs/aws-load-balancer-controller/blob/v3.8.0/docs/install/iam_policy.json)
  for this version.** It lets the controller change what has the tag `elbv2.k8s.aws/cluster` with any value.
  The value is `clusterName`, so ask for that one when an account has more than one cluster.
- **Istio is the way in for HTTP.** The controller takes no `Gateway`, and there is no `IngressClass` for it. Whoever
  makes one with the controller `ingress.k8s.aws/alb` turns that part on.
- **Its webhook checks each `TargetGroupBinding`,** but not those of the controller itself. The way to a
  [webhook behind a URL](#webhooks-behind-a-url) can be a load balancer that the controller has yet to give its
  nodes, and it could not do that otherwise.
- **Delete each such `Service` before the controller or the cluster.** Otherwise its load balancer stays in AWS,
  and costs money.

### Certificate authorities for every namespace

`trust-manager` has [trust-manager](https://cert-manager.io/docs/trust/trust-manager/), which copies
certificate authorities into a `ConfigMap` of each namespace. It needs the package `cert-manager`, and
runs in the same namespace. Its CRDs are a component of their own.

It has no `Bundle`. This one of a site gives every namespace the authority of the package `cluster-ca`:

```yaml
apiVersion: trust.cert-manager.io/v1alpha1
kind: Bundle
metadata:
  name: cluster-ca
spec:
  sources:
    - secret:
        name: cluster-ca
        key: ca.crt
  target:
    configMap:
      key: ca.crt
```

- **It reads the Secrets of the namespace `cert-manager` alone,** so a source has to be there.
- **Deleting a `Bundle` deletes its copies.** Pods that mount one then do not start.

### Databases

`cloudnative-pg` has the operator of [CloudNativePG](https://cloudnative-pg.io), which runs
PostgreSQL. It needs the packages `cert-manager` and `cluster-ca`, which issue the certificate of
its webhooks. Its CRDs are a component of their own:

```cue
import (
	"packages.holos.run/cloudnative-pg/crds"
	"packages.holos.run/cloudnative-pg:cloudnative_pg"
)

components: "cloudnative-pg-crds": crds.#Component & {
	annotations: "argocd.argoproj.io/sync-options": "Prune=false,Delete=false"
}
components: "cloudnative-pg": cloudnative_pg.#Component
```

The package makes no database. A `Cluster` does, in the namespace of the application that uses it:

```yaml
apiVersion: postgresql.cnpg.io/v1
kind: Cluster
metadata:
  name: db
  namespace: example
spec:
  instances: 1
  storage:
    size: 1Gi
```

- **The application finds the database** `app` at `db-rw.example.svc`, and its user and password in
  the Secret `db-app`, which the operator makes.
- **Deleting a `Cluster` deletes its volumes,** and deleting the CRDs deletes every `Cluster`. So
  let Argo CD delete neither, as above.
- **Apply it server-side.** Two of the CRDs are larger than the annotation of `kubectl apply` can be.
- A `Cluster` without `imageName` gets PostgreSQL 19, whose digest the package has. The `Cluster`
  keeps that image when a later version of the package has another one.
- **A new version of the operator restarts every database,** since each pod runs a part of it. A
  `Cluster` with one instance is away for that time, and one with more moves to a replica.
- **One instance blocks the drain of its node,** since the operator protects it with a
  `PodDisruptionBudget`. Use three instances, or set `enablePDB: false` in the `Cluster` when it
  may be away during a drain.
- It has no backups. A site sets them up in each `Cluster`.
- While the operator does not run, the databases that run go on. But a pod that is lost does not
  come back, no replica takes over, and nobody can make or change a `Cluster`. The operator has one
  replica and elects a leader, so a site can set more.

### Sign-in for people

`keycloak` has one [Keycloak](https://www.keycloak.org) server with one realm, in the namespace
`keycloak`. It needs the package `keycloak-operator`, which makes the namespace, and a PostgreSQL
database that takes TLS. The database can be outside the cluster, or a `Cluster` of
[CloudNativePG](#databases) as here:

```cue
import (
	keycloak_crds "packages.holos.run/keycloak-operator/crds"
	"packages.holos.run/keycloak-operator:keycloak_operator"
	"packages.holos.run/keycloak"
)

components: "keycloak-operator-crds": keycloak_crds.#Component & {
	annotations: "argocd.argoproj.io/sync-options": "Prune=false,Delete=false"
}
components: "keycloak-operator": keycloak_operator.#Component
components: "keycloak": keycloak.#Component & {
	config: {
		hostname: "login.example.com"
		gateway: {name: "ingress", namespace: "istio-ingress"}
		database: {
			host:   "keycloak-db-rw.keycloak.svc"
			name:   "app"
			secret: "keycloak-db-app"
			ca: {name: "keycloak-db-ca", key: "ca.crt"}
		}
		adminSecret: "keycloak-admin"
		realm: settings: displayName: "Example"
		people: ada: {
			email:      "ada@example.com"
			givenName:  "Ada"
			familyName: "Lovelace"
			admin:      true
		}
	}
}
```

- **The site makes the Secret `keycloak-admin`** before the server first starts, with the keys
  `client-id` and `client-secret`. The server stores that client in its database, and reads the Secret
  only once. The client may do everything, so give it a long random secret, and keep that as long as
  the database.
- **The realm follows Git.** The `Job` `keycloak-realm` runs at each sync of Argo CD, and brings the
  settings and the people to what Git has. It leaves alone what Git does not have, such as a client
  that somebody made by hand, and an account or a setting that Git had before. To take a person away,
  set `disabled: true`.
- **Without Argo CD, delete the `Job` before you apply again,** since a `Job` that is done does not run
  a second time.
- **The realm opens protected.** It locks an account for a while after ten wrong passwords, and its
  client `admin-cli` takes no password for a token. A site can change the number in `failureFactor`, and
  not turn either off. Only an administrator can change a username or an email.
- **The route has the realm and the admin console,** and leaves out the realm `master`.
- **One server opens five connections to the database** at most, unless `poolSize` says otherwise.
- **Set `replicas: 2` to lose a node and go on.** One server is away until it runs again on another
  node, and the accounts are in the database.

**The first password** comes from an administrator, and is good for one sign-in, at which the person
sets their own. For the first administrator, this command asks for the password, and shows and stores it
nowhere:

```shell
kubectl exec -it -n keycloak keycloak-0 -c keycloak -- bash -c '
  k="/opt/keycloak/bin/kcadm.sh"; c="--config /tmp/kcadm.config"
  $k config credentials --server http://localhost:8080 --realm master --client admin $c &&
  $k set-password -r default --username ada --temporary $c
  rm -f /tmp/kcadm.config'
```

It asks first for the secret of the client `admin`, which is `client-id` in `keycloak-admin`. An
administrator does the same for others at `https://login.example.com/admin/default/console/`, under
Users, Credentials.

**Groups come from Git too,** through the [Holos controller](#groups-and-clients-of-the-realm):

```cue
config: {
	controller: true
	groups: ["platform/owners", "platform/viewers"]
	people: ada: groups: ["platform/owners"]
}
```

- **A token has the groups of a person** in the claim `groups`, each with its full path, such as
  `/platform/owners`. The realm has that claim for every client that is made after it, with `controller`
  or without.
- **Take a person out of a group in `people`.** The controller takes out only the people that it put in, so
  it leaves alone somebody that an administrator put in by hand.
- **A group that Git no longer has stays in the realm,** without the people that Git had in it. To turn
  `controller` off, take the groups away first, in a sync of its own: the controller needs its login to empty them.
- **The controller remembers its members in the cluster.** When a new cluster gets an old database, somebody who left
  Git in between stays in the group. Look at the members once after such a move.
- **The change is in the next token of the person.** A token that they have stays good until it expires,
  five minutes by default.

### Groups and clients of the realm

`holos-controller` has the [Holos controller](https://github.com/holos-run/controller), which keeps the
groups, clients and accounts of a Keycloak realm as objects in the cluster say. Its CRDs are a component of their own:

```cue
import (
	controller_crds "packages.holos.run/holos-controller/crds"
	"packages.holos.run/holos-controller:holos_controller"
)

components: "holos-controller-crds": controller_crds.#Component & {
	annotations: "argocd.argoproj.io/sync-options": "Prune=false,Delete=false"
}
components: "holos-controller": holos_controller.#Component
```

With `controller: true`, the package `keycloak` makes the `Instance` `default` in the namespace
`keycloak`, which the other objects name, and the login of the controller. This needs the package
`external-secrets`, which makes the secret and copies it into the namespace `holos-controller`.

- **Whoever reads that secret can take over every account of the realm.** It can give each one a new
  password, an administrator's too. It is in the two namespaces alone.
- **The controller itself can read and write every Secret of the cluster,** since it puts the secret of a
  client next to the application. So whoever makes pods in `holos-controller` is an administrator of the cluster.
- **An object in another namespace needs a `ReferenceGrant`** of `security.holos.run` in the namespace
  `keycloak`. Give one for a `Client` only to a namespace that you trust with the realm, since `adopt` can
  also take a client of somebody else.
- **`adopt: true` lets an object take a client or a group that is there already.** The database can be older
  than the cluster, and then the objects of a new cluster need it.
- **It talks to Keycloak over HTTPS alone,** at the address of the gateway. A cluster whose issuer is private,
  such as `cluster-ca`, needs the authority in the pod. This patch is in
  [`test/holos-controller-ca.yaml`](test/holos-controller-ca.yaml).

### `kubectl` with a person's account

`holos-authenticator` lets people use `kubectl` with their account in Keycloak, and gives each group a
role. It is for a cluster whose API server takes no OpenID Connect settings, such as one of Google
Kubernetes Engine. It needs `gateway-api`, `cert-manager`, `keycloak` with `controller: true`,
`istiod` with the option `authenticator`, `istio-cni` and `ztunnel`, and a listener of
`ingress-gateway` with `passthrough`:

```cue
import (
	authenticator_crds "packages.holos.run/holos-authenticator/crds"
	"packages.holos.run/holos-authenticator:holos_authenticator"
)

components: "holos-authenticator-crds": authenticator_crds.#Component & {
	annotations: "argocd.argoproj.io/sync-options": "Prune=false,Delete=false"
}
components: "holos-authenticator": holos_authenticator.#Component & {
	config: {
		hostname: "k8s.example.com"
		issuer:   "https://login.example.com/realms/default"
		users: ["ada@example.com"]
		groups: {
			"/platform/owners":  "cluster-admin"
			"/platform/viewers": "view"
		}
		gateway: {name: "ingress", namespace: "istio-ingress"}
		replicas: 2
	}
}
```

A request goes through the ingress gateway, which sees only the name in TLS, to a gateway of this package. That one
asks the authenticator, which checks the token. Then the API server gets the request as an impersonation:

| The token says | The API server sees |
| --- | --- |
| the email `ada@example.com` | the user `oidc:ada@example.com` |
| the group `/platform/owners` | the group `oidc:/platform/owners` |

- **`groups` binds each group to a `ClusterRole`** on the whole cluster. The API server sees no other group
  of a person, unless a `GroupGrant` of `authenticator.holos.run` adds it. The impersonation of
  that group also needs a rule for the `ServiceAccount` `holos-authenticator-impersonator`.
- **Nobody becomes a user or a group that the config does not name.** The account behind the gateway has a
  rule with the names alone, so not even its token gives somebody `system:masters`. But it can
  become each owner, so whoever reads Secrets or makes pods in the namespace `holos-authenticator` is an owner too.
- **A request that brings an impersonation of its own is refused,** so `kubectl --as` does not work here.
- **Keep another way into the cluster,** such as the account of the cloud, for when Keycloak or a gateway is away.
- **It takes only the ID token that `kubectl` got,** and no token of another client of the realm.
- **On a new cluster, the authenticator can answer 403 for some minutes after Keycloak starts.** It asks for the keys
  of the realm less and less often until it gets them, at most every 17 minutes. `kubectl get backends -n
  holos-authenticator` says whether it has them. To ask at once, restart its `Deployment`.
- **With a private issuer, set `trustBundle`** to a `ConfigMap` with its authority, or the authenticator
  does not reach the realm. The pods read it when they start.

#### A server that acts as a person

A server in the cluster can also send the signed token of a person with a request, and the API server sees the
person. Each such server has a backend of its own, with the settings of its tokens:

```cue
components: "holos-authenticator": config: backends: robot: {
	port:     8444
	issuer:   "https://login.example.com/realms/default"
	audience: "robot"
	callers: [{namespace: "robot", podLabels: app: "robot"}]
	groups: ["/platform/viewers"]
}
```

- **The server calls `https://k8s-robot.holos-authenticator.svc`,** which has a certificate of `issuerRef`. Only the pods of
  `callers` reach it. That needs a network that enforces a `NetworkPolicy`.
- **`groups` says which groups of the token the API server sees.** `"all"` is every one, and `refusedGroups` takes some out.
- **`claims` has the claims that a token needs,** and `extra` copies claims into the audit log.
- **The account `robot` in the namespace `holos-authenticator` has no rights until you bind a role.** Use
  [constrained impersonation](https://kubernetes.io/docs/reference/access-authn-authz/user-impersonation/#constrained-impersonation),
  which Kubernetes 1.36 and later has on by default. Then the server can do as a person only what the role says, and only
  when the person can do it too:

  ```yaml
  rules:
    - {apiGroups: [authentication.k8s.io], resources: [users], verbs: ["impersonate:user-info"]}
    - {apiGroups: [authentication.k8s.io], resources: [groups], resourceNames: ["oidc:/platform/viewers"], verbs: ["impersonate:user-info"]}
    - {apiGroups: [""], resources: [pods], verbs: ["impersonate-on:user-info:list"]}
  ```

A person installs [kubelogin](https://github.com/int128/kubelogin), and has this in the kubeconfig. The
file has no secret, so everybody can have the same one:

```yaml
apiVersion: v1
kind: Config
clusters:
  - name: example
    cluster:
      server: https://k8s.example.com
      certificate-authority-data: <the certificate authority of issuerRef, in base64>
users:
  - name: example
    user:
      exec:
        apiVersion: client.authentication.k8s.io/v1
        interactiveMode: IfAvailable
        command: kubectl
        args:
          - oidc-login
          - get-token
          - --oidc-issuer-url=https://login.example.com/realms/default
          - --oidc-client-id=kubectl
          - --oidc-extra-scope=email
contexts:
  - name: example
    context:
      cluster: example
      user: example
current-context: example
```

`kubectl auth whoami` then opens the browser, and prints the user and the groups. The browser has to
reach `localhost:8000` or `localhost:18000` where `kubectl` runs. On another machine, `ssh -L
8000:localhost:8000` does that.

### Object storage

`rustfs` has [RustFS](https://rustfs.com), which keeps objects in buckets behind the S3 API. It
needs the package `external-secrets`, which makes the keys, and a default StorageClass.

```cue
import "packages.holos.run/rustfs"

components: "rustfs": rustfs.#Component & {
	config: values: storageclass: dataStorageSize: "50Gi"
}
```

- **The endpoint is `http://rustfs-svc.rustfs.svc:9000`,** with the region `us-east-1` and the bucket
  in the path. It has no TLS and no address outside the cluster.
- **The keys are in the Secret `rustfs-root`** of the namespace `rustfs`, as `RUSTFS_ACCESS_KEY` and
  `RUSTFS_SECRET_KEY`. They are those of the root user, who can do everything. So give an
  application a user of its own.
- **It is one pod with one volume,** `rustfs-data`, so an update stops it for some seconds, and the
  volume alone protects the data. Do not set `replicas`, since a second pod would need the same volume.
- **The volume is 10 GiB** when a site sets nothing. It can grow and not shrink.
- **Argo CD deletes neither the volume nor the keys** when the package leaves Git. Whoever deletes
  the namespace deletes both.
- **Keep a copy of the Secret** outside the cluster when the data matters. Its third key,
  `RUSTFS_IAM_MASTER_KEY`, encrypts the users on the volume, and RustFS cannot read them without it.
  External Secrets makes the Secret once and never writes into it again. So to have new keys for the
  root user, replace the Secret by hand, keep that third key, and restart the pod.
- The web console is off. `config: values: config: rustfs: console_enable: "true"` turns it on, on
  port 9001.

### Containers that sleep

`agent-substrate` has [Agent Substrate](https://github.com/agent-substrate/substrate), which runs
containers as actors. An actor runs in a sandbox of gVisor on a shared worker. While nobody uses it, it
sleeps in a bucket with its files and its memory, and a request wakes it on any node. The package runs
version 1.1.0 with [the changes of our fork](https://github.com/holos-run/substrate). Its CRDs are a
component of their own:

```cue
import (
	substrate_crds "packages.holos.run/agent-substrate/crds"
	"packages.holos.run/agent-substrate:agent_substrate"
)

components: "agent-substrate-crds": substrate_crds.#Component & {
	annotations: "argocd.argoproj.io/sync-options": "Prune=false,Delete=false"
}
components: "agent-substrate": agent_substrate.#Component & {
	config: {
		issuer: url: "https://container.googleapis.com/v1/projects/example/locations/us-central1/clusters/example"
		storage: gcs: {
			bucket:         "example-snapshots"
			serviceAccount: "substrate-snapshots@example.iam.gserviceaccount.com"
		}
		imageCredentials: {
			config:   "/etc/srv/kubernetes/cri_auth_config.yaml"
			binaries: "/home/kubernetes/bin"
		}
		database: {
			host:   "db.example.com"
			secret: "substrate-db"
			ca: {name: "substrate-db", key: "ca"}
		}
		workerPools: default: {
			replicas: 2
			labels: "example.com/pool": "default"
			requests: memory: "4Gi"
			limits: memory:   "4Gi"
		}
	}
}
```

- **It needs Kubernetes 1.37,** also on the nodes, for the certificates that the kubelet gets for each pod.
- **No pod starts before the key pools are there.** They are Secrets that only the cluster has. Make them
  once, after the namespaces are there, with the installer of upstream. A second run keeps each pool that
  exists. The commit is the one in [`upstream.sh`](packages/agent-substrate/upstream.sh):

  ```shell
  git clone https://github.com/holos-run/substrate && cd substrate
  git checkout 682b19fa0891321fce6f02d5d3761537d5cf7648
  go run ./cmd/ate-setup create podcertificate-controller-cas
  go run ./cmd/ate-setup create jwt-authority-pool
  go run ./cmd/ate-setup create actor-id-ca-pool
  go run ./cmd/ate-setup create actor-id-ca-certs
  go run ./cmd/ate-setup create egress-mitm-ca-pool
  ```

  Argo CD does not know the Secrets, and deletes neither of their namespaces. **The certificates in them
  are good for one year,** and then the parts of Substrate trust each other no more. Nothing renews them:
  upstream has no command for it yet, and we have not tried a way.
- **The database has the list of the actors, and the bucket has what is in them.** Each is worth nothing
  without the other, so keep both, and clean up neither by age. The user of the database has to own it.
  Substrate makes the schema `substrate` in it.
- **With `gcs`, there is no key.** Turn on the API `iamcredentials.googleapis.com`. Give the Google service
  account the roles Storage Object Admin and Storage Bucket Viewer on the bucket. Give the
  ServiceAccount `ate-system/ate-api-server` the same two on the bucket, and Service Account Token Creator on
  the Google service account. Its name in IAM is
  `principal://iam.googleapis.com/projects/<number>/locations/global/workloadIdentityPools/<project>.svc.id.goog/subject/ns/ate-system/sa/ate-api-server`.
  A node gets a token for one actor at a time, and has no right to the bucket itself.
- **With `imageCredentials`, the nodes pull the images of the actors as `ate-system/atelet`,** and not with
  the rights of the node. On Google Cloud, give that ServiceAccount the role Artifact Registry Reader on each
  repository with such images. Nobody needs it for an image that is public.
- **With `aws`, the bucket is on Amazon S3, and there is no key either.** As in the
  [chart of upstream](https://github.com/agent-substrate/substrate/blob/e25999d9378a3ea22b66ef61b6bc9bb90c92c818/charts/substrate/values-example.yaml#L85-L94),
  each of the two ServiceAccounts that use the bucket has an IAM role of its own, by the annotation
  `eks.amazonaws.com/role-arn`:

  ```cue
  storage: aws: {
  	bucket: "example-snapshots"
  	region: "us-east-2"
  	roles: {
  		"ate-api-server": "arn:aws:iam::123456789012:role/substrate-api"
  		atelet:           "arn:aws:iam::123456789012:role/substrate-atelet"
  	}
  }
  ```

  Each role trusts the OIDC provider of the cluster for the audience `sts.amazonaws.com` and one subject,
  `system:serviceaccount:ate-system:ate-api-server` or `system:serviceaccount:ate-system:atelet`. Upstream has no
  policy for them. These are the actions that its code calls:

  | Role of | On the bucket | On what is in it |
  | --- | --- | --- |
  | `ate-api-server` | `s3:ListBucket` | `s3:GetObject`, `s3:PutObject`, `s3:DeleteObject`, `s3:AbortMultipartUpload` |
  | `atelet` | | `s3:GetObject`, `s3:PutObject`, `s3:AbortMultipartUpload` |

  **Each node can read and write the files of every actor,** and not of one actor at a time as with `gcs`. EKS gives
  a token for the role to the container `objectstore-plugin` of each pod alone, for an hour at a time. With `imageCredentials`,
  `atelet` gets it too, since the credential provider of EKS signs in to ECR with it. EKS does so when the pod starts, so
  restart `ate-api-server` and `atelet` after a change of `roles`. Set
  `http_put_response_hop_limit` of the nodes to 1, so that no pod gets the role of its node.
- **With `s3`, the bucket is in a store such as `rustfs`:** `storage: s3: {bucket: "substrate", endpoint:
  "http://rustfs-svc.rustfs.svc:9000", secret: "rustfs-substrate"}`. Every node has the keys of the
  Secret, so make a user that can open this bucket alone. The site makes the bucket too.
- **An actor that is awake is on its node alone.** When the node is lost, the actor crashes. It stays so until
  `kubectl ate revert actor <name> -a <atespace>` takes it back to what the bucket has. What came after is
  lost. When a node is drained, the main process of the actor gets a SIGTERM. If it goes on, whoever runs the
  actors has 30 minutes to put it to sleep with `--mode=sync`. So nodes that can go at any time, such as Spot,
  are for actors that sleep soon after each use.
- **A node that vanishes without a word is in the list for about a minute more.** An actor that somebody wakes
  in that time can get a worker there, and crashes. `revert` helps here too, and nothing is lost.
- **An actor that just fell asleep is on its node alone too,** until `uploadDelay` is over and the bucket
  has it. `kubectl ate suspend actor <name> -a <atespace> --mode=sync` waits for the bucket.
- **Substrate has rights of its own.** Who may do what is in its database and not in Kubernetes. The `owners` may do
  everything. `callers` are the only programs that reach an actor, apart from `kubectl ate proxy`. A pod reaches the API only from a
  namespace with the label `ate.dev/api-access: "true"`.
- **Its three namespaces are for administrators alone.** The pods of `ate-system` and `ate-workers` are
  privileged, since they make the sandboxes. `podcertificate-controller-system` has the keys that sign the
  identity of every pod. Let nobody else make a pod or read a Secret there.
- **After you change a password or a key in a Secret, restart the pods of `ate-system`.** They read it at
  their start.
- **Put every actor to sleep before you turn off the cluster or its nodes.** Set `suspender: true`, which adds a
  Deployment without a pod. Argo CD may not put the replicas back meanwhile, so stop it first. The first command stops
  the way in, so that no request wakes an actor again. The third returns when the bucket has each actor:

  ```shell
  kubectl -n ate-system scale deployment atenet-router --replicas=0
  kubectl -n ate-system scale deployment ate-suspender --replicas=1
  kubectl -n ate-system rollout status deployment ate-suspender --timeout=10m
  ```

  When it does not become ready, its log names what is still awake. An actor that crashed does not hold it up.
- **It leaves out** the sandboxes with a virtual machine, and the provider that gives an actor the Secrets of
  Kubernetes.

### Kinds of your own

`kro` has [KRO](https://kro.run), the Kube Resource Orchestrator. A `ResourceGraphDefinition` names a kind and
the objects that KRO makes for each instance of it. Its CRDs are a component of their own:

```cue
import (
	"packages.holos.run/kro"
	"packages.holos.run/kro/crds"
)

components: "kro-crds": crds.#Component & {
	annotations: "argocd.argoproj.io/sync-options": "Prune=false,Delete=false"
}
components: "kro": kro.#Component
```

- **KRO starts with no right to make your objects.** Upstream's default lets it do everything on the cluster. Here
  it can write a `ConfigMap`, a `CustomResourceDefinition` and its own kinds. For anything else, a
  definition needs a `ClusterRole` with the label `rbac.kro.run/aggregate-to-controller: "true"`. It gives
  `get`, `list`, `watch`, `create`, `update`, `patch` and `delete` on each kind that the definition makes, and
  `get`, `list`, `watch`, `update` and `patch` on the new kind and its `status`. These rights hold in every
  namespace, and for reading `Secrets` too.
- **Only Argo CD writes a definition,** since KRO makes what it says with rights that a person does not have. The
  policy `kro-definition-guard` names the account of the package `argo-cd`, and refuses an administrator too.
- **KRO makes, changes and deletes only the objects of an instance,** and only the CRDs that it made. The policy
  `kro-write-guard` goes by the label that KRO gives them. It lets a definition take over an object that exists,
  so a definition with more rights needs a narrower policy of its own.
- **KRO keeps the CRD of a definition that goes away,** and so the instances of the kind.

### A cluster that follows a Git repository

`argo-cd` has [Argo CD](https://argo-cd.readthedocs.io), and `argo-cd-apps` tells it what to apply:
one `Application` for each layer of the cluster, and the `Application` `root`, which has the
others and itself. So a merge changes the cluster, Argo CD included.

```cue
import (
	argo_cd_crds "packages.holos.run/argo-cd/crds"
	"packages.holos.run/argo-cd:argo_cd"
	"packages.holos.run/argo-cd-apps:argo_cd_apps"
)

let Keep = {"argocd.argoproj.io/sync-options": "Prune=false,Delete=false"}

components: "argo-cd-crds": argo_cd_crds.#Component
components: "argo-cd": argo_cd.#Component & {annotations: Keep}
components: "argo-cd-apps": argo_cd_apps.#Component & {
	config: {
		repoURL: "git@github.com:example/site.git"
		// The names of the components, which are directories in deploy/.
		applications: networking: components: ["cilium", "coredns"]
		applications: management: {
			components: ["argo-cd-crds", "argo-cd"]
			prune: true
		}
	}
}
```

- **A person applies the first time.** Apply the components server-side as the field manager
  `argocd-controller`, then the `AppProject` and the `Application` `root`. Argo CD takes over
  what is there, and no pod restarts: it only adds its annotation
  `argocd.argoproj.io/tracking-id`.
- **A change by hand is put back** in every layer, when it is to a field that Git sets.
- **A sync that never gets healthy ends after 30 minutes.** Until then Argo CD applies no other
  commit of that layer. `argocd app terminate-op` ends it at once. Argo CD does not try a
  commit again whose sync ended that way: `argocd app sync` does, and so does the next commit.
- **Argo CD deletes nothing that Git no longer has, unless the layer has `prune: true`.** Even
  then it keeps an object with the sync option `Prune=false`. Set that on Argo CD itself, as above,
  on namespaces, and on what holds data. The CRDs of Argo CD have it already.
- **Deleting an `Application` leaves its objects**, also when a person asks to delete them too. To
  remove a layer, take it out of the config, since `root` makes an `Application` again that Git
  still has. After the merge, delete the `Application` and then its objects by hand.
- **To move a component out of a layer with `prune: true`,** first turn `prune` off, in a merge of
  its own. Otherwise Argo CD can delete the objects before the other layer has them.
- **A private repository needs a key** in a `Secret` with the label
  `argocd.argoproj.io/secret-type: repository`. The site does not commit it.
- `ignoreDifferences` has the fields that a sync leaves alone, such as the data of a `Secret` that
  a person fills. Its form is Argo CD's own: a kind outside the core group needs its `group` too.
- Put components whose [sync waves](#use-a-whole-layer) belong together in one `Application`.
- It comes without Dex and without notifications. Until a site sets up sign-in, the way in is
  `kubectl port-forward` and the user `admin`.

### Use a whole layer

A meta-package pulls in several packages whose versions were tested together, and
gives back the `taskSets` of all components, by name:

| Meta-package | Components |
| --- | --- |
| `network-cilium` | `cilium`, `cilium-resources`, `coredns`, `gateway-api`, `cert-manager-crds`, `cert-manager`, `cluster-ca` |
| `network-istio` | `istio-base`, `istiod`, `istio-cni`, `ztunnel`, and the same ones without `cilium` |
| `foundation-shoal` | everything in both |

```cue
import "packages.holos.run/foundation-shoal:foundation_shoal"

_foundation: foundation_shoal.#MetaPackage & {
	config: components: {
		cilium: config: values: k8sServiceHost: "api.example.com"
		coredns: config: workloads: "apps/v1/Deployment": "kube-system/coredns": replicas: 3
	}
}

// _foundation.taskSets.cilium is the TaskSet of Cilium, and so on.
```

A component there takes every field of its package, such as `config`,
`constraints`, `patches` and `artifactProducer`. For `patches`, give the `buildContext` to
`#MetaPackage` once, beside `config`.
CUE merges components by name, so a platform has one CoreDNS although both network
packages ask for it. Settings that conflict stop the render. What a meta-package
sets is a default, so a site can always set another value.

v0.4.0 of each meta-package is the first one whose components all take the shared shape. A site
that comes from v0.3.0 gets the same objects, in files with other names, and Helm charts get the
label `app.kubernetes.io/managed-by: Holos`. Take it with
`cue mod get packages.holos.run/foundation-shoal@v0.4.0`, which raises the other packages too, and
delete the old files of your render. Then:

- **`slice: true` is refused.** Take it out. After a patch a component writes one file for each
  object, and needs the `buildContext`. `noSlice: true` keeps one `resources.yaml` without it.
- **`config: workloads` takes full keys only,** such as `"apps/v1/Deployment": "kube-system/coredns"`.
- **`cue.mod/holos.keys` needs a line for the shared shape** when it names single
  packages. [Verify a package](#verify-a-package) has the key.

v0.5.0 takes v0.3.0 of the shared shape, which [breaks some sites](#what-may-change-in-v0). Take both
in one change with `cue mod get packages.holos.run/foundation-shoal@v0.5.0`. A site that gets v0.3.0 of
the shared shape with an older meta-package does not render, since `network-cilium` before v0.5.0 sets
`annotationsFor`.

v0.6.0 takes v0.4.0 of the shared shape, so that a site can set a [policy](#policy). Nothing else
changes: `cue mod get packages.holos.run/foundation-shoal@v0.6.0`.

v0.7.0 takes the shared shape under [its new name](#the-new-name-of-the-shared-shape),
`packages.holos.run/shape`. Raise all packages of the site in the same change.

`cilium-resources` has what a cluster needs from Cilium after Cilium runs. A person wrote
it, in [`packages/network-cilium/resources`](packages/network-cilium/resources):

- `ambientHostProbes` is on by default. It lets the probes of the kubelet reach the pods
  of Istio's ambient mesh in a namespace whose `NetworkPolicy` refuses other traffic.
- `loadBalancerIPPools` has the addresses that `LoadBalancer` Services get, by the name of
  the pool.
- `l2AnnouncementPolicies` says which nodes announce them, and on which interfaces. It
  needs Cilium's option `l2Announcements`.

```cue
_foundation: foundation_shoal.#MetaPackage & {
	config: components: {
		cilium: config: options: l2Announcements: true
		"cilium-resources": config: {
			loadBalancerIPPools: ingress: blocks: [{start: "192.0.2.10", stop: "192.0.2.19"}]
			l2AnnouncementPolicies: ingress: interfaces: ["^eth0$"]
		}
	}
}
```

Holos does not order the installation. The meta-packages put the sync waves of
Argo CD on the objects, from -40 to -10, for one `Application` that has the whole
layer:

| Wave | Objects |
| --- | --- |
| -40 | the CRDs of Gateway API and cert-manager, and `istio-base` |
| -30 | Cilium and CoreDNS |
| -20 | cert-manager and `cilium-resources` |
| -10 | `cluster-ca`, Hubble's relay and certificates, and the rest of Istio |

Cilium registers the types of `cilium-resources` when it starts. So these objects come in a
later wave, and they have the sync option `SkipDryRunOnMissingResource=true`, since Argo CD
could not plan the sync without it.

This was tested on a new cluster with the sync option `ServerSideApply=true`, and
with Argo CD on another cluster, since a new one has no network for it yet.

## Convert an upstream chart or manifest

`holospkg` makes a package from its `packages/<package>/package.yaml`, the only
file of a package that a person writes. It names the upstream URL, version and
digest, the Helm values that fix the shape, and the chart values that stay open as
parameters. It also names upstream's license file with a digest, since many charts
don't ship it. [`convert/spec.go`](convert/spec.go) describes every field, and
[`packages/coredns/package.yaml`](packages/coredns/package.yaml) is an example.

```shell
go run ./cmd/holospkg convert -package packages/coredns -version 1.48.2 -sha256 7543caa3d30ef91660bf4373384ef657e09fdb42133d4163b0792613c808a464
```

For a chart in a registry, the URL is `oci://<registry>/<repository>:{version}` and the digest is that of the
chart's archive, as in [`packages/kro/package.yaml`](packages/kro/package.yaml).

A manifest that upstream publishes in several files has the others in `upstream: files`, each with its
own digest. One for `kubectl apply -n` names no namespace, so `namespace` says where its objects go.
[`packages/keycloak-operator/package.yaml`](packages/keycloak-operator/package.yaml) has both.

Without a digest for a new version, it refuses and prints the one that it found.
It writes the package only when the package gives the same objects as upstream, apart
from the [digests of images](#images). It also refuses:

- a chart that makes a key while it renders, or a `Secret` with content, since
  every customer would get the same one
- a parameter that changes something that the package can't follow, such as the
  number of objects
- a new version whose license changed, until someone reads it and writes its
  digest into `package.yaml`

The converter sees only what the chart does with one probe value. So don't make a
parameter of a chart value that a template compares with something, such as a
`Service` type. Fix it in the values instead. A package also doesn't run the checks
of the chart, so give a parameter a `pattern` when the chart refuses some values.

For such a value, `package.yaml` can have an [option](#options), with a `description` and the
`values` that it sets. The converter renders the chart with every combination of the
options, and it writes the package only when the package gives the same objects as upstream
in each of them. An option can't set a parameter, and one that changes nothing is refused.

An option can also have `parameters` of its own, for values that only a site knows. Its `values` have
an example of each. A site turns such an option on with a struct of them in place of the bool, and the
package does not render without each one. [`packages/cilium/package.yaml`](packages/cilium/package.yaml)
has one.

`webhooks` in `package.yaml` gives a package the [settings for its webhooks](#webhooks-behind-a-url). It
says where the certificate of the server gets the name of the URL: in which list of which object, and what
the item looks like. `setsFail` names the kind of webhook configuration that the software changes from
`Ignore` to `Fail` itself. [`packages/istiod/package.yaml`](packages/istiod/package.yaml) has both. All
webhooks of the package have to name one Service, since a site gives one URL.

Neither an option nor a parameter can remove a container that the chart always has. For that, `patches` in
`package.yaml` takes a list of `{name: <name>, $patch: delete}`, as
[`packages/ceph-csi-rbd/package.yaml`](packages/ceph-csi-rbd/package.yaml) does. To add fields to one
item of a list, it takes `{name: <name>, $patch: merge, ...}`, as
[`packages/aws-load-balancer-controller/package.yaml`](packages/aws-load-balancer-controller/package.yaml)
does. `{version}` stands for the upstream version, such as in the tag of an image. These `patches` take
the [full keys](#select-an-object) alone, and no pattern. When upstream moves an object to a new API
version, the conversion stops and names the new key.

Helm does not manage the objects of a package. So the converter changes the label
`app.kubernetes.io/managed-by: Helm` to `Holos`, in pod templates and CRDs too. It adds the label to no
object, and it leaves `helm.sh/chart` and the older `heritage`. It refuses a chart that has the label
with `Helm` where it can be a selector. It does not see a selector in a text, such as a flag, so look for one
when you add a package.

`convert` asks the registry of each image that upstream names by a tag alone for the
digest of that tag, and puts it behind the tag. It does so every time, so a new version
gets the digests of its own images. It refuses an image without a tag. That happens when
a program puts the name together from parts, as istiod does. Then set the whole name in
the values, where `{version}` stands for the upstream version, as
[`packages/istiod/package.yaml`](packages/istiod/package.yaml) does. The converter can't
see a name that is only in the code of a program, so look for one when you add a package.

It renders charts with the Helm library in `go.mod`, so nothing else has to be
installed. It leaves Helm hooks out, and names them in the pull request.
[`packages/argo-cd/package.yaml`](packages/argo-cd/package.yaml) shows how to keep one that a chart
needs, as a hook of Argo CD.

```shell
export CUE_REGISTRY=packages.holos.run=quay.io/holos-run
go run ./cmd/holospkg check -all
```

`check` converts each package again and refuses a generated file that someone
edited. Every pull request runs it. It takes the digests of images from the package and
doesn't ask their registries, so a tag that upstream moves changes nothing. `CUE_REGISTRY` is for
the packages that import [the shared module](#the-shared-shape) or other packages. `convert` and
the Go tests need it for them too.

Several packages that have the same upstream version, such as Istio's four, can go
in one run. Give the directories, and the digests in the same order, with commas
between them.

`packages/cluster-ca` has no upstream, and a person wrote it. `check` only renders
it. The same holds for `packages/network-cilium/resources`, which is a part of
`network-cilium` and has no module of its own. `ingress-gateway`, `keycloak`,
`holos-authenticator` and `agent-substrate` are also by hand. Such a package that has a required parameter also needs an `#Example`, a config
that renders.

`check` also refuses any package, a meta-package included, that does not write
[one file for each object](#one-file-for-each-object) with its defaults, or that names
an image without a digest. No package may set `noSlice`, `sliceArgs`, `artifactProducer` or
`constraints` to anything but its default, since those are for a site. Only a meta-package may give
`constraints` [defaults](#change-a-meta-package).

[`test/external-secrets.sh`](test/external-secrets.sh) installs `external-secrets` from your clone
on a new kind cluster, makes a Secret with a generated password, and removes the cluster. It takes
about two minutes, and every pull request runs it.

[`test/argo-cd.sh`](test/argo-cd.sh) does the same for `argo-cd` and `argo-cd-apps`. It applies a
small site by hand, lets Argo CD take it over from a Git server, and tries each promise
[above](#a-cluster-that-follows-a-git-repository), in about three minutes.

[`test/data-services.sh`](test/data-services.sh) does it for `cloudnative-pg` and `rustfs`. It writes
a row and an object, replaces both pods, and reads them again.

[`test/ingress-gateway.sh`](test/ingress-gateway.sh) does it for `ingress-gateway` and `trust-manager`.
It asks the gateway as a pod, and as a load balancer outside the cluster that sends the PROXY protocol
header, in about three minutes.

[`test/keycloak.sh`](test/keycloak.sh) does it for `keycloak-operator` and `keycloak`, with a database of
`cloudnative-pg`. It signs a person in, loses a server, and changes the list of people.

[`test/holos-authenticator.sh`](test/holos-authenticator.sh) does it for `holos-controller`,
`holos-authenticator` and the options of `istiod`. People sign in as in a browser and use `kubectl`, with the
role of their group. Then it tries to get in without one, lets a server act as a person, loses a replica of each part, and moves people to other groups in Git.

[`test/cilium.sh`](test/cilium.sh) does it for the option `clusterPool` of `cilium`, on a cluster whose
control plane gives no Node a range. Two pods on two nodes ask each other.

[`test/kro.sh`](test/kro.sh) does it for `kro`. A definition makes a kind and an instance makes its objects.
Then it tries to write as KRO what KRO may not write.

[`test/agent-substrate.sh`](test/agent-substrate.sh) does it for `agent-substrate`, with `rustfs` and a
PostgreSQL. An actor writes a word and sleeps, its node goes away, and it wakes on another node with its file and
its memory.

[`test/webhooks.sh`](test/webhooks.sh) does it for the [webhooks behind a URL](#webhooks-behind-a-url). The
cluster starts while no webhook answers. Then the API server calls each one through a proxy outside the
cluster, and refuses a server whose certificate lacks the name.

That test takes the image of the AWS Load Balancer Controller from a copy on Quay.io, since AWS's public
registry often refuses GitHub's runners. The package still names the image of AWS. The copy has the same
digest, so the test can't pass with another image. Before you raise the chart, copy the new one, which needs
a login to Quay.io that can write there:

```shell
crane copy public.ecr.aws/eks/aws-load-balancer-controller:<version> \
  quay.io/holos-run/mirror/aws-load-balancer-controller:<version>
```

[`test/gateway-webhooks.sh`](test/gateway-webhooks.sh) does it for the setting `webhooks` of
`ingress-gateway`. The API server calls each webhook through the gateway, and a site answers at the other
load balancer. Then the gateway and istiod start again while the way is broken.

### On GitHub

The workflow [`convert`](.github/workflows/convert.yml) runs the same command and
opens a pull request. For a new version, start it on `main`:

```shell
gh workflow run convert.yml -f package=coredns -f version=1.48.2 -f sha256=7543caa3d30ef91660bf4373384ef657e09fdb42133d4163b0792613c808a464
```

`package` and `sha256` also take several, such as
`package=istio-base,istiod,istio-cni,ztunnel`, for one pull request.

For a new package, push a branch that has only its `package.yaml`, and start the
workflow there with `--ref <branch>`. The pull request has both commits.

GitHub holds the checks of such a pull request until someone with write access
approves them. The branch `convert/<packages>-<version>` must not exist yet.

The converter also writes the license files of the package:

| File | What it is |
| --- | --- |
| `LICENSE`, `NOTICE` | the license of this repository, and what the package is made from |
| `upstream/LICENSE` | the license of the upstream project |
| `upstream/NOTICE` | its notice, when `package.yaml` names one |

## The shared shape

`packages/shape` is the CUE module `packages.holos.run/shape`. It has the part that every
package has in common: the fields that a site sets, the tasks, the patches and the rules that
stop a render. Its releases are signed as those of a package are.

**Every package of the foundation takes its shape from there.** Such a package has
`packages.holos.run/shape` in the `deps` of its `cue.mod/module.cue`.

For a package that `holospkg` makes, the field `shape` in `package.yaml` has the version of the shared
module. It has to be there, with v0.5.0 or later:

```yaml
module: packages.holos.run/demo@v0
shape: v0.5.0
```

`holospkg convert` writes the import and the dependency. To take a newer version of the shared
module, change `shape` and convert again. That changes this package alone, but
[a site can get a newer version](#what-may-change-in-v0) than its packages ask for. A site asks for
one itself with `cue mod get packages.holos.run/shape@v0.5.0`.

A package that a person writes imports the module itself, with the version in the `deps` of its
`cue.mod/module.cue`. It embeds the shape and gives it a name, a `#Config` and the objects:

```cue
import "packages.holos.run/shape"

#Component: {
	shape.#Component
	config: #Config
	parts: {name: "demo", #Schema: #Config, resources: _resources}
}
```

`resources` has the objects by the [two keys](#select-an-object). The render stops when a key does not
fit its object.

`parts` is for the package alone, and a site never sets it. A package that adds fields of its own to
`#Component` declares them in the same struct that embeds the shape. In another one, CUE refuses them.

`sliceArgs` are part of a command that runs on the computer that renders. Put nothing in them that
comes from outside the site.

`#KubectlSlice` is the step with `kubectl-slice` alone, for a pipeline of your own. Its field
`task` is the task. `#ContainerResources` merges the requests and limits of a container with
those of upstream.

`holospkg check` and `publish` only compile this module, since it has no objects. They render each
package that uses it a second time, with a caller that takes every file as it is, and refuse one
that then gives other objects.

### Add a step of your own

A site can change every file of a package, or check it, before it is written. It sets
`artifactProducer: "Caller"`. The package then applies the patches and runs `kubectl-slice` as
always, but it stops at its intermediate files, and the site produces the artifacts.

- The path of an intermediate file is the path of the artifact with `intermediate/` in front:
  `coredns/v1_Service_kube-system_kube-dns.yaml` comes from
  `intermediate/coredns/v1_Service_kube-system_kube-dns.yaml`. That
  is the same with and without patches. Only with `patches` and `noSlice` is there one file,
  `resources.yaml`.
- `artifacts` has each file that the package declares, by its path. `task` is the name of its
  `Artifact` task, and `intermediate` the path of its intermediate file. Read the name of the task
  there, since it ends in a hash.
- The site adds tasks of its own, and gives each `Artifact` task its `inputs`, with exactly one path.
  An artifact without `inputs` stops the render, and the error names its task.
- Start the names of your tasks with `caller-`. The shape never uses such a name, so a patch or a
  later version can't add a task with the same name.

This site adds a label to every object of `coredns`:

```cue
package holos

import (
	"encoding/json"
	"packages.holos.run/coredns"
)

_buildContext: string @tag(holos_build_context)

components: "coredns": coredns.#Component & {
	artifactProducer: "Caller"
	artifacts:        _
	buildContext:     json.Unmarshal(_buildContext)
	taskSet: spec: tasks: {
		"caller-label": {
			kind: "Command"
			inputs: ["intermediate/coredns"]
			output: "labeled"
			command: args: ["bash", "label.sh", buildContext.tempDir + "/intermediate", buildContext.tempDir + "/labeled"]
		}
		for Path, A in artifacts {(A.task): inputs: ["labeled/\(Path)"]}
	}
}
```

The line `artifacts: _` makes the name known there. `intermediate/coredns` is the directory of the
package, which can differ from the name of the component in the site. holos runs the command in the
root of the site, and this is `label.sh` there:

```bash
#!/usr/bin/env bash
# Usage: label.sh <input directory> <output directory>
set -euo pipefail
cd "$1"
find . -name '*.yaml' | while read -r f; do
  mkdir -p "$2/$(dirname "$f")"
  kubectl label --local -f "$f" example.com/step=yes -o yaml > "$2/$f"
done
```

The same step for a package that comes with a meta-package:

```cue
package holos

import (
	"encoding/json"
	"packages.holos.run/foundation-shoal:foundation_shoal"
)

_buildContext: string @tag(holos_build_context)

_foundation: foundation_shoal.#MetaPackage & {
	buildContext: json.Unmarshal(_buildContext)
	config: components: coredns: {
		artifactProducer: "Caller"
		artifacts:        _
		buildContext:     _
		taskSet: spec: tasks: {
			"caller-label": {
				kind: "Command"
				inputs: ["intermediate/coredns"]
				output: "labeled"
				command: args: ["bash", "label.sh", buildContext.tempDir + "/intermediate", buildContext.tempDir + "/labeled"]
			}
			for Path, A in artifacts {(A.task): inputs: ["labeled/\(Path)"]}
		}
	}
}
```

**Nothing checks what your step writes.** The rules of the package, such as the key of a
`Certificate` and the digest of an image, hold for the files in `intermediate/` and not for what a
step makes of them.

With `"Package"`, the default, a site can't add a task. `sliceArgs` can't change the file names
either: a file that they leave out stops the render, and the shape refuses `--template` and every
flag that names a file or a directory. With `"Caller"` they can, and then the paths in
`intermediate` are wrong, so read the directory. The site still has to write every path in
`artifacts`.

### What may change in v0

**Within `v0` a release may break a site,** also one of a package. We still look for the right shape of a
package, and we find it by trying. What you can expect:

- **Any field, default, name or output may change,** in a new minor version, such as v0.3.0. A patch
  version, such as v0.3.1, breaks nothing.
- **No break is silent.** The notes of the release, in the message of its tag, give the old form, the
  new form and what a site changes: `git for-each-ref --format='%(contents)' refs/tags/shape/v0.5.0`
  prints them in a clone of this repository.
- **A release of the shared module can reach every package.** CUE takes one `v0` of it for a whole site,
  the highest that any package asks for. So raise the packages of a site together. A
  [meta-package](#use-a-whole-layer) names versions that were tested together.
- **A site changes only when someone raises a version.** A released version never changes.
- **From `v1` on, a break is a new major version,** which is a module of its own. Packages move to it one
  by one, so a site can have both. That needs a `holos` later than v0.111.0. An older
  `holos module check` refuses the site, and every version refuses two major versions of any other
  module.

v0.3.0 of the shared module took these forms away:

| Before | Now |
| --- | --- |
| `patches: Deployment: "ns/name": {...}` | `patches: "apps/v1/Deployment": "ns/name": {...}` |
| `annotationsFor: Deployment: "ns/name": key: "value"` | `constraints: "apps/v1/Deployment": "ns/name": metadata: annotations: key: "value"` |
| `annotationsFor` that replaces an annotation of the package | `patches` |
| `parts: resources: Deployment: ...`, in a package | `parts: resources: "apps/v1/Deployment": ...` |

These rules hold for every version:

- **The names `needs`, `argoCD` and `platform` are reserved for packages.** A package can add a field
  with such a name to its `#Component`, so the module never defines one.
- **Every boolean is `false` by default,** as the zero value in Go is. So the name of a field says
  what `true` turns on, such as `noSlice`.
- **No task of the shape has a name that starts with `caller-`,** so a caller's names are free.
- **The [two keys](#select-an-object) are those of a [policy](#policy)** of holos v1beta1.

Two tests compare the module with its newest release on Quay.io, in each pull request and before
each release of the module. In `v0` they ask for a record of each change that they find:

- `TestReleaseInterface` goes through the fields. It finds one that is gone, that a caller has to
  set now or that takes less, and another default. It also finds some changes that would work, such
  as a higher limit or a pattern that takes more names. It does not see a rule inside an expression,
  such as an `if` or an `error()` for one value, so put such a change in the notes yourself. From
  `v1` on it refuses what it finds.
- `TestReleaseOutput` renders every component in `packages/` with both: with its defaults,
  annotations, patches, `noSlice` and a caller. It does not render a meta-package, whose components
  have their own turn. Packages in other repositories need
  such a test there.

Write the record, and read it in the pull request. A file that has only another name shows as one line:

```bash
go test ./convert -run TestRelease -update
```

It writes `interface-since-<version>.txt` and `output-since-<version>.diff` in `convert/testdata/`, and
the tests then refuse any other difference. A file has the version of the release that it compares
with, so it has no use after the next release. Remove it then. Make that release soon, since until then
a change of a package can change the record too.

Both tests fail when they find no release, so they never pass without a comparison.

### The new name of the shared shape

Until v0.4.0 the shared module had the name `package`. It is `packages.holos.run/shape` from v0.5.0 on, and
`package` gets no more releases. Only the name changed: v0.5.0 is v0.4.0 of `package`, and every
package renders the same objects with it. There is no alias, so a site changes all of these
together:

| Before | Now |
| --- | --- |
| `import "packages.holos.run/package:shape"` | `import "packages.holos.run/shape"` |
| a line for `packages.holos.run/package` in `cue.mod/holos.keys` | a line for `packages.holos.run/shape`, with [the same key](#verify-a-package) |

**Raise all packages of the site in one change,** those of a meta-package too. A package from before the new
name still imports `package`. When a site keeps one, nothing asks for v0.4.0 of `package` any more, and
CUE can fall back to an older version of it, which does not render. Then run `cue mod tidy`, which
takes `package` out of `cue.mod/module.cue`. When it stays there, a package of the site is still too old.

## Change a meta-package

A person also writes a meta-package. Its `cue.mod/module.cue` says what it supports
in a `custom` block, which CUE ignores and `holos module check` reads:

- `deps` has the lowest version of each package that it accepts.
- `upstream`, or `package` for one that has no upstream, is the range of versions
  that it supports. A version outside it fails the check of a site.
- `tested` has the version and the digest that ran together. Any other version in
  the range is a warning in a site.

[The shared module](#the-shared-shape), `packages.holos.run/shape@v0`, is one of them, since each
component imports it. `cue mod tidy` adds it to `deps`. Write it into `tested` too, with the version
and the digest. Without that, `holos module check` stops its release.

`holospkg check` renders a meta-package with its `#Example`, which sets what only a
site knows. It looks for the components in `config.components`, or in `components`
beside a `config` that has another shape. It takes a package from this repository when the content has the tested
digest, and otherwise from the registry in `CUE_REGISTRY`. So one pull request can
change a package and the meta-package that needs it, before either is released.

To raise packages that are released, such as Istio's four, let `holos` test them and
write the versions and digests. Use the `holos` that the README of
[holos-run/shoal](https://github.com/holos-run/shoal) installs, and a clone of that
repository beside this one:

```shell
cd packages/network-istio
holos module outdated
holos module update --site ../../../shoal istio-base istiod istio-cni ztunnel
```

`update` renders a copy of Shoal with the packages and with the meta-package as it is
in your clone, and runs `test/cluster.sh` there, in about five minutes. Only when the
test passed, it changes `cue.mod/module.cue`, and nothing else. It never changes a
range. When it warns that a version is outside one, widen the range by hand, or the
release fails. `holos module why coredns` lists the ranges that a package has.

To test a candidate that is not released, publish it to a registry of your own, as described
[below](#release-a-package), which also prints the digest for `tested`. Then render a
copy of [holos-run/shoal](https://github.com/holos-run/shoal) that uses it, and give
the result to `test/cluster.sh` there. Release a meta-package only after that test
passes, and after the packages that it pulls in.

Set a default with a parameter, `annotations` or `constraints`, and never with
`patches`: a patch starts Kustomize for every site, which changes the files. A constraint has
to be a default, such as `string | *"-10"`, and each struct in it open, so that a site can set
another value and add a constraint of its own:

```cue
constraints: "apps/v1/Deployment": "kube-system/hubble-relay": {metadata: {annotations: {(_wave): string | *"-10", ...}, ...}, ...}
```

`holospkg check` refuses any other.

`network-cilium` and `network-istio` both set the wave of a shared component. Change
such a default in both, and release each as a new minor version: with two different
defaults, CUE picks none and the render stops.

## Verify a package

Holos signs each release with a key of its own, and that key signs no commercial
software. The public key is
[`signing-keys/holos-foundation.pub`](signing-keys/holos-foundation.pub). Get it
from [holos.run](https://holos.run/security/#foundation-packages), and compare
its SHA-256:

```text
b7556864d2726c452ed5943828d5d5b959b92cb71efbd03f85d514cfc009fba7
```

With [cosign](https://github.com/sigstore/cosign/releases) 3.1.7 or later:

```shell
cosign verify --key holos-foundation.pub --rekor-threshold=0 \
  -a module=packages.holos.run/coredns@v0 -a version=v0.1.0 \
  quay.io/holos-run/packages.holos.run/coredns:v0.1.0
```

Always give the module and the version. The version of a CUE module is only a tag,
so without them an old signed package could pass as a newer one.

`--rekor-threshold=0` is there because no signature is in a public transparency
log. cosign warns about it. The key is the whole of the trust.

**The signature covers the files of that one module.** A package made from the
[shared shape](#the-shared-shape) imports `packages.holos.run/shape`, so its signature covers the
package's own objects and parameters, and the lowest version of the shared module that it accepts.
It does not cover the code of the shared module, which makes the tasks and applies annotations and
patches. That module has a signature of its own, by the key on this page. So check both:

- `holos module check` verifies every signed module that a site uses, the shared module included, and
  `cue.mod/holos.sum` gets a line for each.
- CUE picks one version of the shared module for all packages of a site, the highest that any asks
  for. Its version in the site's `cue.mod/module.cue` and `cue.mod/holos.sum` says which one.
- Whoever has this key can change what every package that imports the shared module renders, also a
  package that another key signs, once a site takes the new version. A new version reaches no site
  by itself.
- A site that trusts this key for `packages.holos.run/...` in `cue.mod/holos.keys` trusts the shared
  module already. A site that names single packages there, or trusts this key for none, needs one more
  line as soon as it uses a package that imports the shared module:

  ```shell
  echo "packages.holos.run/shape $(grep -v -e '---' holos-foundation.pub | tr -d '\n')" >> cue.mod/holos.keys
  ```

The signature is an OCI referrer of the package, so `cue mod mirror` copies it to
your own registry. There, verify the same way with your registry's address. The
registry has to support the referrers of OCI 1.1.

## Release a package

A tag `<package>/vX.Y.Z` on `main` releases one package, such as
`coredns/v0.1.0`. The version is the package's own and not upstream's. Only the
maintainer can make a tag, and nobody can move or delete one. A released version
never changes: to fix one, release the next.

```shell
git fetch origin && git tag -s coredns/v0.1.0 -m "coredns v0.1.0" origin/main && git push origin coredns/v0.1.0
```

The workflow [`release`](.github/workflows/release.yml) has two jobs:

1. **`publish`** refuses a tag that is not on `main`. For a package with dependencies,
   `holos module check` verifies that Holos signed all of them, and that a meta-package
   pulls in what it tested. For the shared module, the tests of
   [What may change in v0](#what-may-change-in-v0) run again. Then `holospkg publish` checks and renders the package, and
   pushes it to Quay.io. It never replaces a version.
2. **`sign`** runs on another machine, with cosign and the key and none of the code
   of the first job. It signs the digest together with the module path and the
   version, and verifies the result.

Push one tag at a time: GitHub starts no workflow when more than three tags arrive
together, and a tag can't be pushed again.

When a job fails for a passing reason, such as the network, run the failed jobs
again.

**Before the first release of a package,** the maintainer makes the repository
`holos-run/packages.holos.run/<package>` on Quay.io by hand, as a public one. The robot
account can write to it. Without that, the release makes a private repository and fails in its
last step, after the package is published and signed. Then the maintainer makes it public in the
settings of the repository that the error links to, and runs the failed job again. That step
verifies the package without a login, as a customer does.

To try both steps on a laptop, use a registry and a key of your own:

```shell
export CUE_REGISTRY=packages.holos.run=quay.io/holos-run,packages.holos.run/coredns=localhost:5000/test+insecure REGISTRY=localhost:5000/test
go run ./cmd/holospkg publish -package packages/coredns -version v0.1.0
release/cosign.sh sign packages.holos.run/coredns v0.1.0 <digest>
```

Give the script the file with your public key in `PUBLIC_KEY`, and the private key
and its password in `COSIGN_KEY` and `COSIGN_PASSWORD`.

### The environment `release`

The key and the login of the registry are secrets of the GitHub environment
`release`, which only a tag `<package>/v*` can use. They are not repository
secrets, since a workflow on any branch could read those. The check that a tag is
on `main` stops a mistake. Whoever can make a tag could leave it out, so what
protects the key is that only the maintainer can.

| Secret | What it is |
| --- | --- |
| `FOUNDATION_COSIGN_KEY` | the private key, encrypted with its password |
| `FOUNDATION_COSIGN_PASSWORD` | the password of the key |
| `QUAY_USERNAME` | the name of the Quay.io robot account that only releases use |
| `QUAY_TOKEN` | the token of the robot account |

GitHub never shows a secret again. Holos keeps an encrypted backup of the key
outside GitHub.

## License

[Apache-2.0](LICENSE). A package that is made from an upstream project keeps
that project's license too, in `upstream/LICENSE`.
