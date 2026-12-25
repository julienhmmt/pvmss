// Command pvemock runs mock Proxmox VE clusters for demos and tests.
// It is a development tool: it is not part of the PVMSS binary or image.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"pvmss/server/internal/pvemock"
	"time"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:18006", "address of the main cluster")
	secondary := flag.String("secondary", "127.0.0.1:18007", "address of the second cluster, empty to disable")
	taskDuration := flag.Duration("task-duration", time.Second, "how long asynchronous tasks run")

	flag.Parse()

	failed := make(chan error)

	start := func(address string, data pvemock.Dataset) {
		server := pvemock.New(data)
		server.TaskDuration = *taskDuration

		listener, err := new(net.ListenConfig).Listen(context.Background(), "tcp", address)
		if err != nil {
			log.Fatalf("pvemock: %v", err)
		}

		fmt.Printf("%s: http://%s\n", data.Name, listener.Addr())

		httpServer := &http.Server{Handler: server, ReadHeaderTimeout: 10 * time.Second}

		go func() { failed <- httpServer.Serve(listener) }()
	}

	start(*listen, pvemock.Demo())

	if *secondary != "" {
		start(*secondary, pvemock.Secondary())
	}

	fmt.Printf("API token: %s=%s\n", pvemock.TokenID, pvemock.TokenSecret)
	fmt.Printf("accounts: %s / %s, %s / %s, %s / %s\n",
		pvemock.UserAlice, pvemock.PasswordAlice, pvemock.UserBob, pvemock.PasswordBob, pvemock.UserAdmin, pvemock.PasswordAdmin)

	log.Fatal(<-failed)
}
