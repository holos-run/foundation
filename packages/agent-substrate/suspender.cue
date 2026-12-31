@extern(embed)

package agent_substrate

_suspend: _ @embed(file="suspend.sh", type=text)

_suspenderImages: {
	grpcurl: "docker.io/fullstorydev/grpcurl:v1.9.3-alpine@sha256:4614424ed58e9b9837c48b6b8eadb9ef40491d5af3499bcc8b378e9c64a9e4a9"
	jq:      "ghcr.io/jqlang/jq:1.8.1@sha256:4f34c6d23f4b1372ac789752cc955dc67c2ae177eb1b5860b75cdc5091ce6f91"
}

_suspenderOwner: "system:serviceaccount:\(_namespace):ate-suspender"

// _suspender puts every actor to sleep while it has a pod. It has none until somebody scales it, so that takes
// the right to scale a Deployment, and none in Substrate.
_suspender: {
	let Meta = {
		name:      "ate-suspender"
		namespace: _namespace
	}
	let Labels = {app: Meta.name}

	"v1/ServiceAccount": "\(_namespace)/\(Meta.name)": {
		apiVersion:                   "v1"
		kind:                         "ServiceAccount"
		metadata:                     Meta
		automountServiceAccountToken: false
	}
	"v1/ConfigMap": "\(_namespace)/\(Meta.name)": {
		apiVersion: "v1"
		kind:       "ConfigMap"
		metadata:   Meta
		data: "suspend.sh": _suspend
	}
	// On top of the policy ate-api-server of upstream.
	"networking.k8s.io/v1/NetworkPolicy": "\(_namespace)/\(Meta.name)": {
		apiVersion: "networking.k8s.io/v1"
		kind:       "NetworkPolicy"
		metadata:   Meta
		spec: {
			podSelector: matchLabels: app: "ate-api-server"
			policyTypes: ["Ingress"]
			ingress: [{
				from: [{podSelector: matchLabels: Labels}]
				ports: [{port: 443, protocol: "TCP"}]
			}]
		}
	}
	"apps/v1/Deployment": "\(_namespace)/\(Meta.name)": {
		apiVersion: "apps/v1"
		kind:       "Deployment"
		metadata:   Meta
		spec: {
			replicas: 0
			selector: matchLabels: Labels
			template: {
				metadata: labels: Labels
				spec: {
					serviceAccountName:           Meta.name
					automountServiceAccountToken: false
					securityContext: {
						runAsNonRoot: true
						runAsUser:    65532
						runAsGroup:   65532
						seccompProfile: type: "RuntimeDefault"
					}
					containers: [{
						name:  "suspend"
						image: _suspenderImages.grpcurl
						command: ["/ate/suspend.sh"]
						resources: requests: {cpu: "10m", memory: "32Mi"}
						securityContext: {
							allowPrivilegeEscalation: false
							readOnlyRootFilesystem:   true
							capabilities: drop: ["ALL"]
						}
						// Ready says that each actor sleeps in the bucket.
						readinessProbe: {
							exec: command: ["test", "-e", "/tmp/asleep"]
							periodSeconds:    2
							failureThreshold: 1
						}
						volumeMounts: [
							{name: "script", mountPath: "/ate", readOnly: true},
							{name: "jq", mountPath: "/jq", readOnly: true},
							{name: "api", mountPath: "/run/ate", readOnly: true},
							{name: "tmp", mountPath: "/tmp"},
						]
					}]
					volumes: [
						{name: "script", configMap: {name: Meta.name, defaultMode: 0o555}},
						// The image has jq as its one file.
						{name: "jq", image: reference: _suspenderImages.jq},
						{name: "api", projected: sources: [
							{serviceAccountToken: {audience: "api.ate-system.svc", expirationSeconds: 3600, path: "token"}},
							{clusterTrustBundle: {
								signerName: "servicedns.podcert.ate.dev/identity"
								labelSelector: matchLabels: "podcert.ate.dev/canarying": "live"
								path: "ca.crt"
							}},
						]},
						{name: "tmp", emptyDir: {}},
					]
				}
			}
		}
	}
}
