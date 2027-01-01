@extern(embed)

// Package agent_substrate is Agent Substrate, which runs containers as actors: each in a sandbox of
// gVisor, asleep in a bucket while nobody uses it, and awake again on any node within seconds. The
// bucket is one of Cloud Storage, of Amazon S3, or of a store with the S3 API, such as the package rustfs. The
// database is outside of the package, such as one of CloudNativePG or one that does not run in the
// cluster.
//
// It needs Kubernetes 1.37 and the CRDs of packages.holos.run/agent-substrate/crds. No pod starts
// before somebody made the key pools with the commands in the README of the repository.
package agent_substrate

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/yaml"
	"list"
	"strings"
	"struct"

	"packages.holos.run/shape"
)

// #Config has the parameters of the package. The value that a comment names applies
// when nothing sets the parameter.
#Config: {
	// Default: "agent-substrate". It names the component, and none of the objects.
	name?: string

	// issuer is who signs the tokens of the ServiceAccounts of the cluster. `kubectl get --raw
	// /.well-known/openid-configuration` prints it.
	issuer!: {
		url!: =~"^https://"
		// private says that the API server signs with a certificate of the cluster and lets nobody
		// read the keys without a token. GKE and EKS publish them. Default: false
		private?: bool
	}

	// storage is the bucket that keeps the actors that sleep. Set gcs, aws or s3.
	storage!: struct.MinFields(1) & struct.MaxFields(1)
	storage!: {
		// gcs is a bucket of Cloud Storage. There is no key: the ServiceAccount
		// ate-system/ate-api-server acts as the Google service account by Workload Identity, and gives
		// each node a token for the one actor that it saves or wakes.
		gcs?: {
			bucket!: _#Bucket
			// serviceAccount is the email of a Google service account that may read and write the bucket.
			// ate-system/ate-api-server needs the role Service Account Token Creator on it.
			serviceAccount!: =~"^[^@\\s]+@[^@\\s]+$"
		}
		// aws is a bucket of Amazon S3, for a cluster of EKS. There is no key: each of the two ServiceAccounts
		// acts as a role of its own, which EKS gives to its pods by the annotation eks.amazonaws.com/role-arn.
		// Every node can read and write the files of every actor.
		aws?: {
			bucket!: _#Bucket
			// region is where the bucket is, such as "us-east-2".
			region!: =~"^[a-z]{2,}(-[a-z]+)+-[0-9]+$"
			// roles has the ARN of an IAM role for each ServiceAccount of ate-system that uses the bucket.
			// ate-api-server lists, copies and deletes files. atelet, on each node, reads and writes them.
			// README.md has the rights of each.
			roles!: {
				"ate-api-server"!: _#Role
				atelet!:           _#Role
			}
		}
		// s3 is a bucket of another store with the S3 API, such as the package rustfs.
		s3?: {
			bucket!: _#Bucket
			// Default: "us-east-1"
			region?: string
			// endpoint is the address of the store, such as "http://rustfs-svc.rustfs.svc:9000". The
			// bucket goes into the path, and not into the name of the host.
			endpoint!: =~"^https?://"
			// secret is the name of a Secret in the namespace ate-system with the keys access-key and
			// secret-key. Every node has these keys, so let them open this bucket alone.
			secret!: string
		}
	}

	// uploadDelay is how long the state of an actor that fell asleep is on its node alone. Whoever loses
	// the node in that time loses the state. A short delay saves an actor that wakes and sleeps often
	// each time. It is a number of seconds or minutes, from "1s" to "30m". Default: "5m"
	uploadDelay?: =~"^([1-9]|[1-9][0-9]{1,2}|1[0-7][0-9]{2}|1800)s$" | =~"^([1-9]|[12][0-9]|30)m$"

	// database is a PostgreSQL database that the user of the secret owns. The connection is always TLS.
	database!: {
		host!: string
		// Default: 5432
		port?: int & >0 & <65536
		// Default: "substrate"
		name?: string
		// secret is the name of a Secret in the namespace ate-system with the keys username and password.
		secret!: string
		// ca is the key of a Secret there with the certificate that the server trusts for the database,
		// and it trusts no other. The certificate of the database has to have the host as a name.
		ca!: {name!: string, key!: string}
		// poolSize is the most connections that one API server opens for requests. It opens up to six
		// more for itself, and an update runs one server more. Default: 4
		poolSize?: int & >=1
	}

	// workerPools have the workers that the actors run in, by name, in the namespace ate-workers. An
	// actor finds its workers by their labels. Default: none, and then no actor can wake.
	workerPools: [=~"^[a-z0-9]([-a-z0-9]*[a-z0-9])?$"]: {
		replicas!: int & >=0
		labels: [string]:   string
		requests: [string]: string | number
		// The actors of a worker share its limits. Without one for the memory, they can take all that the
		// node has.
		limits: [string]:       string | number
		nodeSelector: [string]: string
		tolerations?: [...{...}]
	}

	// callers are the programs that may reach an actor, by the SPIFFE ID of their pod, such as
	// "spiffe://cluster.local/ns/actors/sa/actors-server". `kubectl ate proxy` always can. Default: none
	callers?: [...=~"^spiffe://cluster\\.local/ns/[-a-z0-9]+/sa/[-a-z0-9.]+$"]

	// owners may do everything in Substrate. An owner is a ServiceAccount, such as
	// "system:serviceaccount:actors:actors-server", or the SPIFFE ID of a pod.
	// Default: ["system:serviceaccount:ate-system:ate-client"], for which `kubectl ate` makes a token.
	// So whoever can make a token or a pod in ate-system is an owner too.
	owners?: [_#Owner, ..._#Owner]

	// suspender adds the Deployment ate-system/ate-suspender with no pod. Scale it to one before you turn off
	// the cluster or its nodes: it puts each actor to sleep that is awake, and is ready when the bucket has
	// them all. Stop the router first, so that no request wakes one again. It is one more owner, and Argo CD
	// or somebody else has to take its pod away again. Default: false
	suspender?: bool

	// imageCredentials is the credential provider of the kubelet, with which the nodes also pull the
	// images of the actors. It opens the registry of the cloud, as the ServiceAccount ate-system/atelet
	// and not as the node. Both are paths on the node:
	//   GKE: "/etc/srv/kubernetes/cri_auth_config.yaml" and "/home/kubernetes/bin"
	//   EKS with Amazon Linux 2023: "/etc/eks/image-credential-provider/config.json" and
	//   "/etc/eks/image-credential-provider". Nobody has tried a private image there yet.
	// Default: none, for images that everybody can pull
	imageCredentials?: {config!: =~"^/", binaries!: =~"^/"}

	// workloads have the settings of the pods, by the two keys of an object. The values of upstream
	// apply when nothing sets them.
	workloads: "apps/v1/Deployment": {
		// Upstream: 2 replicas
		"ate-system/ate-api-server": _#Workload & {#containers: "ate-api-server" | "objectstore-plugin"}
		// Upstream: 1 replica
		"ate-system/ate-controller": _#Workload & {#containers: "ate-controller"}
		// Upstream: 2 replicas
		"ate-system/ate-idp-server": _#Workload & {#containers: "ate-idp-server"}
		// Upstream: 1 replica
		"ate-system/atenet-egress": _#Workload & {#containers: "envoy" | "ext-proc" | "sdsmint"}
		// Upstream: 1 replica
		"ate-system/atenet-router": _#Workload & {#containers: "atenet-router" | "envoy"}
		// Upstream: 1 replica
		"podcertificate-controller-system/podcertificate-controller": _#Workload & {#containers: "controller"}
	}
	// atelet runs on each node.
	workloads: "apps/v1/DaemonSet": "ate-system/atelet": _#Workload & {
		#containers: "atelet" | "objectstore-plugin"
		replicas?:   _|_
	}
}

