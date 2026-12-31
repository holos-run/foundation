// Package holos_authenticator lets people use kubectl with their account in Keycloak, on a cluster whose
// API server takes no OpenID Connect settings, such as one of Google Kubernetes Engine.
//
// kubectl sends the ID token of a person to a Gateway of this package. The Holos authenticator checks the
// token, and the Gateway passes the request on to the API server as an impersonation of the person and of
// their groups. Kubernetes RBAC decides the rest, and the audit log names the person.
//
// It needs the packages gateway-api, cert-manager and holos-controller, istiod with the option
// authenticator, a listener with passthrough of the package ingress-gateway, and a realm of the package
// keycloak with the setting controller.
package holos_authenticator

import (
	"encoding/yaml"
	"list"
	"net"
	"strings"
)

// #Config has the parameters of the package. The value that a comment names applies
// when nothing sets the parameter.
#Config: {
	// Default: "holos-authenticator". It names the component, and none of the objects.
	name?: string

	// hostname is the name of the API server for people, such as "k8s.example.com".
	hostname!: net.FQDN

	// issuer is the realm that people sign in to, such as "https://login.example.com/realms/default".
	issuer!: =~"^https://[^/]+/realms/[^/]+$"

	// users are the emails of the people that may use kubectl. The API server names a person
	// oidc:<email>, and nobody else gets in with a token of the realm.
	users!: [_#Email, ..._#Email]

	// groups gives the ClusterRole of each group of the realm on the whole cluster, by the group's path
	// in the token, such as "/platform/owners": "cluster-admin". The API server names it
	// oidc:<path>, such as oidc:/platform/owners. It sees no other group of a person, except one that a
	// GroupGrant adds.
	groups!: {[=~"^/[^A-Z|]+$"]: string}

	// gateway is the way in from outside: a listener of a Gateway that passes the TLS of the hostname on.
	gateway!: {
		name!:      string
		namespace!: string
		// listener is the name of the one listener to use. With proxyProtocol, the package ingress-gateway
		// has two of each. Default: every one that takes the hostname
		listener?: string
	}

	// issuerRef is the issuer of the certificate for the hostname. A kubeconfig has its certificate
	// authority. Default: the ClusterIssuer cluster-ca, of the package cluster-ca
	issuerRef?: {
		kind!: "Issuer" | "ClusterIssuer"
		name!: string
		// Default: "cert-manager.io"
		group?: string
	}

	// trustBundle is a ConfigMap in the namespace holos-authenticator with the certificate authority of
	// the issuer, when that is a private one, such as a Bundle of the package trust-manager. The
	// authenticator reads it when it starts. Default: none, and it trusts the public ones
	trustBundle?: {
		configMap!: string
		// Default: "ca.crt"
		key?: string
	}

	// keycloak names the Instance of the realm. Default: the one of the package keycloak
	keycloak: {
		// Default: "default"
		instance?: string
		// Default: "keycloak"
		namespace?: string
	}

	// backends are more ways to the API server, by name: each for one server in the cluster, which sends the
	// signed token of a person or of a request with what it asks. Each has a host of its own,
	// k8s-<name>.holos-authenticator.svc, which only its callers reach, and a ServiceAccount of its own,
	// <name>, which becomes the person. That account has no rights here, so another component binds the
	// roles that say whom it may become, and with constrained impersonation also for what.
	// Default: none
	backends?: {[=~"^[a-z]([-a-z0-9]{0,38}[a-z0-9])?$"]: #Backend}

	// replicas is the number of pods of the authenticator, and also that of its gateway. With more than
	// one, each is on a node of its own, and a PodDisruptionBudget lets one go at a time.
	// Default: 1
	replicas?: int & >=1
}

// #Backend is a way to the API server for one server in the cluster. The API server names the person
// oidc:<email>, from a verified email, and a group oidc:<group>, both in lower case.
#Backend: {
	// port is the port of its listener on the gateway, one that no other backend has.
	port!: int & >=1024 & <=14999

	// issuer signs the tokens, such as "https://login.example.com/realms/default".
	issuer!: =~"^https://"

	// audience is the one that a token has to name.
	audience!: string & !=""

	// callers are the pods that reach the backend, by the namespace and their labels.
	callers!: [_#Caller, ..._#Caller]

	// groups are the groups of a token that the API server sees, such as "/platform/owners". A GroupGrant
	// for the backend adds more, and the empty list lets none through but those. "all" is every group of
	// the token.
	groups!: "all" | [...string]

	// refusedGroups are groups that the API server never sees, whatever adds them. Default: none
	refusedGroups?: [...string]

	// claims are the claims that a token has to have, each with one of these values. Default: none
	claims?: {[string]: [string, ...string]}

	// extra gives the user of the API server an extra from a claim, by the key of the extra, such as
	// "example.com/request": "request_id". The audit log has it. Default: none
	extra?: {[=~"^[a-z0-9./_-]+$"]: string}
}

_#Caller: {
	namespace!: string
	podLabels!: {[string]: string}
}

