@extern(embed)

// Package keycloak is one Keycloak server with one realm, in the namespace keycloak. The database
// is outside of the package, such as one of CloudNativePG or one that does not run in the cluster.
//
// It needs the package keycloak-operator, which runs the server and makes the namespace.
package keycloak

import (
	"encoding/json"
	"net"
	"strings"
)

// #Config has the parameters of the package. The value that a comment names applies
// when nothing sets the parameter.
#Config: {
	// Default: "keycloak". It names the component, and none of the objects.
	name?: string

	// hostname is the public name of the server, such as "login.example.com". Tokens carry
	// https://<hostname>/realms/<realm> as their issuer, so a change of it signs everybody out.
	hostname!: net.FQDN

	// gateway is a Gateway of the Gateway API that ends the TLS of the hostname. The package attaches
	// an HTTPRoute to it, with the realm and the admin console. The realm master, which can administer
	// every realm, stays inside the cluster. Without a gateway, all of the server does.
	gateway?: {name!: string, namespace!: string}

	// replicas is the number of servers. With more than one, each is on a node of its own, a
	// PodDisruptionBudget lets one go at a time, and an update replaces one after the other when the
	// two versions can run together. Default: 1
	replicas?: int & >=1

	// Default: {"requests": {"cpu": "500m", "memory": "1Gi"}, "limits": {"memory": "2Gi"}}
	resources?: {...}

	// database is a PostgreSQL database that the server owns. The connection is always TLS.
	database!: {
		host!: string
		// Default: 5432
		port?: int & >0 & <65536
		// Default: "keycloak"
		name?: string
		// secret is the name of a Secret in the namespace keycloak with the keys username and password.
		secret!: string
		// ca is the key of a Secret there with the certificate that the server trusts for the database,
		// and it trusts no other. The certificate of the database has to have the host as a name.
		ca!: {name!: string, key!: string}
		// poolSize is the most connections that one server opens. A server that is lost can hold
		// its own for some time, so let the database take three times as many for each replica.
		// Default: 5
		poolSize?: int & >=2
	}

	// adminSecret is the name of a Secret in the namespace keycloak with the keys client-id and
	// client-secret. The server makes this client in the realm master when it first starts on an empty
	// database, and the package keeps the realm with it. It may do everything, and the server reads the
	// Secret only once. So keep the secret as long as the database.
	adminSecret!: string

	realm: {
		// Default: "default"
		name?: =~"^[a-z0-9]([-a-z0-9]*[a-z0-9])?$" & !="master"
		// settings are fields of Keycloak's RealmRepresentation, such as displayName. A field that Git
		// no longer has keeps its last value. Default: _settings, below.
		settings: {
			realm?:               _|_
			clients?:             _|_
			users?:               _|_
			bruteForceProtected?: true
			...
		}
	}

	// people have an account in the realm, by username. The package sets no password. To take a person
	// away, set disabled to true: an account that Git no longer has stays as it is.
	people: [=~"^[a-z0-9][a-z0-9._-]{2,62}$"]: {
		// The email counts as verified, and only an administrator can change it.
		email!: =~"^[^@\\s]+@[^@\\s]+$"
		// Keycloak asks for a name that is not here when the person first signs in, and keeps it.
		givenName?:  string
		familyName?: string
		// disabled stops the person from signing in. Default: false
		disabled?: bool
		// admin lets the person administer the realm, all accounts included. Default: false
		admin?: bool
	}
}

// _settings are the defaults of realm: settings.
_settings: {
	// Ten wrong passwords lock an account for a minute, and each ten more for a minute longer, up to
	// 15 minutes. Nobody is locked out for good.
	failureFactor:  int | *10
	passwordPolicy: string | *"length(12) and notUsername(undefined) and notEmail(undefined)"
	...
}

// _userProfile is Keycloak's own, but only an administrator changes a username and an email. Others
// decide by the email what a person may do.
_userProfile: _ @embed(file=user-profile.json)

_script: _ @embed(file=realm.sh,type=text)

