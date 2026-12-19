// Command rabbit serves a web page for tracking monthly expenses.
package main

import (
	"log"

	"github.com/mobiusdroid/rabbit/internal"
)

// main runs the app until it fails.
func main() {
	log.Fatal(internal.Run())
}
