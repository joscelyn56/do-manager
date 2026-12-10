package main

import (
	"do-manager/cli"
	"os"
)

func main() {
	os.Exit(cli.Main(os.Args[1:]))
}
