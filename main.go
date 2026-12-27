// Command rabbit serves a web page for tracking monthly expenses.
package main

import (
	"flag"
	"log"

	"github.com/mobiusdroid/rabbit/internal"
)

// main reads the command line options and reports startup or shutdown errors.
func main() {
	dbPath := flag.String("db", "", "database `file` to use instead of the one in your user data directory")
	port := flag.Int("port", internal.DefaultPort, "localhost port to listen on (1-65535)")
	flag.Parse()
	if err := internal.Run(*dbPath, *port); err != nil {
		log.Fatal(err)
	}
}
