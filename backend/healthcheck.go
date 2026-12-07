package main

import (
	"fmt"
	"net/http"
	"os"
	"time"
)

// healthcheckURL is this server's liveness address, on the port from its own settings, so the
// Docker HEALTHCHECK can't drift from them.
func healthcheckURL(port string) string {
	return "http://127.0.0.1:" + port + "/healthz"
}

// runHealthcheck is the `healthcheck` subcommand (the Docker HEALTHCHECK): exit 0 when the
// server answers url with 200, 1 otherwise.
func runHealthcheck(url string) int {
	client := http.Client{Timeout: 3 * time.Second}
	res, err := client.Get(url)
	if err != nil {
		fmt.Fprintln(os.Stderr, "unhealthy:", err)
		return 1
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		fmt.Fprintln(os.Stderr, "unhealthy:", res.Status)
		return 1
	}
	return 0
}
