// SPDX-License-Identifier: Apache-2.0

// Command mira-host-exporter serves the Prometheus metrics of the Linux host it sees under --proc and --sys on :9102.
package main

import (
	"flag"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/mirastacklabs-ai/mira-lab-core/internal/hostexporter"
)

var version = "dev" // set with -ldflags -X main.version=...

func main() {
	c := hostexporter.DefaultConfig()
	listen := flag.String("listen", ":9102", "address to serve /metrics on")
	flag.StringVar(&c.ProcRoot, "proc", c.ProcRoot, "root of the host's /proc")
	flag.StringVar(&c.SysRoot, "sys", c.SysRoot, "root of the host's /sys")
	flag.DurationVar(&c.Timeout, "timeout", c.Timeout, "per-source timeout (max 1s)")
	flag.Parse()
	srv := &http.Server{
		Addr:              *listen,
		Handler:           hostexporter.Handler(c),
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	fmt.Fprintf(os.Stderr, "mira-host-exporter %s listening on %s\n", version, *listen)
	if err := srv.ListenAndServe(); err != nil {
		fmt.Fprintln(os.Stderr, "mira-host-exporter:", err)
		os.Exit(1)
	}
}