// _image is the one that the operator of the package keycloak-operator runs.
_image: "quay.io/keycloak/keycloak:26.8.4@sha256:d6fa62cdbf02f731d58ecc23d26dc90d3696a7bd839d6452189ad19b454bb165"

#Component: {
	_name: [if _config.name != _|_ {_config.name}, "keycloak"][0]
	_config: _

	let DB = _config.database
	let Replicas = [if _config.replicas != _|_ {_config.replicas}, 1][0]
	let Realm = [if _config.realm.name != _|_ {_config.realm.name}, "default"][0]

	// The labels that the operator gives the pods of the server.
	let Pods = {
		app:                            "keycloak"
		"app.kubernetes.io/instance":   "keycloak"
		"app.kubernetes.io/managed-by": "keycloak-operator"
	}

	_resources: {
		"k8s.keycloak.org/v2beta1/Keycloak": "keycloak/keycloak": {
			apiVersion: "k8s.keycloak.org/v2beta1"
			kind:       "Keycloak"
			metadata: {
				name:      "keycloak"
				namespace: "keycloak"
			}
			spec: {
				instances: Replicas
				db: {
					vendor: "postgres"
					host:   DB.host
					port: [if DB.port != _|_ {DB.port}, 5432][0]
					database: [if DB.name != _|_ {DB.name}, "keycloak"][0]
					usernameSecret: {name: DB.secret, key: "username"}
					passwordSecret: {name: DB.secret, key: "password"}
					poolInitialSize: 1
					poolMinSize:     1
					poolMaxSize: [if DB.poolSize != _|_ {DB.poolSize}, 5][0]
				}
				additionalOptions: [
					{name: "db-tls-mode", value: "verify-server"},
					{name: "db-tls-trust-store-file", value: "/etc/keycloak-db/ca.crt"},
				]
				// The gateway ends the TLS and says who the client is.
				hostname: hostname:      "https://\(_config.hostname)"
				http: httpEnabled:       true
				proxy: headers:          "xforwarded"
				ingress: enabled:        false
				serviceMonitor: enabled: false
				bootstrapAdmin: service: secret: _config.adminSecret
				automountServiceAccountToken: false
				resources: [if _config.resources != _|_ {_config.resources}, {
					requests: {cpu: "500m", memory: "1Gi"}
					limits: memory: "2Gi"
				}][0]
				if Replicas > 1 {
					update: strategy: "Auto"
					scheduling: topologySpreadConstraints: [{
						maxSkew:           1
						topologyKey:       "kubernetes.io/hostname"
						whenUnsatisfiable: "DoNotSchedule"
						labelSelector: matchLabels: Pods
					}]
				}

				// The operator has no other way to give the server a file that is not for all of its
				// connections.
				unsupported: podTemplate: spec: {
					containers: [{
						volumeMounts: [{name: "db-ca", mountPath: "/etc/keycloak-db", readOnly: true}]
					}]
					volumes: [{
						name: "db-ca"
						secret: {
							secretName: DB.ca.name
							items: [{key: DB.ca.key, path: "ca.crt"}]
						}
					}]
				}
			}
		}

		// The policy of the operator lets in the ports of the server alone. In the mesh of Istio, a
		// connection comes on port 15008, encrypted and with the identity of its client.
		"networking.k8s.io/v1/NetworkPolicy": "keycloak/keycloak-mesh": {
			apiVersion: "networking.k8s.io/v1"
			kind:       "NetworkPolicy"
			metadata: {
				name:      "keycloak-mesh"
				namespace: "keycloak"
			}
			spec: {
				podSelector: matchLabels: Pods
				policyTypes: ["Ingress"]
				ingress: [{ports: [{port: 15008}]}]
			}
		}

		if Replicas > 1 {
			"policy/v1/PodDisruptionBudget": "keycloak/keycloak": {
				apiVersion: "policy/v1"
				kind:       "PodDisruptionBudget"
				metadata: {
					name:      "keycloak"
					namespace: "keycloak"
				}
				spec: {
					maxUnavailable: 1
					selector: matchLabels: Pods
				}
			}
		}

		if _config.gateway != _|_ {
			"gateway.networking.k8s.io/v1/HTTPRoute": "keycloak/keycloak": {
				apiVersion: "gateway.networking.k8s.io/v1"
				kind:       "HTTPRoute"
				metadata: {
					name:      "keycloak"
					namespace: "keycloak"
				}
				spec: {
					parentRefs: [_config.gateway]
					hostnames: [_config.hostname]
					rules: [{
						matches: [for P in [
							"/realms/\(Realm)",
							"/.well-known/oauth-authorization-server/realms/\(Realm)",
							"/resources",
							"/admin",
						] {path: {type: "PathPrefix", value: P}}]
						backendRefs: [{name: "keycloak-service", port: 8080}]
					}]
				}
			}
		}

		"v1/ConfigMap": "keycloak/keycloak-realm": {
			apiVersion: "v1"
			kind:       "ConfigMap"
			metadata: {
				name:      "keycloak-realm"
				namespace: "keycloak"
			}
			data: {
				"realm.sh":          _script
				"user-profile.json": json.Marshal(_userProfile)
				"realm.json": json.Marshal(_config.realm.settings & _settings & {
					enabled:             bool | *true
					bruteForceProtected: true
				})
				admins: strings.Join([for Name, P in _config.people if P.admin != _|_ if P.admin {Name + "\n"}], "")
				for Name, P in _config.people {
					"person.\(Name).json": json.Marshal({
						username:      Name
						email:         P.email
						emailVerified: true
						if P.givenName != _|_ {firstName: P.givenName}
						if P.familyName != _|_ {lastName: P.familyName}
						enabled: [if P.disabled != _|_ {!P.disabled}, true][0]
					})
				}
			}
		}

		// Argo CD runs it at each sync, also when only the ConfigMap changed.
		"batch/v1/Job": "keycloak/keycloak-realm": {
			apiVersion: "batch/v1"
			kind:       "Job"
			metadata: {
				name:      "keycloak-realm"
				namespace: "keycloak"
				annotations: {
					"argocd.argoproj.io/hook":               "Sync"
					"argocd.argoproj.io/hook-delete-policy": "BeforeHookCreation"
				}
			}
			spec: {
				backoffLimit:          3
				activeDeadlineSeconds: 900
				template: {
					// No proxy of the mesh keeps the pod alive after its end.
					metadata: labels: "app.kubernetes.io/name": "keycloak-realm"
					spec: {
						restartPolicy:                "Never"
						automountServiceAccountToken: false
						securityContext: {
							runAsNonRoot: true
							runAsUser:    1000
							seccompProfile: type: "RuntimeDefault"
						}
						containers: [{
							name:  "realm"
							image: _image
							command: ["/bin/bash", "realm.sh"]
							workingDir: "/realm"
							env: [
								{name: "SERVER", value: "http://keycloak-service:8080"},
								{name: "REALM", value: Realm},
								{name: "CLIENT_ID", valueFrom: secretKeyRef: {name: _config.adminSecret, key: "client-id"}},
								{name: "KC_CLI_CLIENT_SECRET", valueFrom: secretKeyRef: {name: _config.adminSecret, key: "client-secret"}},
							]
							volumeMounts: [
								{name: "realm", mountPath: "/realm", readOnly: true},
								{name: "tmp", mountPath: "/tmp"},
							]
							resources: {
								requests: {cpu: "100m", memory: "128Mi"}
								limits: memory: "512Mi"
							}
							securityContext: {
								allowPrivilegeEscalation: false
								readOnlyRootFilesystem:   true
								capabilities: drop: ["ALL"]
							}
						}]
						volumes: [
							{name: "realm", configMap: name: "keycloak-realm"},
							{name: "tmp", emptyDir: {}},
						]
					}
				}
			}
		}
	}
}

// #Example is a config that renders, for the checks of this repository.
#Example: #Config & {
	hostname: "login.example.com"
	gateway: {name: "ingress", namespace: "istio-ingress"}
	replicas: 2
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
