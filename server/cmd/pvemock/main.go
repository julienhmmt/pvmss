// Command pvemock runs mock Proxmox VE clusters for demos and tests.
// It is a development tool: it is not part of the PVMSS binary or image.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"pvmss/server/internal/pvemock"
	"sync/atomic"
	"time"
)

// readyPath answers 200 once the clusters listen and PVMSS, if any, is seeded.
const readyPath = "/ready"

func main() {
	listen := flag.String("listen", "127.0.0.1:18006", "address of the main cluster")
	secondary := flag.String("secondary", "127.0.0.1:18007", "address of the second cluster, empty to disable")
	private := flag.String("private", "127.0.0.1:18008", "address of the single-node cluster with private networks, empty to disable; not registered by -seed")
	taskDuration := flag.Duration("task-duration", time.Second, "how long asynchronous tasks run")
	seed := flag.String("seed", "", "address of a PVMSS to configure with these clusters, empty to skip")
	password := flag.String("seed-password", "", "local administrator password of that PVMSS")
	cert := flag.String("seed-cert", "", "client certificate file for that PVMSS, if it asks for one")
	key := flag.String("seed-key", "", "key file of the client certificate")
	demo := flag.Bool("demo", false, "seed a catalog ready for trying PVMSS by hand")

	flag.Parse()

	failed := make(chan error)

	var ready atomic.Bool

	start := func(address string, data pvemock.Dataset) string {
		server := pvemock.New(data)
		server.TaskDuration = *taskDuration

		listener, err := new(net.ListenConfig).Listen(context.Background(), "tcp", address)
		if err != nil {
			log.Fatalf("pvemock: %v", err)
		}

		mux := http.NewServeMux()
		mux.Handle("/", server)
		mux.HandleFunc("GET "+readyPath, func(w http.ResponseWriter, _ *http.Request) {
			if !ready.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
		})

		clusterURL := "http://" + listener.Addr().String()
		fmt.Printf("%s: %s\n", data.Name, clusterURL)

		httpServer := &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}

		go func() { failed <- httpServer.Serve(listener) }()

		return clusterURL
	}

	mainURL := start(*listen, pvemock.Demo())
	secondaryURL := ""

	if *secondary != "" {
		secondaryURL = start(*secondary, pvemock.Secondary())
	}

	if *private != "" {
		start(*private, pvemock.Private())
	}

	fmt.Printf("API token: %s=%s\n", pvemock.TokenID, pvemock.TokenSecret)
	fmt.Printf("accounts: %s / %s, %s / %s, %s / %s\n",
		pvemock.UserAlice, pvemock.PasswordAlice, pvemock.UserBob, pvemock.PasswordBob, pvemock.UserAdmin, pvemock.PasswordAdmin)

	if *seed != "" {
		pvmss, err := newSeeder(*seed, *cert, *key)
		if err != nil {
			log.Fatalf("pvemock: %v", err)
		}

		pvmss.demo = *demo

		if err := pvmss.run(context.Background(), *password, mainURL, secondaryURL); err != nil {
			log.Fatalf("pvemock: seed PVMSS: %v", err)
		}

		fmt.Printf("PVMSS ready: %s\n", *seed)
	}

	ready.Store(true)

	if err := <-failed; !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
