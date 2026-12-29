// Package author implements the flat, pure-task profile of the isolated gateway.
// It has no broker, database or operator session.
package author

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode/utf8"

	"example.com/tessora/sdk/go/pack"
)

const Limit = 64 << 10

var invalid = errors.New("invalid pure task")

type Object = map[string]any
type Handler func(Object) (Object, error)

// Pair returns two compatible editions. The newer reader retains the
// previous declaration for runs pinned to the original task.
func Pair(id, title, operation string, in, out pack.Ports) pack.Bundle {
	old := pack.Task{Uses: id + "." + operation + "@1.0.0", Effect: "pure", Inputs: in, Outputs: out}
	next := old
	next.Uses = id + "." + operation + "@1.1.0"
	edition := func(version string, tasks ...pack.Task) pack.Edition {
		return pack.Edition{Identity: pack.Identity{ID: id, Title: title, Version: version}, Tasks: tasks}
	}
	return pack.Bundle{API: pack.Version, Editions: []pack.Edition{edition("1.0.0", old), edition("1.1.0", old, next)}}
}

func validValue(v any, port string) bool {
	switch x := v.(type) {
	case bool:
		return port == "boolean"
	case string:
		return port == "string" && x != "" && utf8.ValidString(x) && !strings.ContainsRune(x, 0)
	}
	return false
}

func decode(r io.Reader, ports pack.Ports) (Object, error) {
	raw, err := io.ReadAll(io.LimitReader(r, Limit+1))
	if err != nil || len(raw) > Limit || !utf8.Valid(raw) {
		return nil, invalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if tok, e := d.Token(); e != nil || tok != json.Delim('{') {
		return nil, invalid
	}
	obj := Object{}
	for d.More() {
		k, e := d.Token()
		name, ok := k.(string)
		if e != nil || !ok {
			return nil, invalid
		}
		if _, seen := obj[name]; seen {
			return nil, invalid
		}
		v, e := d.Token()
		if e != nil || !validValue(v, ports[name]) {
			return nil, invalid
		}
		obj[name] = v
	}
	if tok, e := d.Token(); e != nil || tok != json.Delim('}') || len(obj) != len(ports) {
		return nil, invalid
	}
	if _, e := d.Token(); e != io.EOF {
		return nil, invalid
	}
	return obj, nil
}

// Serve handles one request. The caller selects a fixed task at build time.
// The optional manifest command prints the complete canonical bundle.
func Serve(b pack.Bundle, uses string, args []string, r io.Reader, w io.Writer, fn Handler) error {
	raw, err := b.Encode()
	if err != nil {
		return invalid
	}
	for _, ed := range b.Editions {
		for _, task := range ed.Tasks {
			for _, ports := range []pack.Ports{task.Inputs, task.Outputs} {
				for _, kind := range ports {
					if kind != "string" && kind != "boolean" {
						return invalid
					}
				}
			}
		}
	}
	if len(args) == 1 && args[0] == "manifest" {
		_, err = w.Write(raw)
		return err
	}
	if len(args) != 0 || fn == nil {
		return invalid
	}
	for _, ed := range b.Editions {
		for _, task := range ed.Tasks {
			if task.Uses != uses {
				continue
			}
			in, err := decode(r, task.Inputs)
			if err != nil {
				return invalid
			}
			out, err := fn(in)
			if err != nil || len(out) != len(task.Outputs) {
				return invalid
			}
			for name, v := range out {
				if !validValue(v, task.Outputs[name]) {
					return invalid
				}
			}
			data, err := json.Marshal(out)
			if err != nil || len(data)+1 > Limit {
				return invalid
			}
			_, err = w.Write(append(data, '\n'))
			return err
		}
	}
	return invalid
}
