// Command contract checks an author's manifest independently of their task.
package main

import (
	"bytes"
	"io"
	"os"
	"strings"

	"example.com/tessora/sdk/go/pack"
	"example.com/tessora/sdk/go/pack/author"
)

func compatible(id string, raw []byte) bool {
	b, err := pack.Parse(raw, pack.Pin(raw))
	if err != nil || len(b.Editions) != 2 || len(b.Editions[0].Tasks) != 1 {
		return false
	}
	first := b.Editions[0]
	task := first.Tasks[0]
	operation := strings.TrimSuffix(strings.TrimPrefix(task.Uses, id+"."), "@1.0.0")
	pair := author.Pair(id, first.Title, operation, task.Inputs, task.Outputs)
	var expected bytes.Buffer
	return author.Serve(pair, "", []string{"manifest"}, nil, &expected, nil) == nil && bytes.Equal(raw, expected.Bytes())
}

func main() {
	data, err := io.ReadAll(io.LimitReader(os.Stdin, pack.MaxSize+1))
	if err != nil || len(os.Args) != 2 || !compatible(os.Args[1], data) {
		os.Exit(1)
	}
}