_#Owner: =~"^(system:serviceaccount:[-a-z0-9]+:[-a-z0-9.]+|spiffe://cluster\\.local/ns/[-a-z0-9]+/sa/[-a-z0-9.]+)$"

_#Role: =~"^arn:aws[-a-z]*:iam::[0-9]{12}:role/[^\\s]+$"

_#Bucket: =~"^[a-z0-9][-a-z0-9._]*[a-z0-9]$"

_#Workload: {
	#containers: string
	replicas?:   int & >=0
	nodeSelector: [string]: string
	// They come on top of the ones of upstream.
	tolerations?: [...{...}]
	containers: [#containers]: {
		image?: string
		requests: [string]: string | number | null
		limits: [string]:   string | number | null
	}
}

// _upstream has the objects of upstream by the names of the files, as upstream.sh wrote them.
_upstream: _ @embed(glob="upstream/*.yaml")

// _keep is for the namespaces, since the key pools in them have no other copy.
_keep: "argocd.argoproj.io/sync-options": "Prune=false,Delete=false"

_namespace:        "ate-system"
_workersNamespace: "ate-workers"

#Component: {
	_name: [if _config.name != _|_ {_config.name}, "agent-substrate"][0]
	_config: _

	let Bucket = {
		location:       string
		serviceAccount: string
		env: [...]
		// The annotations of the ServiceAccounts that use the bucket, by name.
		annotations: [string]: [string]: string
		if _config.storage.gcs != _|_ {
			location:       "gs://\(_config.storage.gcs.bucket)/"
			serviceAccount: _config.storage.gcs.serviceAccount
			env: [{name: "ATE_STORAGE_BACKEND", value: "gcs"}]
		}
		if _config.storage.aws != _|_ {
			let AWS = _config.storage.aws
			location:       "s3://\(AWS.bucket)/"
			serviceAccount: ""
			env: [
				{name: "ATE_STORAGE_BACKEND", value: "s3"},
				{name: "AWS_REGION", value: AWS.region},
				// Without this, a pod that started without its role could take the role of the node.
				{name: "AWS_EC2_METADATA_DISABLED", value: "true"},
			]
			for Name, ARN in AWS.roles {annotations: (Name): {
				"eks.amazonaws.com/role-arn": ARN
				// Otherwise a token is good for a day.
				"eks.amazonaws.com/token-expiration": "3600"
			}}
		}
		if _config.storage.s3 != _|_ {
			let S3 = _config.storage.s3
			location:       "s3://\(S3.bucket)/"
			serviceAccount: ""
			env: [
				{name: "ATE_STORAGE_BACKEND", value: "s3"},
				{name: "AWS_REGION", value: [if S3.region != _|_ {S3.region}, "us-east-1"][0]},
				{name: "AWS_ENDPOINT_URL", value: S3.endpoint},
				{name: "AWS_S3_USE_PATH_STYLE", value: "true"},
				{name: "AWS_ACCESS_KEY_ID", valueFrom: secretKeyRef: {name: S3.secret, key: "access-key"}},
				{name: "AWS_SECRET_ACCESS_KEY", valueFrom: secretKeyRef: {name: S3.secret, key: "secret-key"}},
			]
		}
	}

	let DB = _config.database
	let Connection = "postgresql://\(DB.host):\([if DB.port != _|_ {DB.port}, 5432][0])/\([if DB.name != _|_ {DB.name}, "substrate"][0])?sslmode=verify-full&sslrootcert=/run/postgres-server-ca/server-ca.pem"
	let User = {valueFrom: secretKeyRef: {name: DB.secret, key: "username"}}

	let Suspender = [if _config.suspender != _|_ {_config.suspender}, false][0]
	let Owners = list.Concat([
		[if _config.owners != _|_ {_config.owners}, ["system:serviceaccount:ate-system:ate-client"]][0],
		[if Suspender {_suspenderOwner}],
	])
	let Callers = list.Concat([
		// The identity that kubectl ate proxy gives itself. That takes the right to make a
		// PodCertificateRequest in ate-system, which is worth as much as the right to all of Substrate.
		["spiffe://cluster.local/ns/ate-system/sa/atenet-client"],
		[if _config.callers != _|_ {_config.callers}, []][0],
	])

	let ImageCredentials = {
		config:   "image-credential-provider-config"
		binaries: "image-credential-provider-bin"
	}

	// _changes are what the package changes in the pods of upstream.
	_changes: [string]: [string]: _#Change
	_changes: "apps/v1/Deployment": {
		"ate-system/ate-api-server": {
			// Only objectstore-plugin uses the bucket, so EKS gives no other container the token of the role.
			if _config.storage.aws != _|_ {podAnnotations: "eks.amazonaws.com/skip-containers": "ate-api-server"}
			containers: "ate-api-server": {
				args: ["--authz-bootstrap-owners=" + strings.Join(Owners, ",")]
				env: [
					// The server takes the user and the password from the variables of PostgreSQL, so neither has
					// to fit into a URL. The user owns the database, so it is both of the roles.
					{name: "PGUSER", User},
					{name: "PGPASSWORD", valueFrom: secretKeyRef: {name: DB.secret, key: "password"}},
					{name: "ATE_API_POSTGRES_READ_WRITE_ROLE", User},
					{name: "ATE_API_POSTGRES_OWNER_ROLE", User},
				]
			}
			containers: "objectstore-plugin": env: Bucket.env
			volumes: "postgres-server-ca": secret: {
				secretName: DB.ca.name
				items: [{key: DB.ca.key, path: "server-ca.pem"}]
			}
		}
		"ate-system/ate-idp-server": containers: "ate-idp-server": args: ["--issuer=" + _data["ate-api-server-envvars"].ATE_API_ACTOR_JWT_ISSUER]
		"ate-system/atenet-router": containers: "atenet-router": args: ["--ingress-allowed-spiffe-ids=" + strings.Join(Callers, ",")]
	}
	_changes: "apps/v1/DaemonSet": "ate-system/atelet": {
		// The credential provider of the node signs in to ECR with the role, and atelet runs it.
		if _config.storage.aws != _|_ if _config.imageCredentials == _|_ {podAnnotations: "eks.amazonaws.com/skip-containers": "atelet"}
		containers: atelet: {
			if _config.uploadDelay != _|_ {args: ["--snapshot-upload-delay=" + _config.uploadDelay]}
			if _config.imageCredentials == _|_ {
				dropArgs: "^--image-credential-provider-"
				dropMounts: [for _, V in ImageCredentials {V}]
			}
		}
		containers: "objectstore-plugin": env: Bucket.env
		if _config.imageCredentials == _|_ {dropVolumes: [for _, V in ImageCredentials {V}]}
		if _config.imageCredentials != _|_ {
			volumes: (ImageCredentials.config): hostPath: {path: _config.imageCredentials.config, type: "File"}
			volumes: (ImageCredentials.binaries): hostPath: {path: _config.imageCredentials.binaries, type: "Directory"}
		}
	}

	// _data has the settings of the programs, by the name of the ConfigMap.
	_data: {
		"atenet-egress":              _upstream["upstream/ConfigMap_atenet-egress.yaml"].data
		"atenet-router-envoy-config": _upstream["upstream/ConfigMap_atenet-router-envoy-config.yaml"].data
		// No program sends its metrics or traces anywhere, and each serves /metrics on a port of its own.
		// The logs go to the output of the container.
		"ate-otel-config": {
			OTEL_TRACES_EXPORTER:             "none"
			OTEL_METRICS_EXPORTER:            "prometheus"
			OTEL_LOGS_EXPORTER:               "console"
			ATE_WORKER_OTEL_TRACES_EXPORTER:  "none"
			ATE_WORKER_OTEL_METRICS_EXPORTER: "none"
			ATE_WORKER_OTEL_LOGS_EXPORTER:    "none"
		}
		"ate-api-config": "apiconfig.textproto": "logging: {\n  level: \"info\"\n}\n"
		"ate-api-authentication": "authentication.yaml": yaml.Marshal({
			jwtProviders: [{
				name:   "kubernetes"
				issuer: _config.issuer.url
				audiences: ["api.ate-system.svc"]
				if _config.issuer.private != _|_ if _config.issuer.private {
					certificateAuthorityFile: "/var/run/secrets/kubernetes.io/serviceaccount/ca.crt"
					discoveryTokenFile:       "/var/run/secrets/kubernetes.io/serviceaccount/token"
				}
			}]
		})
		"ate-api-server-envvars": {
			ATE_API_POSTGRES_READ_WRITE_CONNECTION_STRING: Connection
			ATE_API_POSTGRES_OWNER_CONNECTION_STRING:      Connection
			ATE_API_POSTGRES_SCHEMA:                       "substrate"
			ATE_API_POSTGRES_POOL_MAX_CONNS:               "\([if DB.poolSize != _|_ {DB.poolSize}, 4][0])"
			ATE_API_ACTOR_JWT_ISSUER:                      "https://idp.ate-system.svc"
			ATE_API_SNAPSHOT_LOCATION:                     Bucket.location
			ATE_API_SNAPSHOT_TRANSFER_SERVICE_ACCOUNT:     Bucket.serviceAccount
		}
	}

	_resources: {
		for File, O in _upstream if O.kind != "ConfigMap" {
			let Namespaced = [if O.metadata.namespace != _|_ {"\(O.metadata.namespace)/\(O.metadata.name)"}, O.metadata.name][0]
			let Kind = "\(O.apiVersion)/\(O.kind)"
			(Kind): (Namespaced): [
				if _config.workloads[Kind][Namespaced] != _|_ {
					(_#Pods & {
						object:   O
						settings: _config.workloads[Kind][Namespaced]
						change: _#Change & [if _changes[Kind][Namespaced] != _|_ {_changes[Kind][Namespaced]}, {}][0]
						data: _data
					}).out
				},
				if O.kind == "ServiceAccount" if Bucket.annotations[O.metadata.name] != _|_ {
					O & {metadata: annotations: Bucket.annotations[O.metadata.name]}
				},
				if O.kind == "Namespace" {
					O & {metadata: annotations: _keep}
				},
				O,
			][0]
		}

		// atelet needs directories of the node.
		"v1/Namespace": (_namespace): metadata: labels: "pod-security.kubernetes.io/enforce": "privileged"

		for Name, Data in _data {
			"v1/ConfigMap": "\(_namespace)/\(Name)": {
				apiVersion: "v1"
				kind:       "ConfigMap"
				metadata: {
					name:      Name
					namespace: _namespace
				}
				data: Data
			}
		}

		if Suspender {_suspender}

		if len(_config.workerPools) > 0 {
			"v1/Namespace": (_workersNamespace): {
				apiVersion: "v1"
				kind:       "Namespace"
				metadata: {
					name: _workersNamespace
					// A worker makes the sandboxes, which takes more rights than the other levels give.
					labels: "pod-security.kubernetes.io/enforce": "privileged"
				}
			}
		}
		for Name, P in _config.workerPools {
			"ate.dev/v1/WorkerPool": "\(_workersNamespace)/\(Name)": {
				apiVersion: "ate.dev/v1"
				kind:       "WorkerPool"
				metadata: {
					name:      Name
					namespace: _workersNamespace
					if len(P.labels) > 0 {labels: P.labels}
				}
				spec: {
					replicas:    P.replicas
					workerImage: _images["ateworker-gvisor"]
					sandboxClasses: [{name: "gvisor"}]
					template: {
						resources: {
							if len(P.requests) > 0 {requests: P.requests}
							if len(P.limits) > 0 {limits: P.limits}
						}
						if len(P.nodeSelector) > 0 {nodeSelector: P.nodeSelector}
						if P.tolerations != _|_ {tolerations: P.tolerations}
					}
				}
			}
		}
	}
}

