-- Only for a fresh R03 staging cell. Provision after the migration job.
INSERT INTO wf_security.binding(login,login_oid,tenant,ns) VALUES
 ('api','api'::regrole,'acme','staging'),
 ('scheduler','scheduler'::regrole,'acme','staging'),
 ('dispatcher','dispatcher'::regrole,'acme','staging');
