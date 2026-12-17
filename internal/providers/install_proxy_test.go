package providers

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/services"
)

func proxyInstall(t *testing.T, credentials string, noProxy []string) (clusterInstall, object, map[string][]byte) {
	t.Helper()
	rt := platformRuntime(t)
	proxy := rt.index["Proxy/default"].Spec.(*api.ProxySpec)
	proxy.External.CredentialsRef = credentials
	profile := rt.index["EgressProfile/platform"].Spec.(*api.EgressProfileSpec)
	profile.NoProxy = noProxy
	rt.read = func(ref, _ string) (map[string][]byte, map[string][]byte, error) {
		if ref != "proxy-login" {
			return nil, nil, errors.New("unexpected secret")
		}
		return map[string][]byte{"username": []byte("user@lab"), "password": []byte("p:ss/w rd")}, nil, nil
	}
	install := object{"baseDomain": "clusters.example.test", "networking": object{"machineNetwork": []object{{"cidr": "192.0.2.0/24"}, {"cidr": "198.51.100.0/24"}}}}
	return clusterInstall{runtime: rt, name: "ocp-east"}, install, map[string][]byte{}
}

func TestInstallProxyLendsItsCredentialAndDerivesTheBypass(t *testing.T) {
	// Proves: OPENSHIFT-64
	d, install, parts := proxyInstall(t, "proxy-login", []string{"*.corp.example.test", "203.0.113.7"})
	config, build, _, request, err := d.installProxy("platform", install, parts)
	if err != nil {
		t.Fatal(err)
	}
	if config["noProxy"] != ".corp.example.test,203.0.113.7,192.0.2.0/24,198.51.100.0/24,.ocp-east.clusters.example.test" || build["NO_PROXY"] != config["noProxy"] {
		t.Fatalf("noProxy %v, build %v", config["noProxy"], build["NO_PROXY"])
	}
	if request["credentialsRef"] != "proxy-login" || string(parts["proxyUsername"]) != "user@lab" || string(parts["proxyPassword"]) != "p:ss/w rd" {
		t.Fatalf("credential request %v parts %v", request, parts)
	}
	frozen, err := json.Marshal([]any{config, build, request})
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range [][]byte{[]byte("user@lab"), []byte("p:ss/w rd"), []byte("user%40lab")} {
		if bytes.Contains(frozen, secret) {
			t.Fatalf("the frozen request holds %q", secret)
		}
	}
	if strings.Contains(config["httpProxy"].(string), "@") || strings.Contains(build["HTTPS_PROXY"].(string), "@") {
		t.Fatal("a proxy URL carries userinfo before the attempt binds it")
	}
}

func TestInstallProxyWithoutCredentialsLendsNothing(t *testing.T) {
	// Proves: OPENSHIFT-64
	d, install, parts := proxyInstall(t, "", []string{"*"})
	config, _, _, request, err := d.installProxy("platform", install, parts)
	if err != nil || request != nil || len(parts) != 0 || config["noProxy"] != "*" {
		t.Fatalf("config %v request %v parts %v err %v", config, request, parts, err)
	}
}

func TestInstallProxyWaitsForAnIncompleteLogin(t *testing.T) {
	// Proves: OPENSHIFT-64
	d, install, parts := proxyInstall(t, "proxy-login", nil)
	d.read = func(string, string) (map[string][]byte, map[string][]byte, error) {
		return map[string][]byte{"username": []byte("user")}, nil, nil
	}
	if _, _, _, _, err := d.installProxy("platform", install, parts); !errors.Is(err, services.PendingCredential) {
		t.Fatalf("got %v", err)
	}
}

func TestOtherConsumersStillRefuseACredentialedProxy(t *testing.T) {
	// Proves: OPENSHIFT-64
	d, _, _ := proxyInstall(t, "proxy-login", nil)
	if _, _, _, err := d.proxy("platform"); !errors.Is(err, installUnverified) {
		t.Fatalf("got %v", err)
	}
}
