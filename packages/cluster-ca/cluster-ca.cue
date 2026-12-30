// Package cluster_ca is the certificate authority of a cluster. cert-manager
// makes its key in the cluster, so each cluster has another one.
//
// Other packages use it by the name of its ClusterIssuer, cluster-ca. It needs
// the package cert-manager, whose namespace holds the key.
package cluster_ca

// #Config has the parameters of the package. The value that a comment names
// applies when nothing sets the parameter.
#Config: {
	// Default: "cluster-ca". It names the component, and not the ClusterIssuer.
	name?: string

	// privateKey is the key of the CA. #Component says which ones are allowed: for
	// now P-384 alone, until cert-manager issues ML-DSA without an alpha gate.
	//
	// cert-manager keeps the key when it renews the CA, so certificates that the CA
	// issued before stay good. To replace the key, also delete the Secret
	// cert-manager/cluster-ca, and issue every certificate again.
	privateKey: {
		// Default: "ECDSA"
		algorithm?: string
		// Default: 384
		size?: int
	}
}

#Component: {
	_name: [if _config.name != _|_ {_config.name}, "cluster-ca"][0]
	_config: _
	_resources: {
		// The CA signs itself. This issuer is in one namespace, since nothing else
		// should use it.
		"cert-manager.io/v1/Issuer": "cert-manager/cluster-ca-bootstrap": {
			apiVersion: "cert-manager.io/v1"
			kind:       "Issuer"
			metadata: {
				name:      "cluster-ca-bootstrap"
				namespace: "cert-manager"
			}
			spec: selfSigned: {}
		}
		"cert-manager.io/v1/Certificate": "cert-manager/cluster-ca": {
			apiVersion: "cert-manager.io/v1"
			kind:       "Certificate"
			metadata: {
				name:      "cluster-ca"
				namespace: "cert-manager"
			}
			spec: {
				isCA:       true
				commonName: "cluster-ca"
				secretName: "cluster-ca"
				duration:   "87600h" // ten years
				privateKey: {
					algorithm: [if _config.privateKey.algorithm != _|_ {_config.privateKey.algorithm}, "ECDSA"][0]
					size: [if _config.privateKey.size != _|_ {_config.privateKey.size}, 384][0]
					rotationPolicy: "Never"
				}
				issuerRef: {
					group: "cert-manager.io"
					kind:  "Issuer"
					name:  "cluster-ca-bootstrap"
				}
			}
		}
		"cert-manager.io/v1/ClusterIssuer": "cluster-ca": {
			apiVersion: "cert-manager.io/v1"
			kind:       "ClusterIssuer"
			metadata: name: "cluster-ca"
			spec: ca: secretName: "cluster-ca"
		}
	}
}
