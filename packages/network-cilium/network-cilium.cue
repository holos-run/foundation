// Package network_cilium is a cluster's network with Cilium, and the components
// that Cilium shares with other packages. cue.mod/module.cue has the versions that
// were tested together.
package network_cilium

import (
	"packages.holos.run/cert-manager/crds"
	"packages.holos.run/cert-manager:cert_manager"
	"packages.holos.run/cilium"
	"packages.holos.run/cluster-ca:cluster_ca"
	"packages.holos.run/coredns"
	"packages.holos.run/gateway-api:gateway_api"
	"packages.holos.run/network-cilium/resources"
)

// #Config has each component by its name. A component is the #Component of its
// package, so it takes every field of it, such as config, constraints and patches.
//
// Every value here is a default, so a site can set another one. Cilium's
// k8sServiceHost has no default, since only the site knows it.
#Config: components: {
	"cert-manager": cert_manager.#Component & {annotations: (_wave): string | *"-20"}
	"cert-manager-crds": crds.#Component & {annotations: (_wave): string | *"-40"}
	"cilium": cilium.#Component & {
		annotations: (_wave): string | *"-30"
		// Hubble's certificates and the relay that uses them wait for cluster-ca.
		// In Cilium's own wave they would stop a sync, since cluster-ca waits for
		// cert-manager, and cert-manager waits for the network.
		constraints: {
			"cert-manager.io/v1/Certificate": "kube-system/hubble-relay-client-certs": _late
			"cert-manager.io/v1/Certificate": "kube-system/hubble-server-certs":       _late
			"apps/v1/Deployment": "kube-system/hubble-relay":                          _late
		}
	}
	// Cilium registers the types of these when it starts, so they come after it.
	"cilium-resources": resources.#Component & {annotations: (_wave): string | *"-20"}
	"cluster-ca": cluster_ca.#Component & {annotations: (_wave): string | *"-10"}
	"coredns": coredns.#Component & {annotations: (_wave): string | *"-30"}
	"gateway-api": gateway_api.#Component & {annotations: (_wave): string | *"-40"}
}

// Holos does not order the installation. The sync waves of Argo CD say how the
// components relate. All of them are below 0, the wave of an object without one.
let _wave = "argocd.argoproj.io/sync-wave"

// Each struct is open, so that a site can add constraints of its own.
let _late = {metadata: {annotations: {(_wave): string | *"-10", ...}, ...}, ...}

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

// #Example is a config that renders, for the checks of this repository.
#Example: #Config & {components: {
	cilium: config: values: k8sServiceHost: "api.example.com"
	"cilium-resources": config: resources.#Example
}}
