// Command expense_tracker serves a web page for tracking monthly expenses.
package main

import (
	"log"

	"expense_tracker/internal"
)

// main runs the app until it fails.
func main() {
	log.Fatal(internal.Run())
}
