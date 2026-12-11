// eagleeye-api serves the read API behind the console plugin proxy, and the event intake.
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"log/slog"

	"github.com/go-logr/logr"
	"net/http"
	"os"
	"path/filepath"
	ctrllog "sigs.k8s.io/controller-runtime/pkg/log"
	"strings"
	"time"

	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/internal/api"
	"github.com/openshiftkraft/eagleeye/internal/decode"
	"github.com/openshiftkraft/eagleeye/internal/events"
	"github.com/openshiftkraft/eagleeye/internal/onboarding"
)

func main() {
	ctrllog.SetLogger(logr.FromSlogHandler(slog.Default().Handler()))
	addr := flag.String("addr", ":8443", "listen address")
	tlsDir := flag.String("tls-dir", "", "directory with tls.crt and tls.key (serving certificate); plain HTTP when empty")
	kubeconfig := flag.String("kubeconfig", "", "development: read as this kubeconfig's user instead of the caller")
	eventTokens := flag.String("events-tokens", "", "file of 'source token' lines: enables POST /events and POST /advisories for those sources")
	templatesNS := flag.String("templates-namespace", "eagleeye-templates", "namespace of the onboarding template catalog")
	platformNS := flag.String("platform-namespace", "eagleeye-system", "namespace of the platform's Secrets (onboarding bot, shareable settings)")
	advisoriesNS := flag.String("advisories-namespace", "eagleeye-security", "namespace of the Advisories received on POST /advisories")
	ownKubeconfig := flag.String("own-kubeconfig", "", "development, with --kubeconfig: EagleEye's own identity (its tool Secrets, event intake) instead of the viewer's")
	openshellAddr := flag.String("openshell-address", "", "development: the OpenShell gateway's address (host:port of a port-forward) instead of its tool Secret's url")
	flag.Parse()

	var readerFor api.ReaderFor
	onb := &api.Onboarding{TemplatesNamespace: *templatesNS, PlatformNamespace: *platformNS}
	var own *rest.Config // EagleEye's own identity, for the event intake's writes
	if *kubeconfig != "" {
		cfg, err := clientcmd.BuildConfigFromFlags("", *kubeconfig)
		must(err)
		fast(cfg)
		c, err := client.New(cfg, client.Options{Scheme: decode.Scheme, Mapper: decode.Mapper()})
		must(err)
		readerFor, own = api.Fixed(c), cfg
		onb.WriterFor = func(*http.Request) (client.Client, error) { return c, nil }
		onb.ConfigFor = func(*http.Request) (*rest.Config, error) { return cfg, nil }
	} else {
		cfg, err := rest.InClusterConfig()
		must(err)
		fast(cfg)
		readerFor, own = api.UserToken(cfg), cfg
		onb.WriterFor = api.UserTokenWriter(cfg)
		onb.ConfigFor = api.UserConfig(cfg)
	}
	if *ownKubeconfig != "" {
		cfg, err := clientcmd.BuildConfigFromFlags("", *ownKubeconfig)
		must(err)
		fast(cfg)
		own = cfg
	}
	// onboarding reads its catalog and the platform's Secrets, and processes templates, as EagleEye
	// (a discovery-based client: templates, routes, secrets)
	ownClient, cerr := client.New(own, client.Options{})
	must(cerr)
	dyn, derr := dynamic.NewForConfig(own)
	must(derr)
	onb.Own, onb.Processor = ownClient, onboarding.APIProcessor{Client: dyn}
	// agents' sandboxes, on the OpenShell gateway a cluster-wide tool Secret describes (type openshell)
	onb.Sandboxes = &api.GatewaySandboxes{Own: ownClient, Namespace: *platformNS, Address: *openshellAddr}

	mux := http.NewServeMux()
	mux.Handle("/", api.HandlerWith(readerFor, onb))
	if _, err := os.Stat(*eventTokens); *eventTokens != "" && err != nil {
		slog.Info("event intake off: no tokens file", "path", *eventTokens)
	} else if *eventTokens != "" {
		tokens, err := readTokens(*eventTokens)
		must(err)
		c, err := client.New(own, client.Options{Scheme: decode.Scheme, Mapper: decode.Mapper()})
		must(err)
		in := events.New(c, tokens)
		mux.Handle("POST /events", in)
		mux.Handle("POST /advisories", &events.Advisories{C: c, Tokens: tokens, Namespace: *advisoriesNS})
		go func() {
			for range time.Tick(30 * time.Second) {
				in.Retry(context.Background())
			}
		}()
		slog.Info("event intake", "sources", len(tokens))
	}

	srv := &http.Server{Addr: *addr, Handler: mux}
	slog.Info("eagleeye-api", "addr", *addr, "tls", *tlsDir != "")
	var err error
	if *tlsDir != "" {
		err = srv.ListenAndServeTLS(filepath.Join(*tlsDir, "tls.crt"), filepath.Join(*tlsDir, "tls.key"))
	} else {
		err = srv.ListenAndServe()
	}
	must(err)
}

// fast lifts client-go's default rate limit (5 requests/s, bursts of 10): a view lists its
// kinds in parallel, about twenty requests at once. A request with no answer (a connection the API
// server dropped) fails after 30 s, and is retried (listRetried), instead of hanging the view.
func fast(cfg *rest.Config) {
	cfg.QPS, cfg.Burst = 50, 100
	cfg.Timeout = 30 * time.Second
}

// readTokens reads "source token" lines; blank lines and # comments are skipped.
func readTokens(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		source, token, ok := strings.Cut(line, " ")
		if !ok || strings.TrimSpace(token) == "" {
			return nil, fmt.Errorf("%s: want 'source token', got %q", path, line)
		}
		out[source] = strings.TrimSpace(token)
	}
	return out, sc.Err()
}

func must(err error) {
	if err != nil {
		slog.Error("eagleeye-api", "err", err)
		os.Exit(1)
	}
}
