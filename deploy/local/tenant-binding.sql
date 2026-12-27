-- Dedicated Compose login. A conflicting existing mapping must fail.
INSERT INTO wf_security.binding(login,login_oid,tenant,ns)
VALUES ('scheduler','scheduler'::regrole,'acme','lab');
