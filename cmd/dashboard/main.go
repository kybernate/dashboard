// Command dashboard serves the Kybernate dashboard.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"

	"github.com/kybernate/dashboard/internal/auth"
	"github.com/kybernate/dashboard/internal/kube"
	"github.com/kybernate/dashboard/internal/server"
	"github.com/kybernate/dashboard/internal/version"
	"github.com/kybernate/dashboard/web"
)

// defaultCAFile is where the Helm chart mounts the CA of the API server from
// the ConfigMap kube-root-ca.crt. The pod gets no ServiceAccount token.
const defaultCAFile = "/var/run/kybernate/ca.crt"

type options struct {
	listen      string
	apiServer   string
	caFile      string
	kubeconfig  string
	clusterName string

	auth              string
	sessionSecretFile string
	oidcIssuer        string
	oidcClientID      string
	oidcSecretFile    string
	oidcRedirect      string
	oidcScopes        string
	oidcCAFile        string
	proxyUser         string
	proxyGroups       string
	proxyTrusted      string
	proxySecretFile   string
	proxyTokenFile    string
}

func main() {
	var o options
	flag.StringVar(&o.listen, "listen", ":8080", "address to serve the dashboard on")
	flag.StringVar(&o.apiServer, "api-server", "", "URL of the Kubernetes API server; defaults to the in-cluster address")
	flag.StringVar(&o.caFile, "api-ca-file", defaultCAFile, "CA bundle to verify the API server with")
	flag.StringVar(&o.kubeconfig, "kubeconfig", "", "take the API server address and CA from this kubeconfig instead, for development; its credentials are not used")
	flag.StringVar(&o.clusterName, "cluster-name", "", "name of the cluster shown in the dashboard")
	flag.StringVar(&o.auth, "auth", "token", "sign-in methods, comma-separated: token, oidc, proxy")
	flag.StringVar(&o.sessionSecretFile, "session-secret-file", "", "file with at least 32 random bytes that encrypt OIDC sessions")
	flag.StringVar(&o.oidcIssuer, "oidc-issuer-url", "", "issuer URL of the OIDC provider; the API server must trust the same issuer")
	flag.StringVar(&o.oidcClientID, "oidc-client-id", "", "client ID of the dashboard at the OIDC provider")
	flag.StringVar(&o.oidcSecretFile, "oidc-client-secret-file", "", "file with the client secret of the dashboard")
	flag.StringVar(&o.oidcRedirect, "oidc-redirect-url", "", "the dashboard's /api/oidc/callback as the browser reaches it")
	flag.StringVar(&o.oidcScopes, "oidc-scopes", "profile,email,groups,offline_access", "scopes besides openid, comma-separated")
	flag.StringVar(&o.oidcCAFile, "oidc-ca-file", "", "CA bundle of the OIDC provider, if not a public one")
	flag.StringVar(&o.proxyUser, "proxy-user-header", "X-Forwarded-User", "header with the user name set by the authenticating proxy")
	flag.StringVar(&o.proxyGroups, "proxy-groups-header", "X-Forwarded-Groups", "header with the comma-separated groups set by the proxy")
	flag.StringVar(&o.proxyTrusted, "proxy-trusted-cidrs", "", "networks the proxy sends from, comma-separated")
	flag.StringVar(&o.proxySecretFile, "proxy-secret-file", "", "file with a secret the proxy sends in X-Kybernate-Proxy-Secret")
	flag.StringVar(&o.proxyTokenFile, "proxy-token-file", "/var/run/secrets/kubernetes.io/serviceaccount/token", "token of the dashboard's ServiceAccount that impersonates the users of the proxy")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println(version.String())
		return
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(log, o); err != nil {
		log.Error("dashboard stopped", "error", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger, o options) error {
	cfg, err := apiConfig(o)
	if err != nil {
		return err
	}
	cluster := kube.New(cfg, "kybernate-dashboard/"+version.Version)
	s := &server.Server{
		Cluster:     cluster,
		ClusterName: o.clusterName,
		Static:      web.FS,
		Version:     version.Version,
		Log:         log,
	}
	if err := configureAuth(s, cluster, o); err != nil {
		return err
	}
	// Event streams run until the client leaves. Cancelling the base context
	// ends them, so that a shutdown does not wait for them.
	base, cancelStreams := context.WithCancel(context.Background())
	defer cancelStreams()
	srv := &http.Server{
		Addr:              o.listen,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		BaseContext:       func(net.Listener) context.Context { return base },
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	errs := make(chan error, 1)
	go func() { errs <- srv.ListenAndServe() }()
	log.Info("dashboard started", "version", version.Version, "commit", version.Commit, "listen", o.listen, "apiServer", cfg.Host)

	select {
	case <-ctx.Done():
	case err := <-errs:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	log.Info("dashboard stopping")
	cancelStreams()
	return srv.Shutdown(shutdown)
}

// apiConfig returns the address and CA of the API server. Credentials are
// never taken from it; every request carries the user's token.
func apiConfig(o options) (*rest.Config, error) {
	if o.kubeconfig != "" {
		cfg, err := clientcmd.BuildConfigFromFlags(o.apiServer, o.kubeconfig)
		if err != nil {
			return nil, fmt.Errorf("loading %s: %w", o.kubeconfig, err)
		}
		return cfg, nil
	}
	host := o.apiServer
	if host == "" {
		h, p := os.Getenv("KUBERNETES_SERVICE_HOST"), os.Getenv("KUBERNETES_SERVICE_PORT")
		if h == "" || p == "" {
			return nil, errors.New("not running in a cluster: set --api-server or --kubeconfig")
		}
		host = "https://" + net.JoinHostPort(h, p)
	}
	return &rest.Config{Host: host, TLSClientConfig: rest.TLSClientConfig{CAFile: o.caFile}}, nil
}

// configureAuth turns on the sign-in methods of --auth.
func configureAuth(s *server.Server, cluster *kube.Client, o options) error {
	methods := map[string]bool{}
	for _, m := range strings.Split(o.auth, ",") {
		switch m = strings.TrimSpace(m); m {
		case "token", "oidc", "proxy":
			methods[m] = true
		case "":
		default:
			return fmt.Errorf("unknown sign-in method %q in --auth", m)
		}
	}
	token := methods["token"]
	s.TokenLogin = &token
	if methods["oidc"] {
		secret, err := readSecret(o.sessionSecretFile, "--session-secret-file")
		if err != nil {
			return err
		}
		if s.Sealer, err = auth.NewSealer([]byte(secret)); err != nil {
			return err
		}
		clientSecret, err := readSecret(o.oidcSecretFile, "--oidc-client-secret-file")
		if err != nil {
			return err
		}
		if o.oidcIssuer == "" || o.oidcClientID == "" || o.oidcRedirect == "" {
			return errors.New("OIDC needs --oidc-issuer-url, --oidc-client-id and --oidc-redirect-url")
		}
		oc := &auth.OIDC{IssuerURL: o.oidcIssuer, ClientID: o.oidcClientID, ClientSecret: clientSecret, RedirectURL: o.oidcRedirect,
			Scopes: strings.Split(o.oidcScopes, ",")}
		if o.oidcCAFile != "" {
			pem, err := os.ReadFile(o.oidcCAFile)
			if err != nil {
				return err
			}
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM(pem) {
				return fmt.Errorf("no certificate in %s", o.oidcCAFile)
			}
			oc.HTTPClient = &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := oc.Init(ctx); err != nil {
			return err
		}
		s.OIDC = oc
	}
	if methods["proxy"] {
		trusted, err := auth.ParseCIDRs(o.proxyTrusted)
		if err != nil {
			return err
		}
		p := &auth.Proxy{UserHeader: o.proxyUser, GroupsHeader: o.proxyGroups, Trusted: trusted}
		if o.proxySecretFile != "" {
			if p.Secret, err = readSecret(o.proxySecretFile, "--proxy-secret-file"); err != nil {
				return err
			}
		}
		if err := p.Validate(); err != nil {
			return err
		}
		if _, err := os.Stat(o.proxyTokenFile); err != nil {
			return fmt.Errorf("the proxy needs the dashboard's ServiceAccount token: %w", err)
		}
		cluster.ImpersonatorTokenFile = o.proxyTokenFile
		s.Proxy = p
	}
	if !token && s.OIDC == nil && s.Proxy == nil {
		return errors.New("no sign-in method is turned on")
	}
	return nil
}

func readSecret(file, flagName string) (string, error) {
	if file == "" {
		return "", fmt.Errorf("%s is required", flagName)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}
