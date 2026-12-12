// Command pki writes a development CA, a server certificate and one client certificate
// per aircraft id: pki -out certs -hosts localhost,127.0.0.1 N101 N102
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/gerardrecinto/fleetlink/internal/pki"
)

func main() {
	out := flag.String("out", "certs", "output directory")
	hosts := flag.String("hosts", "localhost,127.0.0.1", "server names and addresses")
	shared := flag.Bool("world-readable-keys", false, "make private keys readable by other users (container demo only)")
	flag.Parse()
	if err := pki.WriteDir(*out, strings.Split(*hosts, ","), *shared, flag.Args()...); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("wrote", *out)
}
