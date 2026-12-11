// Command eva is the short name of envark; it behaves the same.
package main

import (
	"context"
	"os"

	"github.com/FooFishes/EnvArk/internal/agent/commands"
)

func main() {
	args := append([]string{"eva"}, os.Args[1:]...)
	os.Exit(commands.Execute(context.Background(), args))
}
