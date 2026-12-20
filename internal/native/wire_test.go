package native

import (
	"testing"
	"time"
)

func TestTimeWindow(t *testing.T) {
	now := time.Unix(1800000000, 0).UTC()
	for _, c := range []struct {
		a, b  time.Duration
		valid bool
	}{
		{2 * time.Second, 17 * time.Second, true}, {2*time.Second + time.Microsecond, 10 * time.Second, false}, {-time.Second, 0, false}, {0, 15 * time.Second, true}, {0, 15*time.Second + time.Microsecond, false}, {time.Second, time.Second, false},
	} {
		p := Object{"issuedAt": now.Add(c.a).Format(time.RFC3339Nano), "expires": now.Add(c.b).Format(time.RFC3339Nano)}
		if Fresh(p, now) != c.valid {
			t.Fatal(c)
		}
	}
}
func TestSubjectBindings(t *testing.T) {
	b := Binding{Tenant: "company", Namespace: "demo", Worker: "worker", Instance: "pod1", Session: "s1"}
	c, e := b.Channels("count", "cpu")
	if e != nil || c[0].Stream.Name != "wsal6emyo53ncikybfgalyrp6r4" || c[0].Consumer.Name != "cciv245y7w6yftiba7hmog4xipm" || c[3].Consumer.Name != "krltwqeehv5hwcm5o6of4jb3lea" {
		t.Fatal(e, c)
	}
	for _, s := range []string{"boot", "other.session", "*", ">", ""} {
		b.Session = s
		if _, e = b.Channels("count", "cpu"); e == nil {
			t.Fatal(s)
		}
	}
}
