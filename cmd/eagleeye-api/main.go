// eagleeye-api serves the read API behind the console plugin proxy.
package main

import (
	"flag"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"

	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/openshiftkraft/eagleeye/internal/api"
	"github.com/openshiftkraft/eagleeye/internal/decode"
)

func main() {
	addr := flag.String("addr", ":8443", "listen address")
	tlsDir := flag.String("tls-dir", "", "directory with tls.crt and tls.key (serving certificate); plain HTTP when empty")
	kubeconfig := flag.String("kubeconfig", "", "development: read as this kubeconfig's user instead of the caller")
	flag.Parse()

	var readerFor api.ReaderFor
	if *kubeconfig != "" {
		cfg, err := clientcmd.BuildConfigFromFlags("", *kubeconfig)
		must(err)
		c, err := client.New(cfg, client.Options{Scheme: decode.Scheme, Mapper: decode.Mapper()})
		must(err)
		readerFor = api.Fixed(c)
	} else {
		cfg, err := rest.InClusterConfig()
		must(err)
		readerFor = api.UserToken(cfg)
	}

	srv := &http.Server{Addr: *addr, Handler: api.Handler(readerFor)}
	slog.Info("eagleeye-api", "addr", *addr, "tls", *tlsDir != "")
	var err error
	if *tlsDir != "" {
		err = srv.ListenAndServeTLS(filepath.Join(*tlsDir, "tls.crt"), filepath.Join(*tlsDir, "tls.key"))
	} else {
		err = srv.ListenAndServe()
	}
	must(err)
}

func must(err error) {
	if err != nil {
		slog.Error("eagleeye-api", "err", err)
		os.Exit(1)
	}
}
