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
		m[name] = map[string]any{"description": o.Description, "values": o.Values}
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
		"node-port": {"Opens a port on each node.", map[string]any{"serviceType": "NodePort"}},
		"plain":     {"Turns the feature off.", map[string]any{"feature": false}},
		"tls": {"Asks for a certificate.", map[string]any{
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
	for _, name := range []string{"a.b", "_a", "#a"} {
		dir := withOptions(t, demo(t, nil), map[string]Option{name: {"It does.", map[string]any{"feature": false}}})
		_, err := Run(context.Background(), Options{ResolveImage: testDigest, Dir: dir})
		wantError(t, err, "its name must match")
	}
	for _, test := range []struct {
		want   string
		option Option
	}{
		{"option x: it needs a description", Option{"", map[string]any{"feature": false}}},
		{"option x: it sets the parameter port", Option{"It does.", map[string]any{"port": 1}}},
		{"option x changes nothing", Option{"It does not.", map[string]any{"coffee": true}}},
		{"with the options x: v1/Secret demo has content", Option{"It does.", map[string]any{"makeSecret": true}}},
	} {
		dir := withOptions(t, demo(t, nil, "port"), map[string]Option{"x": test.option})
		_, err := Run(context.Background(), Options{ResolveImage: testDigest, Dir: dir})
		wantError(t, err, test.want)
	}
}

// TestNetworkCiliumResources is for the package that a person wrote inside network-cilium.
// It has the interface of the others.
func TestNetworkCiliumResources(t *testing.T) {
	const dir = "../packages/network-cilium/resources"
	checkComponentCopy(t, dir, "resources")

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