// The API server compares names character by character, and the authenticator writes them in lower case.
_#Email: =~"^[^@\\sA-Z]+@[^@\\sA-Z]+$"

_image: "ghcr.io/holos-run/holos-authenticator:v0.26.0@sha256:6dae0c76c1a120e11c93bd9312da27d4bdafee575a4a274cd5cccd15806a4aca"

// _lua makes one Impersonate-Group header of each group. The authenticator refuses a request that comes
// with one of these headers, so what this reads is always its own.
_lua: """
	function envoy_on_request(handle)
	  local joined = handle:headers():get("x-impersonate-groups")
	  if joined == nil then
	    return
	  end
	  handle:headers():remove("x-impersonate-groups")
	  for group in string.gmatch(joined, "[^|]+") do
	    handle:headers():add("Impersonate-Group", group)
	  end
	end
	"""

#Component: {
	_name: [if _config.name != _|_ {_config.name}, "holos-authenticator"][0]
	_config: _

	let NS = "holos-authenticator"
	let Impersonator = "holos-authenticator-impersonator"
	let Labels = {"app.kubernetes.io/name": "holos-authenticator"}
	let GatewayPods = {"gateway.networking.k8s.io/gateway-name": "k8s"}
	let Target = {
		group: "gateway.networking.k8s.io"
		kind:  "Gateway"
		name:  "k8s"
	}
	let Replicas = [if _config.replicas != _|_ {_config.replicas}, 1][0]
	let Groups = list.SortStrings([for G, _ in _config.groups {"oidc:\(G)"}])
	let Backends = [if _config.backends != _|_ {_config.backends}, {}][0]
	let BackendHost = {name: string, out: "k8s-\(name).\(NS).svc"}

	// Reserved are the names of the other objects of this package.
	let Reserved = ["holos-authenticator", Impersonator, "https", "k8s", "k8s-gateway", "kubernetes", "default"]
	let Ports = {for N, B in Backends {"\(B.port)": (N): true}}
	let IssuerRef = {
		group: [if Issuer.group != _|_ {Issuer.group}, "cert-manager.io"][0]
		kind: Issuer.kind
		name: Issuer.name
	}
	let Issuer = [if _config.issuerRef != _|_ {_config.issuerRef}, {kind: "ClusterIssuer", name: "cluster-ca"}][0]
	let Instance = {
		name: [if _config.keycloak.instance != _|_ {_config.keycloak.instance}, "default"][0]
		namespace: [if _config.keycloak.namespace != _|_ {_config.keycloak.namespace}, "keycloak"][0]
	}

	// Each on a node of its own. The pods of an older revision don't count, or a rollout could wait for
	// one more node.
	let Spread = {
		labels: {[string]: string}
		out: [{
			maxSkew:           1
			topologyKey:       "kubernetes.io/hostname"
			whenUnsatisfiable: "DoNotSchedule"
			labelSelector: matchLabels: labels
			matchLabelKeys: ["pod-template-hash"]
		}]
	}

	_resources: {
		if len(_config.groups) == 0 {error("config: groups is empty, so nobody could do anything")}
		for N, _ in Backends if list.Contains(Reserved, N) {error("config: backends: \(N) is a name of the package itself")}
		for P, Ns in Ports if len(Ns) > 1 {error("config: backends: more than one has the port \(P)")}

		// In the mesh, so that a policy can say who calls the authenticator.
		"v1/Namespace": (NS): {
			apiVersion: "v1"
			kind:       "Namespace"
			metadata: {
				name: NS
				labels: {
					"istio.io/dataplane-mode": "ambient"
					"holos.run/ingress":       "platform"
				}
			}
		}

		"v1/ServiceAccount": {
			for Name in list.Concat([["holos-authenticator", Impersonator], [for N, _ in Backends {N}]]) {
				"\(NS)/\(Name)": {
					apiVersion: "v1"
					kind:       "ServiceAccount"
					metadata: {
						name:      Name
						namespace: NS
					}
					// The authenticator asks for the tokens of the others, and no pod uses those.
					if Name != "holos-authenticator" {automountServiceAccountToken: false}
				}
			}
		}

		// All that it reads and writes is in its own namespace.
		"rbac.authorization.k8s.io/v1/Role": "\(NS)/holos-authenticator": {
			apiVersion: "rbac.authorization.k8s.io/v1"
			kind:       "Role"
			metadata: {
				name:      "holos-authenticator"
				namespace: NS
			}
			rules: [{
				apiGroups: ["authenticator.holos.run"]
				resources: ["backends", "groupgrants"]
				verbs: ["get", "list", "watch"]
			}, {
				apiGroups: ["authenticator.holos.run"]
				resources: ["backends/status", "groupgrants/status"]
				verbs: ["get", "patch", "update"]
			}, {
				apiGroups: ["authenticator.holos.run"]
				resources: ["backends/finalizers"]
				verbs: ["update"]
			}, {
				apiGroups: [""]
				resources: ["events"]
				verbs: ["create", "patch"]
			}, {
				apiGroups: ["coordination.k8s.io"]
				resources: ["leases"]
				verbs: ["get", "list", "watch", "create", "update", "patch", "delete"]
			}, {
				apiGroups: [""]
				resources: ["serviceaccounts/token"]
				resourceNames: list.Concat([[Impersonator], [for N, _ in Backends {N}]])
				verbs: ["create"]
			}]
		}
		"rbac.authorization.k8s.io/v1/RoleBinding": "\(NS)/holos-authenticator": {
			apiVersion: "rbac.authorization.k8s.io/v1"
			kind:       "RoleBinding"
			metadata: {
				name:      "holos-authenticator"
				namespace: NS
			}
			roleRef: {
				apiGroup: "rbac.authorization.k8s.io"
				kind:     "Role"
				name:     "holos-authenticator"
			}
			subjects: [{
				kind:      "ServiceAccount"
				name:      "holos-authenticator"
				namespace: NS
			}]
		}

		// Every request reaches the API server with the token of this account. It can become the people
		// and the groups of the config, and nobody else, such as system:masters. An empty list of names
		// would allow every name, so the config takes none.
		"rbac.authorization.k8s.io/v1/ClusterRole": (Impersonator): {
			apiVersion: "rbac.authorization.k8s.io/v1"
			kind:       "ClusterRole"
			metadata: name: Impersonator
			rules: [{
				apiGroups: [""]
				resources: ["users"]
				verbs: ["impersonate"]
				resourceNames: [for U in _config.users {"oidc:\(U)"}]
			}, {
				apiGroups: [""]
				resources: ["groups"]
				verbs: ["impersonate"]
				resourceNames: Groups
			}]
		}
		"rbac.authorization.k8s.io/v1/ClusterRoleBinding": {
			(Impersonator): {
				apiVersion: "rbac.authorization.k8s.io/v1"
				kind:       "ClusterRoleBinding"
				metadata: name: Impersonator
				roleRef: {
					apiGroup: "rbac.authorization.k8s.io"
					kind:     "ClusterRole"
					name:     Impersonator
				}
				subjects: [{
					kind:      "ServiceAccount"
					name:      Impersonator
					namespace: NS
				}]
			}

			// What the people of each group may do.
			for G, R in _config.groups {
				// Such as oidc.platform.owners, since a slash can't be in the name of a file.
				let Name = "oidc" + strings.Replace(G, "/", ".", -1)
				(Name): {
					apiVersion: "rbac.authorization.k8s.io/v1"
					kind:       "ClusterRoleBinding"
					metadata: name: Name
					roleRef: {
						apiGroup: "rbac.authorization.k8s.io"
						kind:     "ClusterRole"
						name:     R
					}
					subjects: [{
						apiGroup: "rbac.authorization.k8s.io"
						kind:     "Group"
						name:     "oidc:\(G)"
					}]
				}
			}
		}

		"apps/v1/Deployment": "\(NS)/holos-authenticator": {
			apiVersion: "apps/v1"
			kind:       "Deployment"
			metadata: {
				name:      "holos-authenticator"
				namespace: NS
			}
			spec: {
				replicas: Replicas
				selector: matchLabels: Labels
				template: {
					metadata: labels: Labels
					spec: {
						serviceAccountName: "holos-authenticator"
						securityContext: {
							runAsNonRoot: true
							seccompProfile: type: "RuntimeDefault"
						}
						topologySpreadConstraints: (Spread & {labels: Labels}).out
						terminationGracePeriodSeconds: 10
						containers: [{
							name:  "manager"
							image: _image
							args: [
								"--leader-elect",
								"--grpc-bind-address=:9000",
								"--health-probe-bind-address=:8081",
								"--metrics-bind-address=0",
							]
							env: [
								{name: "POD_NAMESPACE", valueFrom: fieldRef: fieldPath: "metadata.namespace"},
								// Go reads this directory besides the bundle of the image.
								if _config.trustBundle != _|_ {name: "SSL_CERT_DIR", value: "/etc/trust-bundle"},
							]
							ports: [
								{name: "grpc", containerPort: 9000},
								{name: "health", containerPort: 8081},
							]
							livenessProbe: httpGet: {path: "/healthz", port: "health"}
							readinessProbe: httpGet: {path: "/readyz", port: "health"}
							resources: {
								requests: {cpu: "10m", memory: "64Mi"}
								limits: memory: "128Mi"
							}
							securityContext: {
								allowPrivilegeEscalation: false
								readOnlyRootFilesystem:   true
								capabilities: drop: ["ALL"]
							}
							if _config.trustBundle != _|_ {
								volumeMounts: [{name: "trust-bundle", mountPath: "/etc/trust-bundle", readOnly: true}]
							}
						}]
						if _config.trustBundle != _|_ {
							volumes: [{
								name: "trust-bundle"
								configMap: {
									name: _config.trustBundle.configMap
									items: [{
										key: [if _config.trustBundle.key != _|_ {_config.trustBundle.key}, "ca.crt"][0]
										path: "ca.crt"
									}]
								}
							}]
						}
					}
				}
			}
		}

		"policy/v1/PodDisruptionBudget": {
			for Name, L in {"holos-authenticator": Labels, "k8s-gateway": GatewayPods} {
				"\(NS)/\(Name)": {
					apiVersion: "policy/v1"
					kind:       "PodDisruptionBudget"
					metadata: {
						name:      Name
						namespace: NS
					}
					spec: {
						maxUnavailable: 1
						selector: matchLabels: L
					}
				}
			}
		}

		"v1/Service": "\(NS)/holos-authenticator": {
			apiVersion: "v1"
			kind:       "Service"
			metadata: {
				name:      "holos-authenticator"
				namespace: NS
			}
			spec: {
				selector: Labels
				ports: [{name: "grpc", port: 9000, targetPort: "grpc", appProtocol: "grpc"}]
			}
		}

		// One for each of the other backends, whose host it is.
		"v1/Service": {
			for N, B in Backends {
				"\(NS)/k8s-\(N)": {
					apiVersion: "v1"
					kind:       "Service"
					metadata: {
						name:      "k8s-\(N)"
						namespace: NS
					}
					spec: {
						selector: GatewayPods
						ports: [{name: "https", port: 443, targetPort: B.port}]
					}
				}
			}
		}
		// A pod that a policy selects refuses what no rule allows, so the first rule has the ports for all.
		if len(Backends) > 0 {
			"networking.k8s.io/v1/NetworkPolicy": "\(NS)/k8s-gateway": {
				apiVersion: "networking.k8s.io/v1"
				kind:       "NetworkPolicy"
				metadata: {
					name:      "k8s-gateway"
					namespace: NS
				}
				spec: {
					podSelector: matchLabels: GatewayPods
					policyTypes: ["Ingress"]
					ingress: [
						// kubectl, the metrics and the health of the proxy.
						{ports: [for P in [443, 15020, 15021, 15090] {protocol: "TCP", port: P}]},
						for _, B in Backends {
							from: [for C in B.callers {
								namespaceSelector: matchLabels: "kubernetes.io/metadata.name": C.namespace
								podSelector: matchLabels: C.podLabels
							}]
							ports: [{protocol: "TCP", port: B.port}]
						},
					]
				}
			}
		}

		// Its answer has the token of the impersonator, so it answers the gateway of this package alone.
		"security.istio.io/v1/AuthorizationPolicy": "\(NS)/holos-authenticator": {
			apiVersion: "security.istio.io/v1"
			kind:       "AuthorizationPolicy"
			metadata: {
				name:      "holos-authenticator"
				namespace: NS
			}
			spec: {
				selector: matchLabels: Labels
				action: "ALLOW"
				rules: [{
					from: [{source: principals: ["cluster.local/ns/\(NS)/sa/k8s-gateway"]}]
					to: [{operation: ports: ["9000"]}]
				}]
			}
		}

		"authenticator.holos.run/v1alpha1/Backend": "\(NS)/kubernetes": {
			apiVersion: "authenticator.holos.run/v1alpha1"
			kind:       "Backend"
			metadata: {
				name:      "kubernetes"
				namespace: NS
			}
			spec: {
				host: _config.hostname
				// It only reports this. The HTTPRoute below says where a request goes.
				server: url: "https://kubernetes.default.svc"
				oidc: {
					issuerURL:            _config.issuer
					clientID:             "kubectl"
					usernameClaim:        "email"
					usernamePrefix:       "oidc:"
					requireEmailVerified: true
					lowercaseUsername:    true
					groupsClaim:          "groups"
					groupsPrefix:         "oidc:"
					lowercaseGroups:      true
					// The access token of another client can have kubectl in its audience, and the server of
					// that client holds it. So take only what kubectl itself got for the person.
					requiredClaims: [
						{claim: "azp", values: ["kubectl"]},
						{claim: "typ", values: ["ID"]},
					]
				}
				requirePrefix: true
				groupMapping: anyOf: Groups
				groupsHeaderSeparator: "|"
				serviceAccountRef: name: Impersonator
			}
		}

		"authenticator.holos.run/v1alpha1/Backend": {
			for N, B in Backends {
				"\(NS)/\(N)": {
					apiVersion: "authenticator.holos.run/v1alpha1"
					kind:       "Backend"
					metadata: {
						name:      N
						namespace: NS
					}
					spec: {
						host: (BackendHost & {name: N}).out
						server: url: "https://kubernetes.default.svc"
						oidc: {
							issuerURL:            B.issuer
							clientID:             B.audience
							usernameClaim:        "email"
							usernamePrefix:       "oidc:"
							requireEmailVerified: true
							lowercaseUsername:    true
							groupsClaim:          "groups"
							groupsPrefix:         "oidc:"
							lowercaseGroups:      true
							if B.claims != _|_ {requiredClaims: [for C, Vs in B.claims {claim: C, values: Vs}]}
							if B.extra != _|_ {extra: [for K, C in B.extra {key: K, valueClaim: C}]}
						}
						requirePrefix: true
						if B.groups != "all" {
							// An empty list would let every group through, and no token has a group without a name.
							groupMapping: anyOf: [if len(B.groups) == 0 {"oidc:"}, for G in B.groups {"oidc:\(G)"}]
						}
						if B.refusedGroups != _|_ {groupMapping: noneOf: [for G in B.refusedGroups {"oidc:\(G)"}]}
						groupsHeaderSeparator: "|"
						serviceAccountRef: name: N
					}
				}
			}
		}

		// The client that kubectl signs people in with. It has no secret, so it needs PKCE.
		"keycloak.holos.run/v1alpha1/Client": "\(NS)/kubectl": {
			apiVersion: "keycloak.holos.run/v1alpha1"
			kind:       "Client"
			metadata: {
				name:      "kubectl"
				namespace: NS
			}
			spec: {
				clientId:    "kubectl"
				description: "kubectl on a person's computer"
				type:        "public"
				instanceRef: Instance
				// The plugin kubelogin listens on one of these ports.
				redirectUris: ["http://localhost:8000", "http://localhost:18000"]
				// The realm is in a database, which can be older than the cluster. The client stays there
				// when this object goes, since a delete would wait for the Instance.
				adopt:          true
				deletionPolicy: "Orphan"
			}
		}
		"security.holos.run/v1alpha1/ReferenceGrant": "\(Instance.namespace)/holos-authenticator": {
			apiVersion: "security.holos.run/v1alpha1"
			kind:       "ReferenceGrant"
			metadata: {
				name:      "holos-authenticator"
				namespace: Instance.namespace
			}
			spec: {
				from: [{group: "keycloak.holos.run", kind: "Client", namespace: NS}]
				to: [{group: "keycloak.holos.run", kind: "Instance", name: Instance.name}]
			}
		}

		// The gateway is one of its own, so that the token of the impersonator and the filter below are
		// on no way to anything but the API server.
		"gateway.networking.k8s.io/v1/Gateway": "\(NS)/k8s": {
			apiVersion: "gateway.networking.k8s.io/v1"
			kind:       "Gateway"
			metadata: {
				name:      "k8s"
				namespace: NS
				annotations: {
					"gateway.istio.io/service-account": "k8s-gateway"
					"networking.istio.io/service-type": "ClusterIP"
				}
			}
			spec: {
				gatewayClassName: "istio"
				infrastructure: parametersRef: {
					group: ""
					kind:  "ConfigMap"
					name:  "k8s-gateway"
				}
				listeners: [{
					name:     "https"
					hostname: _config.hostname
					port:     443
					protocol: "HTTPS"
					tls: {
						mode: "Terminate"
						certificateRefs: [{kind: "Secret", name: "k8s-gateway-tls"}]
					}
					allowedRoutes: {
						kinds: [{group: "gateway.networking.k8s.io", kind: "HTTPRoute"}]
						namespaces: from: "Same"
					}
				}, for N, B in Backends {
					name: N
					hostname: (BackendHost & {name: N}).out
					port:     B.port
					protocol: "HTTPS"
					tls: {
						mode: "Terminate"
						certificateRefs: [{kind: "Secret", name: "k8s-\(N)-tls"}]
					}
					allowedRoutes: {
						kinds: [{group: "gateway.networking.k8s.io", kind: "HTTPRoute"}]
						namespaces: from: "Same"
					}
				}]
			}
		}
		// istiod merges this into the Deployment that it makes.
		"v1/ConfigMap": "\(NS)/k8s-gateway": {
			apiVersion: "v1"
			kind:       "ConfigMap"
			metadata: {
				name:      "k8s-gateway"
				namespace: NS
			}
			data: deployment: yaml.Marshal({
				spec: {
					replicas: Replicas
					template: {
						// A pod that stops goes on for this time, in which its clients find another one.
						metadata: annotations: "proxy.istio.io/config": yaml.Marshal({terminationDrainDuration: "20s"})
						spec: topologySpreadConstraints: (Spread & {labels: GatewayPods}).out
					}
				}
			})
		}
		"cert-manager.io/v1/Certificate": "\(NS)/k8s-gateway": {
			apiVersion: "cert-manager.io/v1"
			kind:       "Certificate"
			metadata: {
				name:      "k8s-gateway"
				namespace: NS
			}
			spec: {
				secretName: "k8s-gateway-tls"
				dnsNames: [_config.hostname]
				privateKey: {
					algorithm:      "ECDSA"
					size:           384
					rotationPolicy: "Always"
				}
				issuerRef: IssuerRef
			}
		}
		"cert-manager.io/v1/Certificate": {
			for N, _ in Backends {
				"\(NS)/k8s-\(N)": {
					apiVersion: "cert-manager.io/v1"
					kind:       "Certificate"
					metadata: {
						name:      "k8s-\(N)"
						namespace: NS
					}
					spec: {
						secretName: "k8s-\(N)-tls"
						dnsNames: [(BackendHost & {name: N}).out]
						privateKey: {
							algorithm:      "ECDSA"
							size:           384
							rotationPolicy: "Always"
						}
						issuerRef: IssuerRef
					}
				}
			}
		}
		"gateway.networking.k8s.io/v1/TLSRoute": "\(NS)/k8s": {
			apiVersion: "gateway.networking.k8s.io/v1"
			kind:       "TLSRoute"
			metadata: {
				name:      "k8s"
				namespace: NS
			}
			spec: {
				parentRefs: [{
					name:      _config.gateway.name
					namespace: _config.gateway.namespace
					if _config.gateway.listener != _|_ {sectionName: _config.gateway.listener}
				}]
				hostnames: [_config.hostname]
				rules: [{backendRefs: [{name: "k8s-istio", port: 443}]}]
			}
		}

		// The API server writes each address in X-Forwarded-For into the audit log, and a client could
		// name any. There is no timeout, since a watch has no end.
		"gateway.networking.k8s.io/v1/HTTPRoute": "\(NS)/kubernetes": {
			apiVersion: "gateway.networking.k8s.io/v1"
			kind:       "HTTPRoute"
			metadata: {
				name:      "kubernetes"
				namespace: NS
			}
			spec: {
				parentRefs: [{name: "k8s"}]
				hostnames: [_config.hostname, for N, _ in Backends {(BackendHost & {name: N}).out}]
				rules: [{
					filters: [{
						type: "RequestHeaderModifier"
						requestHeaderModifier: remove: ["X-Forwarded-For", "X-Real-IP"]
					}]
					backendRefs: [{name: "kubernetes", namespace: "default", port: 443}]
				}]
			}
		}
		"gateway.networking.k8s.io/v1beta1/ReferenceGrant": "default/holos-authenticator": {
			apiVersion: "gateway.networking.k8s.io/v1beta1"
			kind:       "ReferenceGrant"
			metadata: {
				name:      "holos-authenticator"
				namespace: "default"
			}
			spec: {
				from: [{group: "gateway.networking.k8s.io", kind: "HTTPRoute", namespace: NS}]
				to: [{group: "", kind: "Service", name: "kubernetes"}]
			}
		}
		"networking.istio.io/v1/DestinationRule": "\(NS)/kubernetes": {
			apiVersion: "networking.istio.io/v1"
			kind:       "DestinationRule"
			metadata: {
				name:      "kubernetes"
				namespace: NS
			}
			spec: {
				host: "kubernetes.default.svc.cluster.local"
				exportTo: ["."]
				trafficPolicy: tls: {
					mode:           "SIMPLE"
					caCertificates: "/var/run/secrets/kubernetes.io/serviceaccount/ca.crt"
					sni:            "kubernetes.default.svc"
					subjectAltNames: ["kubernetes.default.svc"]
				}
			}
		}

		// The gateway asks the authenticator about every request, and refuses it without an answer.
		"security.istio.io/v1/AuthorizationPolicy": "\(NS)/k8s": {
			apiVersion: "security.istio.io/v1"
			kind:       "AuthorizationPolicy"
			metadata: {
				name:      "k8s"
				namespace: NS
			}
			spec: {
				targetRefs: [Target]
				action: "CUSTOM"
				provider: name: "holos-authenticator"
				rules: [{}]
			}
		}
		// The host chooses the backend, and the port says who can call it. So refuse one without the other.
		"security.istio.io/v1/AuthorizationPolicy": {
			for N, B in Backends {
				let Hosts = [(BackendHost & {name: N}).out, "\((BackendHost & {name: N}).out):*"]
				"\(NS)/k8s-\(N)": {
					apiVersion: "security.istio.io/v1"
					kind:       "AuthorizationPolicy"
					metadata: {
						name:      "k8s-\(N)"
						namespace: NS
					}
					spec: {
						targetRefs: [Target]
						action: "DENY"
						rules: [
							{to: [{operation: {hosts: Hosts, notPorts: ["\(B.port)"]}}]},
							{to: [{operation: {notHosts: Hosts, ports: ["\(B.port)"]}}]},
						]
					}
				}
			}
		}
		// Without a phase it runs after that policy.
		"extensions.istio.io/v1alpha1/TrafficExtension": "\(NS)/impersonate-groups": {
			apiVersion: "extensions.istio.io/v1alpha1"
			kind:       "TrafficExtension"
			metadata: {
				name:      "impersonate-groups"
				namespace: NS
			}
			spec: {
				targetRefs: [Target]
				lua: inlineCode: _lua
			}
		}
	}
}

// #Example is a config that renders, for the checks of this repository.
#Example: #Config & {
	hostname: "k8s.example.com"
	issuer:   "https://login.example.com/realms/default"
	users: ["ada@example.com"]
	groups: {
		"/platform/owners":  "cluster-admin"
		"/platform/viewers": "view"
	}
	gateway: {name: "ingress", namespace: "istio-ingress"}
	backends: robot: {
		port:     8444
		issuer:   "https://login.example.com/realms/default"
		audience: "robot"
		callers: [{namespace: "robot", podLabels: app: "robot"}]
		groups: ["/platform/viewers"]
		refusedGroups: ["/platform/owners"]
		claims: purpose: ["read"]
		extra: "example.com/request": "request_id"
	}
	replicas: 2
}
