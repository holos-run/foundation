// Package ingress_gateway is the way into a cluster: one Gateway of Istio in the namespace
// istio-ingress, with the certificates of its names, and rules for what some clients reach.
// istiod makes the Deployment, the Service ingress-istio and the ServiceAccount ingress-gateway.
//
// It needs the packages gateway-api, istiod and cert-manager. With webhooks, it also has a way
// for the calls of the API server to the webhooks of the cluster.
package ingress_gateway

import (
	"encoding/yaml"
	"list"
	"net"
	"strings"
)

// #Config has the parameters of the package. The value that a comment names applies
// when nothing sets the parameter.
#Config: {
	// Default: "ingress-gateway". It names the component, and none of the objects.
	name?: string

	// listeners has the names that the Gateway answers on port 443, by the name of the listener.
	// Each has a certificate of its own, except one with passthrough.
	listeners!: [=~"^[a-z0-9]([-a-z0-9]*[a-z0-9])?$" & strings.MaxRunes(57)]: {
		// hostname is a DNS name, such as "*.example.com". A wildcard stands for one label in the
		// certificate.
		hostname!: net.FQDN | =~"^\\*\\.[a-z0-9]"
		// namespaceLabels select the namespaces whose routes the listener takes. Whoever can set
		// them can answer on its names. Default: {"holos.run/ingress": "platform"}
		namespaceLabels?: {[string]: string}
		// passthrough leaves the TLS to the Service behind the gateway, which a TLSRoute names, so the
		// gateway sees nothing of a request. A client in restricted does not reach it. Default: false
		passthrough?: bool
	}

	// replicas is the number of pods. Default: 1
	replicas?: int & >=0

	// service is the Service ingress-istio, which has port 443. With webhooks, a LoadBalancer is
	// the Service ingress-public.
	service: {
		// With LoadBalancer, the cluster gives it an address outside. The other fields are for
		// that type. Default: "ClusterIP"
		type?: "ClusterIP" | "LoadBalancer"
		_#LoadBalancer
	}

	// webhooks lets the gateway take the calls of a control plane that can't reach the pods, such
	// as that of Amazon EKS. It opens port 9443, which sends each connection to a webhook by the
	// name in TLS. TLS ends at the webhook. Without it, there is no such port.
	//
	// The gateway then has a Service of type LoadBalancer for each port, so that nobody reaches a
	// webhook at the address for port 443: ingress-public, when service has that type, and
	// ingress-webhooks. ingress-istio is a ClusterIP with both ports.
	webhooks?: {
		// servers has the Services of the webhooks. Each gets a TLSRoute of the same name in its
		// namespace, and no other namespace can attach one.
		servers!: [=~"^[a-z0-9]([-a-z0-9]*[a-z0-9])?$" & strings.MaxRunes(63)]: {
			// hostname is the host in the URL of the webhook.
			hostname!:  net.FQDN & !~"^[0-9.]+$"
			namespace!: string
			service!:   string
			// Default: 443
			port?: int & >0 & <65536
		}
		// service is the Service ingress-webhooks. Give it an address that only the control plane
		// reaches, since a webhook does not ask who calls it. The default load balancer of a cloud
		// can be on the internet, so set a class, annotations or an address.
		service: _#LoadBalancer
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

	// allowed has the address ranges of the clients that reach the gateway. Everybody else gets 403, or
	// a closed connection from a listener with passthrough. Name the pods too, when they use its
	// names. The port of webhooks stays open to all. Default: everybody
	allowed?: [_#CIDR, ..._#CIDR]

	// traceRefusals gives each request that the gateway refuses an ID, in the header x-request-id and
	// in the text of the 403. The gateway logs the ID with the address of the client. It logs a refused
	// connection to a listener with passthrough too, which has no ID. Default: false
	traceRefusals?: bool

	// restricted has the clients that reach only some paths, by a name for them, such as a
	// service whose customers share its addresses. They don't need to be in allowed, and a range
	// that is in both stays restricted. Everybody else reaches every path, or those in allowed.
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

// _#LoadBalancer has the settings of one load balancer.
_#LoadBalancer: {
	// address is the one that it asks for. Some clouds take it from an annotation alone.
	address?: net.IP & string
	// class names the controller that makes it. Default: the one of the cluster
	class?: string & !=""
	annotations?: {[string]: string}
	// nodePort is the port on each node. Default: the cluster picks one
	nodePort?: int & >0 & <65536
	// Local keeps the address of the client, and needs a network that sends connections only
	// to nodes with a pod.
	externalTrafficPolicy?: "Cluster" | "Local"
}

// _#Refused is a filter of Envoy for what an AuthorizationPolicy refused.
_#Refused: {
	attribute!: string
	filter: extension_filter: {
		name: "envoy.access_loggers.extension_filters.cel"
		typed_config: {
			"@type":    "type.googleapis.com/envoy.extensions.access_loggers.filters.cel.v3.ExpressionFilter"
			expression: "\(attribute).startsWith(\"rbac_access_denied\")"
		}
	}
}

