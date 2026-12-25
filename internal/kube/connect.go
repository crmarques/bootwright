package kube

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/crmarques/bootwright/internal/fail"
	"go.yaml.in/yaml/v3"
)

// Cluster is the API of one cluster. Several goroutines can use it.
type Cluster struct {
	server string
	token  string
	http   *http.Client
	served sync.Map // the resource of each kind that was found: "v1 Secret" to *Resource
}

// Connect reads a kubeconfig that holds everything itself (CLUSTERS-28). It contacts nothing. A cluster is always reached
// without a proxy (NETWORKS-44).
func Connect(kubeconfig []byte) (*Cluster, error) {
	wrong := func(what string) (*Cluster, error) { return nil, noLogin("The kubeconfig cannot be used: %s.", what) }
	var config Object
	if yaml.Unmarshal(kubeconfig, &config) != nil {
		return wrong("it is no valid YAML") // the reason could hold a part of it
	}
	only := func(list, field string) (string, Object) {
		entries, _ := config[list].([]any)
		if len(entries) != 1 {
			return "", nil
		}
		entry, _ := entries[0].(Object)
		value, _ := entry[field].(Object)
		return Text(entry, "name"), value
	}
	clusterName, cluster := only("clusters", "cluster")
	userName, user := only("users", "user")
	contextName, context := only("contexts", "context")
	if cluster == nil || user == nil || Text(context, "cluster") != clusterName || Text(context, "user") != userName || Text(config, "current-context") != contextName {
		return wrong("it must hold one cluster, one user, and one context that joins both and is the current one")
	}
	for _, field := range []string{"exec", "auth-provider", "tokenFile", "client-certificate", "client-key", "certificate-authority", "proxy-url"} {
		if user[field] != nil || cluster[field] != nil {
			return wrong("with `" + field + "` it needs something outside of the file")
		}
	}
	data := func(o Object, field string) []byte {
		value, _ := base64.StdEncoding.DecodeString(Text(o, field))
		return value
	}

	c := &Cluster{server: strings.TrimSuffix(Text(cluster, "server"), "/"), token: Text(user, "token")}
	settings := &tls.Config{ServerName: Text(cluster, "tls-server-name"), RootCAs: x509.NewCertPool()}
	if address, err := url.Parse(c.server); err != nil || address.Scheme != "https" || address.Host == "" {
		return wrong("its cluster has no `https` address")
	}
	if cluster["insecure-skip-tls-verify"] == true {
		return wrong("it turns the check of the certificate off")
	}
	if !settings.RootCAs.AppendCertsFromPEM(data(cluster, "certificate-authority-data")) {
		return wrong("its `certificate-authority-data` holds no certificate")
	}
	if user["client-certificate-data"] != nil {
		pair, err := tls.X509KeyPair(data(user, "client-certificate-data"), data(user, "client-key-data"))
		if err != nil {
			return wrong("its client certificate and key do not fit")
		}
		settings.Certificates = []tls.Certificate{pair}
	} else if c.token == "" {
		return wrong("its user has no client certificate and no token")
	}
	c.http = &http.Client{
		Transport:     &http.Transport{TLSClientConfig: settings, ForceAttemptHTTP2: true, TLSHandshakeTimeout: 15 * time.Second, IdleConnTimeout: time.Minute},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return c, nil
}

// Host is that of the server. It is reached without a proxy (NETWORKS-44).
func (c *Cluster) Host() string {
	address, _ := url.Parse(c.server) // Connect has checked it
	return address.Hostname()
}

func noLogin(format string, args ...any) error {
	e := fail.New("clusters.login", format, args...)
	e.Next = "Give a kubeconfig of an administrator with everything inside the file, with `bootwright secret set`."
	return e
}

// Administrator proves that the login may do everything in the cluster (CLUSTERS-29).
func (c *Cluster) Administrator(ctx context.Context) error {
	answer, err := c.ask(ctx, http.MethodPost, "/apis/authorization.k8s.io/v1/selfsubjectaccessreviews", Object{
		"apiVersion": "authorization.k8s.io/v1", "kind": "SelfSubjectAccessReview",
		"spec": Object{"resourceAttributes": Object{"verb": "*", "group": "*", "resource": "*"}},
	})
	if err != nil {
		return Refused(err)
	}
	if status, _ := answer["status"].(Object); status["allowed"] != true {
		return noLogin("The login of the cluster does not have the rights of an administrator.")
	}
	return nil
}

// Refused turns an error that waiting does not heal into one about the login: another certificate or a refusal.
func Refused(err error) error {
	if answer, ok := errors.AsType[*Error](err); ok && !answer.Again {
		return noLogin("The API of the cluster refuses the kubeconfig: %v.", err)
	}
	return err
}
