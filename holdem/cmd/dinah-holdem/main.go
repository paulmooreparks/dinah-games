// Command dinah-holdem is the backend of the Texas Hold 'Em extension for
// Dinah. Dinah starts it and speaks to it over standard input and output.
package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"

	sdk "github.com/paulmooreparks/dinah-extension-go"

	"github.com/paulmooreparks/dinah-games/backend"
	"github.com/paulmooreparks/dinah-games/holdem/extension"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--manifest" {
		data, _ := json.MarshalIndent(extension.Manifest(), "", "  ")
		fmt.Println(string(data))
		return
	}
	b := backend.New(extension.Game, rand.Reader)
	if err := sdk.Serve(context.Background(), extension.Manifest(), b.Handlers()); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
