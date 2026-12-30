-- Optional reference application only. Requires completed core and its existing roles.
CREATE SCHEMA payment;
CREATE TABLE payment.account_versions(
 tenant tessora.token,ns tessora.token,account tessora.token,revision bigint CHECK(revision>0),
 beneficiary tessora.token NOT NULL,vault_ref tessora.token NOT NULL,record_digest tessora.digest NOT NULL,
 state text NOT NULL CHECK(state IN ('ACTIVE','REVOKED')),PRIMARY KEY(tenant,ns,account,revision),
 FOREIGN KEY(tenant,ns) REFERENCES tessora.scopes);
ALTER TABLE payment.account_versions ENABLE ROW LEVEL SECURITY;
ALTER TABLE payment.account_versions FORCE ROW LEVEL SECURITY;
CREATE POLICY scope ON payment.account_versions USING(tenant=current_setting('app.tenant',true) AND ns=current_setting('app.ns',true));
GRANT USAGE ON SCHEMA payment TO tessora_issuer,tessora_effect;
GRANT SELECT,INSERT ON payment.account_versions TO tessora_issuer;
GRANT SELECT ON payment.account_versions TO tessora_effect;
CREATE FUNCTION payment.publish_account() RETURNS trigger LANGUAGE plpgsql SET search_path=pg_catalog AS $$
BEGIN
 INSERT INTO tessora.resource_heads(tenant,ns,resource,revision,binding,enabled)
 VALUES(NEW.tenant,NEW.ns,NEW.account,NEW.revision,NEW.record_digest,NEW.state='ACTIVE')
 ON CONFLICT(tenant,ns,resource) DO UPDATE SET revision=excluded.revision,binding=excluded.binding,enabled=excluded.enabled;
 RETURN NEW;
END $$;
CREATE TRIGGER publish_account AFTER INSERT ON payment.account_versions FOR EACH ROW EXECUTE FUNCTION payment.publish_account();