// _#RefusalLog writes one line of JSON for each refusal, in which a client can't forge another line.
_#RefusalLog: {
	attribute!: string
	fields!: {[string]: string}
	log: {
		name: "envoy.access_loggers.file"
		filter: (_#Refused & {"attribute": attribute}).filter
		typed_config: {
			"@type": "type.googleapis.com/envoy.extensions.access_loggers.file.v3.FileAccessLog"
			path:    "/dev/stdout"
			log_format: json_format: {
				fields
				time:    "%START_TIME%"
				message: "refused by an AuthorizationPolicy"
				// As remoteIpBlocks sees it: the client that the PROXY protocol header names, and never
				// the one that the client puts in X-Forwarded-For.
				client_address: "%DOWNSTREAM_REMOTE_ADDRESS_WITHOUT_PORT%"
				server_name:    "%REQUESTED_SERVER_NAME%"
			}
		}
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
	let Webhooks = _config.webhooks
	let Passthrough = {for Name, L in _config.listeners {(Name): [if L.passthrough != _|_ {L.passthrough}, false][0]}}

	// With webhooks, ingress-istio has their port too, so it is not the way in from outside.
	let IstioType = [if Webhooks != _|_ {"ClusterIP"}, ServiceType][0]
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

	// What istiod's own Service takes from the settings, besides its type and its address.
	let IstioService = {
		if Service.annotations != _|_ {metadata: annotations: Service.annotations}
		if Service.class != _|_ {spec: loadBalancerClass: Service.class}
		if Service.externalTrafficPolicy != _|_ {spec: externalTrafficPolicy: Service.externalTrafficPolicy}
		if Service.nodePort != _|_ {spec: ports: [{port: 443, nodePort: Service.nodePort}]}
	}
	let Unrestricted = {
		if len(_config.restricted) > 0 {notRemoteIpBlocks: [for R in _config.restricted for A in R.addresses {A}]}
	}
	let Pods = {"gateway.networking.k8s.io/gateway-name": "ingress"}

	_resources: {
		// It is not in the ambient mesh, since the gateway is a proxy of the mesh itself.
		"v1/Namespace": "istio-ingress": {
			apiVersion: "v1"
			kind:       "Namespace"
			metadata: name: "istio-ingress"
			if Webhooks != _|_ {
				// The way to cert-manager's webhook is this gateway. So a change of its certificates
				// can't wait for that webhook.
				metadata: labels: "cert-manager.io/disable-validation": "true"
			}
		}

		"gateway.networking.k8s.io/v1/Gateway": "istio-ingress/ingress": {
			apiVersion: "gateway.networking.k8s.io/v1"
			kind:       "Gateway"
			metadata: {
				name:      "ingress"
				namespace: "istio-ingress"
				annotations: {
					"gateway.istio.io/service-account": "ingress-gateway"
					"networking.istio.io/service-type": IstioType
				}
			}
			spec: {
				gatewayClassName: "istio"
				if Webhooks == _|_ if Service.address != _|_ {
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
						if Passthrough[Name] {
							protocol: "TLS"
							tls: mode: "Passthrough"
							allowedRoutes: kinds: [{group: "gateway.networking.k8s.io", kind: "TLSRoute"}]
						}
						if !Passthrough[Name] {
							protocol: "HTTPS"
							tls: {
								mode: "Terminate"
								certificateRefs: [{kind: "Secret", name: "ingress-\(Name)-tls"}]
							}
						}
						allowedRoutes: namespaces: {
							from: "Selector"
							selector: matchLabels: [if L.namespaceLabels != _|_ {L.namespaceLabels}, {"holos.run/ingress": "platform"}][0]
						}
					},
					if Webhooks != _|_ {
						if _config.listeners.webhooks != _|_ {error("config: the listener webhooks is that of the setting webhooks: give yours another name")}
						if len(Webhooks.servers) == 0 {error("config: webhooks.servers is empty")}

						// Istio would send both names to one of them.
						if !list.UniqueItems([for S in Webhooks.servers {S.hostname}]) {error("config: two of webhooks.servers have one hostname")}

						// The default load balancer of a cloud can be on the internet.
						if len([for K, _ in Webhooks.service if list.Contains(["address", "annotations", "class"], K) {K}]) == 0 {
							error("config: webhooks.service needs a class, annotations or an address that keeps it inside")
						}
						if ServiceType != "LoadBalancer" if len([for K, _ in Service if K != "type" {K}]) > 0 {error("config: with webhooks, the settings of service need the type LoadBalancer")}
						if Proxy != _|_ if ProxyPort == 9443 {error("config: port 9443 is for webhooks: give proxyProtocol another port")}
						name:     "webhooks"
						port:     9443
						protocol: "TLS"
						tls: mode: "Passthrough"
						allowedRoutes: {
							kinds: [{group: "gateway.networking.k8s.io", kind: "TLSRoute"}]
							namespaces: {
								from: "Selector"
								// The API server sets this label, so nobody can take the name of another one.
								selector: matchExpressions: [{
									key:      "kubernetes.io/metadata.name"
									operator: "In"
									values: list.SortStrings([for N, _ in {for S in Webhooks.servers {(S.namespace): _}} {N}])
								}]
							}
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
			if Webhooks == _|_ if len(IstioService) > 0 {
				data: service: yaml.Marshal(IstioService)
			}
		}

		// One for each listener that ends TLS. A browser uses a connection for every name of its certificate, and
		// a listener answers 404 for the names of another one.
		"cert-manager.io/v1/Certificate": {
			for Name, L in _config.listeners if !Passthrough[Name] {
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

		if len(_config.restricted) > 0 || _config.allowed != _|_ {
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
							error("config: restricted and allowed need the address of the client: set proxyProtocol, or service: {type: \"LoadBalancer\", externalTrafficPolicy: \"Local\"}")
						},
						{from: [{source: {
							if _config.allowed != _|_ {remoteIpBlocks: _config.allowed}
							Unrestricted
						}}]},
						// A control plane calls the webhooks from addresses that nobody knows.
						if _config.allowed != _|_ if Webhooks != _|_ {
							to: [{operation: ports: ["9443"]}]
						},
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

		// Istio has no setting of its own for these.
		if _config.traceRefusals != _|_ if _config.traceRefusals {
			"networking.istio.io/v1alpha3/EnvoyFilter": "istio-ingress/ingress-refusals": {
				apiVersion: "networking.istio.io/v1alpha3"
				kind:       "EnvoyFilter"
				metadata: {
					name:      "ingress-refusals"
					namespace: "istio-ingress"
				}
				spec: {
					targetRefs: [Target]
					configPatches: [
						for F in [{
							name: "envoy.filters.network.http_connection_manager"
							type: "http_connection_manager.v3.HttpConnectionManager"
							config: {
								always_set_request_id_in_response: true
								// Only the gateway's own 403, and not that of an application.
								local_reply_config: mappers: [{
									filter: (_#Refused & {attribute: "response.code_details"}).filter
									body_format_override: text_format_source: inline_string: "%LOCAL_REPLY_BODY%\nRequest ID: %REQ(X-REQUEST-ID)%\n"
								}]
								access_log: [(_#RefusalLog & {
									attribute: "response.code_details"
									fields: {
										request_id: "%REQ(X-REQUEST-ID)%"
										host:       "%REQ(:AUTHORITY)%"
										method:     "%REQ(:METHOD)%"
										// Without the query, which can have a token.
										path:       "%PATH(NQ)%"
										user_agent: "%REQ(USER-AGENT)%"
										reason:     "%RESPONSE_CODE_DETAILS%"
									}
								}).log]
							}
						}, {
							// A listener with passthrough
							name: "envoy.filters.network.tcp_proxy"
							type: "tcp_proxy.v3.TcpProxy"
							config: access_log: [(_#RefusalLog & {
								attribute: "connection.termination_details"
								fields: reason: "%CONNECTION_TERMINATION_DETAILS%"
							}).log]
						}] {
							applyTo: "NETWORK_FILTER"
							match: {
								context: "GATEWAY"
								listener: filterChain: filter: name: F.name
							}
							patch: {
								operation: "MERGE"
								value: {
									name: F.name
									typed_config: {
										"@type": "type.googleapis.com/envoy.extensions.filters.network.\(F.type)"
										F.config
									}
								}
							}
						},
					]
				}
			}
		}

		if Webhooks != _|_ {
			"v1/Service": {
				for Name, B in {
					if ServiceType == "LoadBalancer" {"ingress-public": {settings: Service, port: {name: "https", port: 443}}}
					"ingress-webhooks": {settings: Webhooks.service, port: {name: "webhooks", port: 9443}}
				} {
					"istio-ingress/\(Name)": {
						apiVersion: "v1"
						kind:       "Service"
						metadata: {
							name:      Name
							namespace: "istio-ingress"
							if B.settings.annotations != _|_ {annotations: B.settings.annotations}
						}
						spec: {
							type:     "LoadBalancer"
							selector: Pods
							ports: [{
								B.port
								if B.settings.nodePort != _|_ {nodePort: B.settings.nodePort}
							}]
							if B.settings.address != _|_ {loadBalancerIP: B.settings.address}
							if B.settings.class != _|_ {loadBalancerClass: B.settings.class}
							if B.settings.externalTrafficPolicy != _|_ {externalTrafficPolicy: B.settings.externalTrafficPolicy}
						}
					}
				}
			}

			"gateway.networking.k8s.io/v1/TLSRoute": {
				for Name, S in Webhooks.servers {
					"\(S.namespace)/\(Name)": {
						apiVersion: "gateway.networking.k8s.io/v1"
						kind:       "TLSRoute"
						metadata: {
							name:      Name
							namespace: S.namespace
						}
						spec: {
							parentRefs: [{
								name:        "ingress"
								namespace:   "istio-ingress"
								sectionName: "webhooks"
							}]
							hostnames: [S.hostname]
							rules: [{backendRefs: [{
								name: S.service
								port: [if S.port != _|_ {S.port}, 443][0]
							}]}]
						}
					}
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
						ports: [for P in [443, if Webhooks != _|_ {9443}, 15020, 15021] {port: P}]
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
		k8s: {hostname: "k8s.example.com", passthrough: true}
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
