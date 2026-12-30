// Package ingress_gateway is the way into a cluster: one Gateway of Istio in the namespace
// istio-ingress, with the certificates of its names, and rules for what some clients reach.
// istiod makes the Deployment, the Service ingress-istio and the ServiceAccount ingress-gateway.
//
// It needs the packages gateway-api, istiod and cert-manager.
package ingress_gateway

import (
	"encoding/yaml"
	"net"
	"strings"
)

// #Config has the parameters of the package. The value that a comment names applies
// when nothing sets the parameter.
#Config: {
	// Default: "ingress-gateway". It names the component, and none of the objects.
	name?: string

	// listeners has the names that the Gateway answers on port 443, by the name of the listener.
	// Each has a certificate of its own.
	listeners!: [=~"^[a-z0-9]([-a-z0-9]*[a-z0-9])?$" & strings.MaxRunes(57)]: {
		// hostname is a DNS name, such as "*.example.com". A wildcard stands for one label in the
		// certificate.
		hostname!: net.FQDN | =~"^\\*\\.[a-z0-9]"
		// namespaceLabels select the namespaces whose routes the listener takes. Whoever can set
		// them can answer on its names. Default: {"holos.run/ingress": "platform"}
		namespaceLabels?: {[string]: string}
	}

	// replicas is the number of pods. Default: 1
	replicas?: int & >=0

	// service is the Service ingress-istio, which has port 443.
	service: {
		// With LoadBalancer, the cluster gives it an address outside. Default: "ClusterIP"
		type?: "ClusterIP" | "LoadBalancer"
		// address is the one that a LoadBalancer asks for.
		address?: net.IP & string
		// Local keeps the address of the client, and needs a network that sends connections only
		// to nodes with a pod.
		externalTrafficPolicy?: "Cluster" | "Local"
	}

	// proxyProtocol opens a second port for a load balancer in front of the gateway, such as haproxy,
	// that starts each connection with the PROXY protocol header. The header has the address
	// of the client. Without it, there is no such port.
	//
	// The load balancer connects to the pods themselves. The headless Service gateway-pods
	// gives their addresses.
	proxyProtocol?: {
		// from has the address ranges of the load balancer. A NetworkPolicy closes the port to all
		// others, since they could name any client in the header.
		from!: [_#CIDR, ..._#CIDR]
		// Default: 8443
		port?: int & >0 & <65536 & !=443 & !=15020 & !=15021
	}

	// restricted has the clients that reach only some paths, by a name for them, such as a
	// service whose customers share its addresses. Everybody else reaches every path.
	restricted: [string]: {
		addresses!: [_#CIDR, ..._#CIDR]
		// hosts has what they reach. Everything else gives them 403.
		hosts!: [net.FQDN]: {
			// A path is exact, or starts or ends with *, such as "/upload/*".
			paths!: [_#Path, ..._#Path]
			// Default: every method
			methods?: [string, ...string]
		}
	}

	// Set one of issuerRef and letsEncrypt.

	// issuerRef is the issuer of the certificates, such as the ClusterIssuer cluster-ca.
	issuerRef?: {
		kind!: "Issuer" | "ClusterIssuer"
		name!: string
		// Default: "cert-manager.io"
		group?: string
	}

	// letsEncrypt makes an Issuer in the namespace istio-ingress, which gets the certificates from
	// Let's Encrypt. It proves the names with DNS records at Cloudflare, so Let's Encrypt does not
	// have to reach the gateway.
	letsEncrypt?: {
		// staging uses the server for tests, whose certificates no browser trusts. Its limits are
		// higher, so start with it. Default: false
		staging?: bool
		// email is for Let's Encrypt. Default: none
		email?: string
		// cloudflareToken is the key of a Secret in the namespace istio-ingress, which the site
		// makes. The token needs the permissions Zone, Zone, Read and Zone, DNS, Edit.
		cloudflareToken!: {name!: string, key!: string}
	}
}

_#CIDR: net.IPCIDR & string
_#Path: =~"^/[^*]*\\*?$" | =~"^\\*[^*]+$"

#Component: {
	_name: [if _config.name != _|_ {_config.name}, "ingress-gateway"][0]
	_config: _

	let Service = _config.service
	let ServiceType = [if Service.type != _|_ {Service.type}, "ClusterIP"][0]
	let Proxy = _config.proxyProtocol
	let ProxyPort = [if Proxy.port != _|_ {Proxy.port}, 8443][0]
	let Issuer = [
		if _config.issuerRef != _|_ && _config.letsEncrypt != _|_ {error("config: set issuerRef or letsEncrypt, and not both")},
		if _config.issuerRef != _|_ {_config.issuerRef},
		if _config.letsEncrypt != _|_ {
			kind: "Issuer"
			// Another name for each server, so that a change of the server issues the certificates again.
			name: [if _config.letsEncrypt.staging != _|_ if _config.letsEncrypt.staging {"letsencrypt-staging"}, "letsencrypt"][0]
		},
		// Not error(), which would stop the package itself, whose config has neither.
		{kind: string, name: string, "config: set issuerRef or letsEncrypt"!: _},
	][0]

	let Target = {
		group: "gateway.networking.k8s.io"
		kind:  "Gateway"
		name:  "ingress"
	}
	let Pods = {"gateway.networking.k8s.io/gateway-name": "ingress"}

	_resources: {
		// It is not in the ambient mesh, since the gateway is a proxy of the mesh itself.
		"v1/Namespace": "istio-ingress": {
			apiVersion: "v1"
			kind:       "Namespace"
			metadata: name: "istio-ingress"
		}

		"gateway.networking.k8s.io/v1/Gateway": "istio-ingress/ingress": {
			apiVersion: "gateway.networking.k8s.io/v1"
			kind:       "Gateway"
			metadata: {
				name:      "ingress"
				namespace: "istio-ingress"
				annotations: {
					"gateway.istio.io/service-account": "ingress-gateway"
					"networking.istio.io/service-type": ServiceType
				}
			}
			spec: {
				gatewayClassName: "istio"
				if Service.address != _|_ {
					addresses: [{type: "IPAddress", value: Service.address}]
				}
				infrastructure: parametersRef: {
					group: ""
					kind:  "ConfigMap"
					name:  "ingress"
				}
				listeners: [
					for P in [
						{port: 443, suffix: ""},
						if Proxy != _|_ {port: ProxyPort, suffix: "-proxy"},
					]
					for Name, L in _config.listeners {
						name:     Name + P.suffix
						hostname: L.hostname
						port:     P.port
						protocol: "HTTPS"
						tls: {
							mode: "Terminate"
							certificateRefs: [{kind: "Secret", name: "ingress-\(Name)-tls"}]
						}
						allowedRoutes: namespaces: {
							from: "Selector"
							selector: matchLabels: [if L.namespaceLabels != _|_ {L.namespaceLabels}, {"holos.run/ingress": "platform"}][0]
						}
					},
				]
			}
		}

		// istiod merges these into the Deployment and the Service that it makes.
		"v1/ConfigMap": "istio-ingress/ingress": {
			apiVersion: "v1"
			kind:       "ConfigMap"
			metadata: {
				name:      "ingress"
				namespace: "istio-ingress"
			}
			data: deployment: yaml.Marshal({
				spec: {
					// istiod sets no replicas of its own, and puts back only what it sets.
					replicas: [if _config.replicas != _|_ {_config.replicas}, 1][0]
					// A pod that stops goes on for this time, in which its clients find another one.
					// Kubernetes gives it 30 seconds in all.
					template: metadata: annotations: "proxy.istio.io/config": yaml.Marshal({terminationDrainDuration: "20s"})
				}
			})
			if Service.externalTrafficPolicy != _|_ {
				data: service: yaml.Marshal({spec: externalTrafficPolicy: Service.externalTrafficPolicy})
			}
		}

		// One for each listener. A browser uses a connection for every name of its certificate, and
		// a listener answers 404 for the names of another one.
		"cert-manager.io/v1/Certificate": {
			for Name, L in _config.listeners {
				"istio-ingress/ingress-\(Name)": {
					apiVersion: "cert-manager.io/v1"
					kind:       "Certificate"
					metadata: {
						name:      "ingress-\(Name)"
						namespace: "istio-ingress"
					}
					spec: {
						secretName: "ingress-\(Name)-tls"
						dnsNames: [L.hostname]
						privateKey: {
							algorithm:      "ECDSA"
							size:           384
							rotationPolicy: "Always"
						}
						issuerRef: {
							group: [if Issuer.group != _|_ {Issuer.group}, "cert-manager.io"][0]
							kind: Issuer.kind
							name: Issuer.name
						}
					}
				}
			}
		}

		if _config.letsEncrypt != _|_ {
			"cert-manager.io/v1/Issuer": "istio-ingress/\(Issuer.name)": {
				apiVersion: "cert-manager.io/v1"
				kind:       "Issuer"
				metadata: {
					name:      Issuer.name
					namespace: "istio-ingress"
				}
				spec: acme: {
					server: {
						"letsencrypt":         "https://acme-v02.api.letsencrypt.org/directory"
						"letsencrypt-staging": "https://acme-staging-v02.api.letsencrypt.org/directory"
					}[Issuer.name]
					if _config.letsEncrypt.email != _|_ {email: _config.letsEncrypt.email}

					// cert-manager makes the key of the account.
					privateKeySecretRef: name: "\(Issuer.name)-account"
					solvers: [{dns01: cloudflare: apiTokenSecretRef: _config.letsEncrypt.cloudflareToken}]
				}
			}
		}

		if len(_config.restricted) > 0 {
			// It allows, so what no rule names is refused.
			"security.istio.io/v1/AuthorizationPolicy": "istio-ingress/ingress-restricted": {
				apiVersion: "security.istio.io/v1"
				kind:       "AuthorizationPolicy"
				metadata: {
					name:      "ingress-restricted"
					namespace: "istio-ingress"
				}
				spec: {
					targetRefs: [Target]
					action: "ALLOW"
					rules: [
						// Without the address of the client, everybody would be somebody else.
						if Proxy == _|_ && (ServiceType == "ClusterIP" || (*Service.externalTrafficPolicy | "Cluster") != "Local") {
							error("config: restricted needs the address of the client: set proxyProtocol, or service: {type: \"LoadBalancer\", externalTrafficPolicy: \"Local\"}")
						},
						{from: [{source: notRemoteIpBlocks: [for R in _config.restricted for A in R.addresses {A}]}]},
						for R in _config.restricted {
							from: [{source: remoteIpBlocks: R.addresses}]
							to: [for Host, H in R.hosts {
								operation: {
									// A client may name the port.
									hosts: [Host, "\(Host):*"]
									paths: H.paths
									if H.methods != _|_ {methods: H.methods}
								}
							}]
						},
					]
				}
			}
		}

		if Proxy != _|_ {
			"v1/Service": "istio-ingress/gateway-pods": {
				apiVersion: "v1"
				kind:       "Service"
				metadata: {
					name:      "gateway-pods"
					namespace: "istio-ingress"
				}
				spec: {
					clusterIP: "None"
					selector:  Pods
					ports: [{name: "tls-proxy", port: ProxyPort}]
				}
			}

			// Istio's own setting for the PROXY protocol is for all ports of a gateway, and
			// clients in the cluster do not send the header.
			"networking.istio.io/v1alpha3/EnvoyFilter": "istio-ingress/ingress-proxy-protocol": {
				apiVersion: "networking.istio.io/v1alpha3"
				kind:       "EnvoyFilter"
				metadata: {
					name:      "ingress-proxy-protocol"
					namespace: "istio-ingress"
				}
				spec: {
					targetRefs: [Target]
					configPatches: [{
						applyTo: "LISTENER_FILTER"
						match: {
							context: "GATEWAY"
							listener: portNumber: ProxyPort
						}
						patch: {
							operation: "INSERT_FIRST"
							value: {
								name: "envoy.filters.listener.proxy_protocol"
								typed_config: "@type": "type.googleapis.com/envoy.extensions.filters.listener.proxy_protocol.v3.ProxyProtocol"
							}
						}
					}]
				}
			}

			"networking.k8s.io/v1/NetworkPolicy": "istio-ingress/ingress": {
				apiVersion: "networking.k8s.io/v1"
				kind:       "NetworkPolicy"
				metadata: {
					name:      "ingress"
					namespace: "istio-ingress"
				}
				spec: {
					podSelector: matchLabels: Pods
					policyTypes: ["Ingress"]
					ingress: [{
						// 15020 has the metrics and 15021 the health check.
						ports: [for P in [443, 15020, 15021] {port: P}]
					}, {
						from: [for A in Proxy.from {ipBlock: cidr: A}]
						ports: [{port: ProxyPort}]
					}]
				}
			}
		}
	}
}

// #Example is a config that renders, for the checks of this repository.
#Example: #Config & {
	listeners: {
		https: hostname: "*.example.com"
		sites: hostname: "*.sites.example.com"
	}
	proxyProtocol: from: ["192.0.2.10/32"]
	restricted: connectors: {
		addresses: ["198.51.100.0/24"]
		hosts: {
			"api.example.com": paths: ["/mcp"]
			"upload.example.com": {
				paths: ["/upload/*"]
				methods: ["POST"]
			}
		}
	}
	letsEncrypt: cloudflareToken: {name: "cloudflare", key: "token"}
}
