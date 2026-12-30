-- Probe under an assigned retention login, after scope setup and retention lock.
WITH candidates AS (
 SELECT tenant,ns,session_id,operation,stream_key,seq,received FROM tessora.pulses
 ORDER BY received,tenant,ns,session_id,operation,stream_key,seq LIMIT 5000
)
DELETE FROM tessora.pulses p USING candidates c WHERE
 (p.tenant,p.ns,p.session_id,p.operation,p.stream_key,p.seq,p.received)=
 (c.tenant,c.ns,c.session_id,c.operation,c.stream_key,c.seq,c.received);
