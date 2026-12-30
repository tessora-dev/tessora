-- Independent census after the clients exit, with the tenant's runtime login.
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL wf.tenant = :'tenant';
SET LOCAL wf.ns = 'lab';
WITH positions AS (
  SELECT p.root,p.run_id,p.generation
  FROM wf.chain_position p
  WHERE NOT EXISTS (SELECT FROM wf.children c WHERE c.child_id=p.run_id)
), heads AS (
  SELECT DISTINCT ON (root) root,run_id,generation
  FROM positions ORDER BY root,generation DESC
), family AS (
  SELECT root,run_id FROM positions
  UNION
  SELECT p.root,c.child_id FROM positions p JOIN wf.children c ON c.run_id=p.run_id
), counts AS (
  SELECT f.root,count(a.id) AS attempts,count(o.task_id) AS results
  FROM family f JOIN wf.tasks t ON t.run_id=f.run_id
  LEFT JOIN wf.attempts a ON a.task_id=t.id
  LEFT JOIN wf.outputs o ON (o.task_id,o.epoch)=(a.task_id,a.epoch)
  GROUP BY f.root
), receipts AS (
  SELECT disposition->'Value'->>'id' AS root, count(*) AS n
  FROM wf.inbox GROUP BY 1
)
SELECT coalesce(json_agg(json_build_object(
  'root',h.root,'current',h.run_id,'migrated',h.generation=1,
  'status',r.state,'kind',CASE WHEN r.input ? 'items' THEN 'map' ELSE 'review' END,
  'attempts',c.attempts,'results',c.results,'receipts',b.n
) ORDER BY h.root),'[]'::json)
FROM heads h JOIN wf.runs r ON r.id=h.run_id
LEFT JOIN counts c USING(root) LEFT JOIN receipts b USING(root);
COMMIT;
