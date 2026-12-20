package shadow

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"testing"

	"example.com/tessora/internal/verify"
)

func TestScheduling(t *testing.T) {
	const db = "scheduling"
	s := setup(t, db)
	ctx := t.Context()
	controller := *s
	controller.DB = connect(t, "PUBLISHER", db)
	check(t, controller.transact(ctx, func(tx *transaction) error {
		_, e := tx.Exec(ctx, `insert into capacity(tenant,ns,bucket,dimension,ceiling)values('company','demo','slice','slots',16),('company','demo','slice','microusd',10000000)`)
		return e
	}))
	for i := range 16 {
		check(t, s.reserve(ctx, fmt.Sprintf("job%d", i), "slots", 1, true))
	}
	if s.reserve(ctx, "over", "slots", 1, true) != waiting || s.reserve(ctx, "untrusted", "slots", 1, false) != noZone {
		t.Fatal("T08")
	}
	check(t, s.settle(ctx, "job0", "slots", 0))
	if s.reserve(ctx, "untrusted", "slots", 1, false) != noZone {
		t.Fatal("trust fallback")
	}
	t.Log("T08 saturated 16, blocked capacity and trust zone independently")
	type attempt struct {
		id string
		e  error
	}
	out := make(chan attempt, 100)
	start := make(chan struct{})
	for i := range 100 {
		worker := *s
		worker.DB = connect(t, "KERNEL", db)
		go func() {
			<-start
			id := fmt.Sprintf("agent%d", i)
			out <- attempt{id, worker.reserve(ctx, id, "microusd", 8000000, true)}
		}()
	}
	close(start)
	wins := 0
	var id string
	for range 100 {
		a := <-out
		if a.e == nil {
			wins++
			id = a.id
		} else if a.e != waiting {
			t.Fatal(a.e)
		}
	}
	if wins != 1 {
		t.Fatal(wins)
	}
	for range 2 {
		check(t, s.settle(ctx, id, "microusd", 8000000))
	}
	check(t, s.transact(ctx, func(tx *transaction) error {
		var used int
		if e := tx.row("select used from capacity where dimension='microusd'").Scan(&used); e != nil {
			return e
		}
		if used != 8000000 {
			t.Fatal(used)
		}
		if e := tx.one("insert into cases(tenant,ns,id,business_key)values('company','demo','c','mapping')"); e != nil {
			return e
		}
		return tx.one("insert into runs(tenant,ns,id,case_id,release,state)values('company','demo','r','c',$1,'ACTIVE')", s.Plan.Release)
	}))
	t.Log("T09 one of 100 committed 8000000 microUSD, duplicate settlement unchanged")
	items := make([]Item, 10000)
	for i := range items {
		items[i] = Item{fmt.Sprintf("k%d", i), hash(i)}
	}
	rng := rand.New(rand.NewPCG(17, 9))
	rng.Shuffle(len(items), func(i, j int) { items[i], items[j] = items[j], items[i] })
	if s.freeze(ctx, "r", []Item{items[0], items[0]}) == nil {
		t.Fatal("duplicate key")
	}
	check(t, s.freeze(ctx, "r", items))
	check(t, func() error { _, e := s.complete(ctx, "r", items[:32]); return e }())
	if _, e := s.complete(ctx, "r", []Item{{items[0].Key, hash("changed")}}); e == nil {
		t.Fatal("rewritten")
	}
	shuffled := slices.Clone(items)
	rng.Shuffle(len(items), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
	for chunk := range slices.Chunk(shuffled, 32) {
		_, e := s.complete(ctx, "r", chunk)
		check(t, e)
	}
	m, e := s.complete(ctx, "r", items[:1])
	check(t, e)
	if !verify.FixtureShape(jsonBytes(m), s.Plan.files["contracts/page-manifest.schema.json"]) {
		t.Fatal("manifest")
	}
	n := 0
	for _, p := range m["pages"].([]any) {
		page := p.(obj)
		if int(page["first"].(float64)) != n {
			t.Fatal("ordinal")
		}
		var expected []string
		for range int(page["count"].(float64)) {
			expected = append(expected, items[n].Content)
			n++
		}
		if hash(expected) != page["digest"] {
			t.Fatal("wrong order")
		}
	}
	if n != 10000 {
		t.Fatal(n)
	}
	check(t, s.transact(ctx, func(tx *transaction) error {
		var count int
		e := tx.row("select count(*) from history where kind='MapCompleted'").Scan(&count)
		if count != 1 {
			t.Fatal(count)
		}
		return e
	}))
	t.Log("T10/C12 10000 keys, 20 ordered pages, 32 per batch, one join", hash(m))
}
