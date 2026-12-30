// Package network_istio is an ambient mesh with Istio, and the components that Istio
// shares with other packages. cue.mod/module.cue has the versions that were tested
// together.
package network_istio

import (
	"packages.holos.run/cert-manager/crds"
	"packages.holos.run/cert-manager:cert_manager"
	"packages.holos.run/cluster-ca:cluster_ca"
	"packages.holos.run/coredns"
	"packages.holos.run/gateway-api:gateway_api"
	"packages.holos.run/istio-base:istio_base"
	"packages.holos.run/istio-cni:istio_cni"
	"packages.holos.run/istiod"
	"packages.holos.run/ztunnel"
)

// #Config has each component by its name. A component is the #Component of its
// package, so it takes every field of it, such as config, annotationsFor and patches.
//
// Every value here is a default, so a site can set another one.
#Config: components: {
	"cert-manager": cert_manager.#Component & {annotations: (_wave): string | *"-20"}
	"cert-manager-crds": crds.#Component & {annotations: (_wave): string | *"-40"}
	"cluster-ca": cluster_ca.#Component & {annotations: (_wave): string | *"-10"}
	"coredns": coredns.#Component & {annotations: (_wave): string | *"-30"}
	"gateway-api": gateway_api.#Component & {annotations: (_wave): string | *"-40"}
	"istio-base": istio_base.#Component & {annotations: (_wave): string | *"-40"}
	"istio-cni": istio_cni.#Component & {annotations: (_wave): string | *"-10"}
	"istiod": istiod.#Component & {annotations: (_wave): string | *"-10"}
	"ztunnel": ztunnel.#Component & {annotations: (_wave): string | *"-10"}
}

// Holos does not order the installation. The sync waves of Argo CD say how the
// components relate. All of them are below 0, the wave of an object without one.
let _wave = "argocd.argoproj.io/sync-wave"

// #MetaPackage is the package as a function: config goes in, and taskSets comes
// out, with the TaskSet of each component by its name.
#MetaPackage: {
	config: #Config
	config: components: [string]: "buildContext": buildContext

	// buildContext is what holos gives to a component in the tag
	// holos_build_context. Only a component with patches needs it.
	buildContext: {...}

	taskSets: {for Name, C in config.components {(Name): C.taskSet}}
}
