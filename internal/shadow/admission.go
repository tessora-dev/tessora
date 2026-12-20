package shadow

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"example.com/tessora/internal/native"
)

var waiting = errors.New("capacity_exhausted")
var noZone = errors.New("trust_zone_unavailable")

// reserve and settle are scoped scheduler commands. The caller first resolves
// the fixed slice and eligible trust zone from the protected deployment.
func (s *Simulation) reserve(ctx context.Context, id, dimension string, cost int, eligible bool) error {
	if !eligible {
		return noZone
	}
	if cost < 1 {
		return native.Denied
	}
	return s.transact(ctx, func(t *transaction) error {
		_, e := t.command("scheduler", "reserve", dimension, id, cost, func() (obj, error) {
			tag, e := t.Exec(ctx, "update capacity set used=used+$1 where bucket='slice' and dimension=$2 and ceiling-used>=$1", cost, dimension)
			if e != nil {
				return nil, e
			}
			if tag.RowsAffected() != 1 {
				return nil, waiting
			}
			return obj{}, t.one("insert into holds values('company','demo',$1,'execution','slice',$2,$3,$4,null,null)", id, dimension, cost, t.Now)
		})
		return e
	})
}
func (s *Simulation) settle(ctx context.Context, id, dimension string, spent int) error {
	if spent < 0 {
		return native.Denied
	}
	return s.transact(ctx, func(t *transaction) error {
		_, e := t.command("scheduler", "settle", dimension, id, spent, func() (obj, error) {
			return obj{}, t.one(`with closed as (update holds set released=$3 where owner_id=$1 and kind='execution' and bucket='slice' and dimension=$2 and released is null and amount>=$4 returning amount)
 update capacity set used=used-closed.amount+$4 from closed where bucket='slice' and dimension=$2`, id, dimension, t.Now, spent)
		})
		return e
	})
}

// Map shards carry only committed digests. The ordered logical value in this
// simulation is an array of digest strings. No page is larger than 64 KiB.
type Item struct {
	Key     string
	Content string
}

func (t *transaction) pages(run, direction string, keys []Item) (obj, error) {
	if len(keys) > 10000 {
		return nil, native.Denied
	}
	pages := []obj{}
	for start, chunk := range pageChunks(keys) {
		values := make([]string, len(chunk))
		for i, item := range chunk {
			values[i] = item.Content
		}
		if len(jsonBytesCanonical(values)) > 65536 {
			return nil, native.Denied
		}
		page := obj{"first": start, "count": len(chunk), "digest": hash(values), "ref": fmt.Sprintf("%s%d", direction, start)}
		if e := t.one("insert into map_pages values('company','demo',$1,'map',1,$2,$3,$4)", run, direction, start, page); e != nil {
			return nil, e
		}
		pages = append(pages, page)
	}
	if len(keys) == 0 {
		return obj{"inline": []string{}}, nil
	}
	return obj{"count": len(keys), "pages": pages}, nil
}
func pageChunks(keys []Item) func(func(int, []Item) bool) {
	return func(yield func(int, []Item) bool) {
		offset := 0
		for chunk := range slices.Chunk(keys, 512) {
			if !yield(offset, chunk) {
				return
			}
			offset += len(chunk)
		}
	}
}
func (s *Simulation) freeze(ctx context.Context, run string, items []Item) error {
	if len(items) > 10000 {
		return native.Denied
	}
	return s.transact(ctx, func(t *transaction) error {
		j, e := t.open(run)
		if e != nil {
			return e
		}
		manifest, e := t.pages(run, "input", items)
		if e != nil {
			return e
		}
		keys := make([]string, len(items))
		values := make([]string, len(items))
		for i, v := range items {
			keys[i] = v.Key
			values[i] = v.Content
		}
		if _, e = t.Exec(ctx, `insert into map_items(tenant,ns,run,node,generation,item_key,ordinal,input_hash)
 select 'company','demo',$1,'map',1,k,i-1,v from unnest($2::text[],$3::text[]) with ordinality as a(k,v,i)`, run, keys, values); e != nil {
			return e
		}
		return j.emit("MapFrozen", obj{"node": "map", "generation": 1, "content": hash(manifest)})
	})
}

// Complete a bounded shard, then elect the single publisher under the run
// lock. Reject changed outputs and unknown keys in the same transaction.
func (s *Simulation) complete(ctx context.Context, run string, batch []Item) (obj, error) {
	if len(batch) > 32 {
		return nil, native.Denied
	}
	var manifest obj
	err := s.transact(ctx, func(t *transaction) error {
		j, e := t.open(run)
		if e != nil {
			return e
		}
		keys := []string{}
		values := []string{}
		for _, v := range batch {
			keys = append(keys, v.Key)
			values = append(values, v.Content)
		}
		tag, e := t.Exec(ctx, `update map_items m set output_hash=v from unnest($2::text[],$3::text[]) as a(k,v)
 where run=$1 and node='map' and generation=1 and item_key=k and (output_hash is null or output_hash=v)`, run, keys, values)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != int64(len(batch)) {
			return native.Denied
		}
		var ready bool
		if e = t.row(`select exists(select 1 from history where run=$1 and kind='MapFrozen') and not exists(select 1 from map_items where run=$1 and node='map' and generation=1 and output_hash is null)`, run).Scan(&ready); e != nil || !ready {
			return e
		}
		manifest, e = t.command("scheduler", "join", run, "map1", obj{}, func() (obj, error) {
			rows, e := t.Query(ctx, "select item_key,output_hash from map_items where run=$1 and node='map' and generation=1 order by ordinal", run)
			if e != nil {
				return nil, e
			}
			defer rows.Close()
			var all []Item
			for rows.Next() {
				var i Item
				if e = rows.Scan(&i.Key, &i.Content); e != nil {
					return nil, e
				}
				all = append(all, i)
			}
			if e = rows.Err(); e != nil {
				return nil, e
			}
			m, e := t.pages(run, "output", all)
			if e != nil {
				return nil, e
			}
			return m, j.emit("MapCompleted", obj{"node": "map", "generation": 1, "output": hash(m)})
		})
		return e
	})
	if err != nil {
		return nil, err
	}
	return manifest, nil
}
