package convert

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"go.yaml.in/yaml/v3"
)

// withOptions adds options to the package in dir.
func withOptions(t *testing.T, dir string, options map[string]Option) string {
	t.Helper()
	path := filepath.Join(dir, specFile)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var spec map[string]any
	if err := yaml.Unmarshal(b, &spec); err != nil {
		t.Fatal(err)
	}
	m := map[string]any{}
	for name, o := range options {
		parameters := map[string]any{}
		for path, p := range o.Parameters {
			parameters[path] = map[string]any{"pattern": p.Pattern}
		}
		m[name] = map[string]any{"description": o.Description, "values": o.Values, "parameters": parameters}
	}
	spec["helm"].(map[string]any)["options"] = m
	if b, err = yaml.Marshal(spec); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestOptions has options that change a list and a field, a text, and whether an object
// is there. Each combination has to give what the chart does, with the parameters too.
func TestOptions(t *testing.T) {
	dir := withOptions(t, demo(t, nil, "port"), map[string]Option{
		"node-port": {Description: "Opens a port on each node.", Values: map[string]any{"serviceType": "NodePort"}},
		"plain":     {Description: "Turns the feature off.", Values: map[string]any{"feature": false}},
		"tls": {Description: "Asks for a certificate.", Values: map[string]any{
			"certificate": map[string]any{"privateKey": map[string]any{"algorithm": "ECDSA", "size": 384}},
		}},
	})
	mustRun(t, dir)

	for _, on := range []map[string]bool{
		{}, {"node-port": true}, {"plain": true}, {"tls": true},
		{"node-port": true, "plain": true}, {"node-port": true, "tls": true}, {"plain": true, "tls": true},
		{"node-port": true, "plain": true, "tls": true},
		{"node-port": false, "plain": true, "tls": false},
	} {
		options, err := json.Marshal(on)
		if err != nil {
			t.Fatal(err)
		}
		objs, err := renderPackage(t, dir, fmt.Sprintf("config: {values: port: 9090, options: %s}", options))
		if err != nil {
			t.Fatalf("%s: %v", options, err)
		}

		service := objs["v1/Service"]["demo/demo"]
		wantType, wantPorts := "ClusterIP", 1
		if on["node-port"] {
			wantType, wantPorts = "NodePort", 2
		}
		if got := get(t, service, "spec.type"); got != wantType {
			t.Errorf("%s: the type is %v, want %s", options, got, wantType)
		}
		ports := get(t, service, "spec.ports").([]any)
		if len(ports) != wantPorts || fmt.Sprint(ports[0]) != "map[port:9090]" {
			t.Errorf("%s: the ports are %v", options, ports)
		}

		// YAML reads on and off as a bool.
		if got := get(t, objs["v1/ConfigMap"]["demo/demo"], "data.feature"); got != !on["plain"] {
			t.Errorf("%s: the feature is %v", options, got)
		}
		if _, ok := objs["cert-manager.io/v1/Certificate"]["demo"]; ok != on["tls"] {
			t.Errorf("%s: a certificate: %t", options, ok)
		}
	}

	_, err := renderPackage(t, dir, "config: options: coffee: true")
	wantError(t, err, "not allowed")
}

func TestRefusesOptions(t *testing.T) {
	name := map[string]any{"certificate": map[string]any{"commonName": "example.com"}}
	dir := withOptions(t, demo(t, nil), map[string]Option{
		"a": {Description: "It does.", Values: name, Parameters: map[string]Parameter{"certificate.commonName": {}}},
		"b": {Description: "It does too.", Values: name},
	})
	_, err := Run(context.Background(), Options{ResolveImage: testDigest, Dir: dir})
	wantError(t, err, "option b: it sets the parameter certificate.commonName of the option a")

	for _, name := range []string{"a.b", "_a", "#a"} {
		dir := withOptions(t, demo(t, nil), map[string]Option{name: {Description: "It does.", Values: map[string]any{"feature": false}}})
		_, err := Run(context.Background(), Options{ResolveImage: testDigest, Dir: dir})
		wantError(t, err, "its name must match")
	}
	for _, test := range []struct {
		want   string
		option Option
	}{
		{"option x: it needs a description", Option{Description: "", Values: map[string]any{"feature": false}}},
		{"option x: it sets the parameter port", Option{Description: "It does.", Values: map[string]any{"port": 1}}},
		{"option x: parameter certificate.commonName: it is required, so give an example in the values",
			Option{Description: "It does.", Values: map[string]any{"feature": false}, Parameters: map[string]Parameter{"certificate.commonName": {}}}},
		{"option x changes nothing", Option{Description: "It does not.", Values: map[string]any{"coffee": true}}},
		{"with the options x: v1/Secret demo has content", Option{Description: "It does.", Values: map[string]any{"makeSecret": true}}},
	} {
		dir := withOptions(t, demo(t, nil, "port"), map[string]Option{"x": test.option})
		_, err := Run(context.Background(), Options{ResolveImage: testDigest, Dir: dir})
		wantError(t, err, test.want)
	}
}

// TestOptionParameters has an option with values that only a site knows. The option does not
// render without them, and a site that leaves it off can't set them.
func TestOptionParameters(t *testing.T) {
	tls := Option{
		Description: "Asks for a certificate.",
		Values: map[string]any{"certificate": map[string]any{
			"commonName": "example.com", "revisionHistoryLimit": 1,
			"privateKey": map[string]any{"algorithm": "ECDSA", "size": 384},
		}},
		Parameters: map[string]Parameter{"certificate.commonName": {Pattern: "^[a-zA-Z0-9.]+$"}, "certificate.revisionHistoryLimit": {}},
	}
	plain := Option{Description: "Turns the feature off.", Values: map[string]any{"feature": false}}
	// The parameter port is there too, and then none that an option does not have.
	for _, params := range [][]string{{"port"}, nil} {
		dir := withOptions(t, demo(t, nil, params...), map[string]Option{"tls": tls, "plain": plain})
		mustRun(t, dir)
		if _, err := Check(context.Background(), dir, nil); err != nil {
			t.Errorf("check: %v", err)
		}
		if err := Render(dir, nil); err != nil {
			t.Errorf("render: %v", err)
		}

		for _, options := range []string{`{}`, `plain: true`} {
			objs, err := renderPackage(t, dir, "config: options: "+options)
			if err != nil {
				t.Fatalf("%s: %v", options, err)
			}
			if objs["cert-manager.io/v1/Certificate"] != nil {
				t.Errorf("%s: there is a certificate", options)
			}
		}

		for _, options := range []string{
			`tls: certificate: {commonName: "a.example.com", revisionHistoryLimit: 3}`,
			`{plain: true, tls: certificate: {commonName: "a.example.com", revisionHistoryLimit: 3}}`,
		} {
			objs, err := renderPackage(t, dir, "config: options: "+options)
			if err != nil {
				t.Fatalf("%s: %v", options, err)
			}
			spec := get(t, objs["cert-manager.io/v1/Certificate"]["demo"], "spec").(map[string]any)
			if spec["commonName"] != "a.example.com" || fmt.Sprint(spec["revisionHistoryLimit"]) != "3" {
				t.Errorf("%s: the certificate has %v", options, spec)
			}
		}

		for options, want := range map[string]string{
			`tls: {}`: "commonName",
			`tls: certificate: commonName: "a.example.com"`:                                          "revisionHistoryLimit",
			`tls: certificate: revisionHistoryLimit: 3`:                                              "commonName",
			`tls: certificate: {commonName: "a b", revisionHistoryLimit: 3}`:                         "commonName",
			`tls: certificate: {commonName: "a.example.com", revisionHistoryLimit: 3, coffee: true}`: "not allowed",
			`tls: true`: "mismatched types",
		} {
			_, err := renderPackage(t, dir, "config: options: "+options)
			wantError(t, err, want)
		}
	}
}

// TestCiliumClusterPool is for the option that lets Cilium give each node its range of pod
// addresses. Without it the mode is kubernetes.
func TestCiliumClusterPool(t *testing.T) {
	serveShape(t)
	dir := shaped(t, "cilium")
	config := func(options string) (map[string]any, error) {
		objs, err := renderPackage(t, dir, `config: {values: k8sServiceHost: "api.example.com", options: `+options+`}`)
		if err != nil {
			return nil, err
		}
		return get(t, objs["v1/ConfigMap"]["kube-system/cilium-config"], "data").(map[string]any), nil
	}

	data, err := config(`{}`)
	if err != nil {
		t.Fatal(err)
	}
	if data["ipam"] != "kubernetes" || data["cluster-pool-ipv4-cidr"] != nil || data["cluster-pool-ipv4-mask-size"] != nil {
		t.Errorf("without the option: %v, %v and %v", data["ipam"], data["cluster-pool-ipv4-cidr"], data["cluster-pool-ipv4-mask-size"])
	}

	for _, cidr := range []string{"10.10.0.0/16", "10.10.0.0/16 10.11.0.0/16"} {
		if data, err = config(fmt.Sprintf(`clusterPool: ipam: operator: {clusterPoolIPv4PodCIDRList: %q, clusterPoolIPv4MaskSize: 25}`, cidr)); err != nil {
			t.Fatal(err)
		}
		if data["ipam"] != "cluster-pool" || data["cluster-pool-ipv4-cidr"] != cidr || data["cluster-pool-ipv4-mask-size"] != "25" {
			t.Errorf("%s: %v, %v and %v", cidr, data["ipam"], data["cluster-pool-ipv4-cidr"], data["cluster-pool-ipv4-mask-size"])
		}
	}

	for options, want := range map[string]string{
		// The error names one of the two.
		`clusterPool: {}`: "clusterPoolIPv4MaskSize",
		`clusterPool: ipam: operator: clusterPoolIPv4PodCIDRList: "10.10.0.0/16"`:                              "clusterPoolIPv4MaskSize",
		`clusterPool: ipam: operator: clusterPoolIPv4MaskSize: 24`:                                             "clusterPoolIPv4PodCIDRList",
		`clusterPool: ipam: operator: {clusterPoolIPv4PodCIDRList: "10.10.0.0", clusterPoolIPv4MaskSize: 24}`:  "clusterPoolIPv4PodCIDRList",
		`clusterPool: ipam: operator: {clusterPoolIPv4PodCIDRList: "fd00::/104", clusterPoolIPv4MaskSize: 24}`: "clusterPoolIPv4PodCIDRList",
	} {
		_, err := config(options)
		wantError(t, err, want)
	}
}

// TestNetworkCiliumResources is for the package that a person wrote inside network-cilium.
// It has the interface of the others.
func TestNetworkCiliumResources(t *testing.T) {
	serveShape(t)
	dir := filepath.Join(shaped(t, "network-cilium"), "resources")
	objs, err := renderPackage(t, dir, `config: loadBalancerIPPools: two: blocks: [{cidr: "192.0.2.32/28"}, {start: "192.0.2.50", stop: "192.0.2.51"}]`)
	if err != nil {
		t.Fatal(err)
	}
	if got := get(t, objs["cilium.io/v2/CiliumLoadBalancerIPPool"]["two"], "spec.blocks"); len(got.([]any)) != 2 {
		t.Errorf("the blocks are %v", got)
	}
	for _, bad := range []string{
		`loadBalancerIPPools: two: blocks: []`,
		`loadBalancerIPPools: two: blocks: [{cidr: "192.0.2.32/28"}, {strat: "192.0.2.50", stop: "192.0.2.51"}]`,
		`l2AnnouncementPolicies: two: interfaces: ["^eth0$", 3]`,
	} {
		if _, err := renderPackage(t, dir, "config: "+bad); err == nil {
			t.Errorf("%s: no error", bad)
		}
	}
}