// _#Change is a change of the pods of a workload, by the names of the containers and volumes.
_#Change: {
	containers: [string]: {
		args: [...string]
		// A variable takes the place of one with the same name.
		env: [...{name: string, ...}]
		// Upstream's arguments that match go away.
		dropArgs: string | *"^$"
		dropMounts: [...string]
	}
	// A volume keeps its name, and nothing else.
	volumes: [string]: {...}
	dropVolumes: [...string]
	podAnnotations: [string]: string
}

// _#Pods is a workload of upstream with the settings of a site and the changes of the package.
_#Pods: {
	object:   _
	settings: _
	change:   _#Change
	data: [string]: [string]: string

	let Spec = object.spec.template.spec
	let Containers = {
		in: [...]
		out: [for C in in {
			let Set = [if settings.containers[C.name] != _|_ {settings.containers[C.name]}, {requests: {}, limits: {}}][0]

			// A container without a change gets the pattern of _#Change.
			let New = {change.containers, (C.name): _}[C.name]
			let Env = {for E in New.env {(E.name): true}}
			for K, V in C if !list.Contains(["image", "args", "env", "volumeMounts", "resources"], K) {(K): V}
			image: [if Set.image != _|_ {Set.image}, _placeholders[C.image]][0]
			if C.args != _|_ {args: list.Concat([[for A in C.args if A !~ New.dropArgs {A}], New.args])}
			if C.env != _|_ {env: list.Concat([[for E in C.env if Env[E.name] == _|_ {E}], New.env])}
			if C.volumeMounts != _|_ {volumeMounts: [for M in C.volumeMounts if !list.Contains(New.dropMounts, M.name) {M}]}
			let Resources = (shape.#ContainerResources & {config: {requests: Set.requests, limits: Set.limits}, upstream: [if C.resources != _|_ {C.resources}, {}][0]}).out
			if len(Resources) > 0 {resources: Resources}
		}]
	}

	// Reads has the ConfigMaps of the pods. No program reads one again after its start, so a hash of
	// their data replaces the pods when one changes.
	let Reads = {
		for L in ["containers", "initContainers"] if Spec[L] != _|_ for C in Spec[L] if C.envFrom != _|_ for E in C.envFrom if E.configMapRef != _|_ {(E.configMapRef.name): true}
		for V in Spec.volumes if V.configMap != _|_ {(V.configMap.name): true}
	}
	let Settings = {for Name, Data in data if Reads[Name] != _|_ {(Name): Data}}

	out: {
		for K, V in object if K != "spec" {(K): V}
		spec: {
			for K, V in object.spec if K != "replicas" && K != "template" {(K): V}
			if object.kind == "Deployment" {replicas: [if settings.replicas != _|_ {settings.replicas}, object.spec.replicas][0]}
			template: {
				metadata: {
					object.spec.template.metadata
					if len(change.podAnnotations) > 0 {annotations: change.podAnnotations}
					if len(Settings) > 0 {annotations: "holos.run/config-hash": strings.SliceRunes(hex.Encode(sha256.Sum256(json.Marshal(Settings))), 0, 16)}
				}
				spec: {
					for K, V in Spec if !list.Contains(["containers", "initContainers", "volumes", "nodeSelector", "tolerations"], K) {(K): V}
					containers: (Containers & {in: Spec.containers}).out
					if Spec.initContainers != _|_ {initContainers: (Containers & {in: Spec.initContainers}).out}
					volumes: [for V in Spec.volumes if !list.Contains(change.dropVolumes, V.name) {[
						if change.volumes[V.name] != _|_ {{name: V.name} & change.volumes[V.name]},
						V,
					][0]}]
					let Selector = {
						if Spec.nodeSelector != _|_ {Spec.nodeSelector}
						settings.nodeSelector
					}
					if len(Selector) > 0 {nodeSelector: Selector}
					let Tolerations = list.Concat([
						[if Spec.tolerations != _|_ {Spec.tolerations}, []][0],
						[if settings.tolerations != _|_ {settings.tolerations}, []][0],
					])
					if len(Tolerations) > 0 {tolerations: Tolerations}
				}
			}
		}
	}
}

// #Example is a config that renders, for the checks of this repository.
#Example: #Config & {
	issuer: {url: "https://kubernetes.default.svc.cluster.local", private: true}
	storage: s3: {
		bucket:   "substrate"
		endpoint: "http://rustfs-svc.rustfs.svc:9000"
		secret:   "rustfs-substrate"
	}
	uploadDelay: "2s"
	database: {
		host:   "substrate-db-rw.ate-system.svc"
		name:   "app"
		secret: "substrate-db-app"
		ca: {name: "substrate-db-ca", key: "ca.crt"}
	}
	workerPools: default: {
		replicas: 2
		labels: "example.com/pool": "actors"
		requests: memory:           "4Gi"
		limits: memory:             "4Gi"
	}
	callers: ["spiffe://cluster.local/ns/actors/sa/actors-server"]
	suspender: true
}
