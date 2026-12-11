// Command envark is the EnvArk command line: log in, link a project
// directory, and hand secrets to programs with link, activate or run.
//
// The same program is installed as eva:
//
//	go install github.com/FooFishes/EnvArk/cmd/envark@latest
//	go install github.com/FooFishes/EnvArk/cmd/eva@latest
package main

import (
	"context"
	"os"

	"github.com/FooFishes/EnvArk/internal/agent/commands"
)

func main() {
	os.Exit(commands.Execute(context.Background(), os.Args))
}
