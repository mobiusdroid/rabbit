// Command rabbit serves a web page for tracking monthly expenses.
package main

import (
	"flag"
	"log"

	"github.com/mobiusdroid/rabbit/internal"
)

// main reads the command line options and runs the app until it fails.
func main() {
	dbPath := flag.String("db", "", "database `file` to use instead of the one in your user data directory")
	flag.Parse()
	log.Fatal(internal.Run(*dbPath))
}
