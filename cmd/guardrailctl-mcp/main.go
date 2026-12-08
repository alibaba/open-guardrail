package main

import (
	"os"

	"github.com/alibaba/open-guardrail/internal/ctlcmd"
)

func main() {
	os.Exit(ctlcmd.MCPPluginMain(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
