package main

import (
	"example.com/tessora/sdk/go/pack"
	"example.com/tessora/sdk/go/pack/author"
	"os"
	"strings"
)

var version = "1.0.0"

func main() {
	b := author.Pair("classification", "Document classification", "classify", pack.Ports{"title": "string"}, pack.Ports{"category": "string"})
	if author.Serve(b, "classification.classify@"+version, os.Args[1:], os.Stdin, os.Stdout, handle) != nil {
		os.Exit(1)
	}
}
func handle(in author.Object) (author.Object, error) {
	category := "general"
	if strings.HasPrefix(in["title"].(string), "Manual:") {
		category = "manual"
	} else if version == "1.1.0" && strings.HasPrefix(in["title"].(string), "Memo:") {
		category = "memo"
	}
	return author.Object{"category": category}, nil
}
