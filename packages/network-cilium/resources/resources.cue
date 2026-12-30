// Package resources has the objects of Cilium that a site configures: the
// addresses that Services get, how the network learns them, and a policy for Istio.
//
// Cilium registers the types of these objects when it starts, and its own package has no
// CRDs. So they need a later sync wave than the package cilium, and each has the
// annotation that skips the dry run of Argo CD while its type is missing.
package resources

// #Config has the parameters of the package. The value that a comment names applies
// when nothing sets the parameter.
#Config: {
	// Default: "cilium-resources". It names the component.
	name?: string

	// loadBalancerIPPools has the address ranges of LoadBalancer Services, by name.
	// Default: none.
	//
	// A Service gets an address of any pool that selects it. Cilium turns off a pool
	// that overlaps an older one.
	loadBalancerIPPools: [string]: {
		// blocks has the ranges, each with a first and a last address, or a cidr.
		blocks: [_#Block, ..._#Block]
		// Default: every Service. Cilium adds the labels
		// io.kubernetes.service.namespace and io.kubernetes.service.name.
		serviceSelector?: _#Selector
	}

	// l2AnnouncementPolicies says which nodes answer ARP for the addresses, by name.
	// Default: none.
	//
	// They do nothing without the option l2Announcements of the package cilium.
	l2AnnouncementPolicies: [string]: {
		// interfaces has regular expressions for the names of the network interfaces, such as
		// ^eth0$. Default: every interface that Cilium uses.
		interfaces?: [string, ...string]
		// Default: the nodes without the label
		// node.kubernetes.io/exclude-from-external-load-balancers, which leaves out the
		// control plane.
		nodeSelector?: _#Selector
		// Default: every Service.
		serviceSelector?: _#Selector
		// Default: true
		loadBalancerIPs?: bool
		// Default: false
		externalIPs?: bool
	}

	// ambientHostProbes lets the health checks of the kubelet reach the pods of Istio's
	// ambient mesh, also under a NetworkPolicy that lets nothing else in. Default: true.
	ambientHostProbes?: bool
}

_#Block: {start!: string, stop!: string} | {cidr!: string}

_#Selector: {
	matchLabels?: [string]: string
	matchExpressions?: [...{
		key!:      string
		operator!: "In" | "NotIn" | "Exists" | "DoesNotExist"
		values?: [...string]
	}]
}

#Component: {
	_name: [if _config.name != _|_ {_config.name}, "cilium-resources"][0]
	_config: _
	_resources: {
		if len(_config.loadBalancerIPPools) > 0 {
			"cilium.io/v2/CiliumLoadBalancerIPPool": {
				for Name, P in _config.loadBalancerIPPools {
					(Name): {
						apiVersion: "cilium.io/v2"
						kind:       "CiliumLoadBalancerIPPool"
						metadata: {name: Name, annotations: _skipDryRun}
						spec: {
							blocks: P.blocks
							if P.serviceSelector != _|_ {serviceSelector: P.serviceSelector}
						}
					}
				}
			}
		}
		if len(_config.l2AnnouncementPolicies) > 0 {
			"cilium.io/v2alpha1/CiliumL2AnnouncementPolicy": {
				for Name, P in _config.l2AnnouncementPolicies {
					(Name): {
						apiVersion: "cilium.io/v2alpha1"
						kind:       "CiliumL2AnnouncementPolicy"
						metadata: {name: Name, annotations: _skipDryRun}
						spec: {
							if P.interfaces != _|_ {interfaces: P.interfaces}
							nodeSelector: [if P.nodeSelector != _|_ {P.nodeSelector}, {
								matchExpressions: [{
									key:      "node.kubernetes.io/exclude-from-external-load-balancers"
									operator: "DoesNotExist"
								}]
							}][0]
							if P.serviceSelector != _|_ {serviceSelector: P.serviceSelector}
							loadBalancerIPs: [if P.loadBalancerIPs != _|_ {P.loadBalancerIPs}, true][0]
							externalIPs: [if P.externalIPs != _|_ {P.externalIPs}, false][0]
						}
					}
				}
			}
		}
		if [if _config.ambientHostProbes != _|_ {_config.ambientHostProbes}, true][0] {
			// ztunnel gives the kubelet's probes this source address, which Cilium does not
			// know as the node. Both false below: this policy only adds a permission.
			// https://istio.io/latest/docs/ambient/install/platform-prerequisites/#cilium
			"cilium.io/v2/CiliumClusterwideNetworkPolicy": "allow-ambient-hostprobes": {
				apiVersion: "cilium.io/v2"
				kind:       "CiliumClusterwideNetworkPolicy"
				metadata: {name: "allow-ambient-hostprobes", annotations: _skipDryRun}
				spec: {
					description: "Allows SNAT-ed kubelet health check probes into ambient pods"
					enableDefaultDeny: {
						egress:  false
						ingress: false
					}
					endpointSelector: {}
					ingress: [{fromCIDR: ["169.254.7.127/32"]}]
				}
			}
		}
	}
}

// Argo CD can't do a dry run of an object before Cilium has registered its type.
let _skipDryRun = {"argocd.argoproj.io/sync-options": "SkipDryRunOnMissingResource=true"}

// #Example is a config that renders, for the checks of this repository.
#Example: #Config & {
	loadBalancerIPPools: default: blocks: [{start: "192.0.2.10", stop: "192.0.2.19"}]
	l2AnnouncementPolicies: default: interfaces: ["^eth0$"]
}
