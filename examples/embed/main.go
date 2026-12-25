// Command embed demonstrates starting lighty-go from a Go program with about
// five lines of SDK code, then reading the running datastore and waiting for a
// signal to shut down.
//
// Run from the repository root:
//
//	go run ./examples/embed
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"lighty-go/pkg/lighty"
)

func main() {
	// Five-line start: DefaultConfig + builder options + Start.
	cfg := lighty.DefaultConfig().
		WithModels("models").
		WithNetconfAddr("127.0.0.1:8300").
		WithRestconfAddr("127.0.0.1:8181").
		WithCredentials("admin", "admin")
	ctrl, err := lighty.Start(cfg)
	if err != nil {
		log.Fatalf("lighty: %v", err)
	}

	fmt.Printf("RESTCONF http://%s\n", ctrl.RestconfAddr())
	fmt.Printf("NETCONF  ssh://%s\n", ctrl.NetconfAddr())

	// Read the running datastore through the public DataStore accessor.
	snap, err := ctrl.DataStore().Snapshot(lighty.DatastoreRunning)
	if err != nil {
		log.Printf("snapshot: %v", err)
	} else {
		fmt.Printf("running top-level nodes: %d\n", len(snap.Root.Children))
	}

	// Stop on Ctrl-C / SIGTERM and block until shutdown completes.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sig
		ctx, cancel := context.WithTimeout(context.Background(), lighty.DefaultShutdownTimeout)
		defer cancel()
		if err := ctrl.Stop(ctx); err != nil {
			log.Printf("stop: %v", err)
		}
	}()
	ctrl.Wait()
	fmt.Println("stopped")
}
