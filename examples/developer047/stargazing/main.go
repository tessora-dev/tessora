package main

import (
	"os"

	"example.com/tessora/sdk/go/pack"
	"example.com/tessora/sdk/go/pack/author"
)

var version = "1.0.0"

func main() {
	b := author.Pair("stargazing", "Astronomical observation timing", "select", pack.Ports{"target": "string", "clear": "boolean", "dark": "boolean", "moon_up": "boolean", "faint": "boolean"}, pack.Ports{"target": "string", "observe": "boolean", "slot": "string", "reason": "string"})
	if author.Serve(b, "stargazing.select@"+version, os.Args[1:], os.Stdin, os.Stdout, handle) != nil {
		os.Exit(1)
	}
}

func handle(in author.Object) (author.Object, error) {
	observe := in["clear"].(bool) && in["dark"].(bool)
	slot := "wait"
	reason := "clouds"
	switch {
	case !in["clear"].(bool):
	case !in["dark"].(bool):
		reason = "twilight"
	default:
		slot = "now"
		reason = "clear_dark"
	}
	if version == "1.1.0" && observe && in["faint"].(bool) && in["moon_up"].(bool) {
		observe = false
		slot = "after_moonset"
		reason = "moonlight"
	}
	return author.Object{"target": in["target"], "observe": observe, "slot": slot, "reason": reason}, nil
}
