package pack

import (
	"bytes"
	"testing"
)

func TestStrictBundle(t *testing.T) {
	task := Task{"plant.check@1.0.0", "pure", Ports{"asset": "string"}, Ports{"ok": "boolean"}}
	b := Bundle{Version, []Edition{{Identity{"plant", "1.0.0", "Plant"}, []Task{task}}}}
	raw, err := b.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Parse(raw, Pin(raw)); err != nil {
		t.Fatal(err)
	}
	if _, err = Parse(raw, Pin(nil)); err == nil {
		t.Fatal("untrusted bundle")
	}
	for _, pair := range [][2]string{
		{"plant.check", "text.echo"}, {"plant.check", "other.check"}, {"plant.check", "plant.>"}, {"plant.check", "plant.a.b"},
		{"1.0.0", "01.0.0"}, {"pure", "write"}, {"boolean", "object"}, {"asset", "x.y"}, {"tasks\":", "Tasks\":"},
		{"\"title\":", "\"actor\": \"admin\", \"title\":"}, {"\"id\":", "\"id\": \"plant\", \"id\":"}, {"pack/v1", "pack/v2"},
	} {
		bad := bytes.Replace(raw, []byte(pair[0]), []byte(pair[1]), 1)
		if _, err := Parse(bad, Pin(bad)); err == nil {
			t.Errorf("accepted %v", pair)
		}
	}
	v := b.Editions[0]
	b.Editions = append(b.Editions, v)
	if _, err = b.Encode(); err == nil {
		t.Fatal("duplicate edition")
	}
	b.Editions[1].Version = "1.1.0"
	changed := task
	changed.Outputs = Ports{"ok": "string"}
	b.Editions[1].Tasks = []Task{changed}
	if _, err = b.Encode(); err == nil || changed.Pool() == task.Pool() {
		t.Fatal("capability drift")
	}
}
