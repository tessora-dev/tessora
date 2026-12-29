package main

import (
	"os"

	"example.com/tessora/sdk/go/pack"
	"example.com/tessora/sdk/go/pack/author"
)

var version = "1.0.0"

func main() {
	b := author.Pair("inspection", "Equipment inspection", "check", pack.Ports{"asset": "string", "defect": "boolean", "overdue": "boolean"}, pack.Ports{"asset": "string", "hold": "boolean"})
	if author.Serve(b, "inspection.check@"+version, os.Args[1:], os.Stdin, os.Stdout, handle) != nil {
		os.Exit(1)
	}
}
func handle(in author.Object) (author.Object, error) {
	hold := in["defect"].(bool) || (version == "1.1.0" && in["overdue"].(bool))
	return author.Object{"asset": in["asset"], "hold": hold}, nil
}
