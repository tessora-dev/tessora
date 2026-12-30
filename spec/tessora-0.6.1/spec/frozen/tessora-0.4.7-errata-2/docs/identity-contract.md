# Tessora identity integration contract

Use [0.4.7 contract authority](authority.md) and the topic owners listed there.


**0.3.3 clarification · R-10 · F04 and B01**  
This contract supersedes earlier product-specific identity integration wording. It preserves the principal wire shape and existing authentication requirements. No particular identity product, hosted account, SDK, database, endpoint layout or proprietary claim is required. Deployment configuration selects trusted identity sources. Workflows and capability manifests refer only to Tessora identities, policy actions and assignment rules.

## Responsibility and failure boundaries

| Contract | Input | Required result | Failure behavior |
|---|---|---|---|
| Authenticate | Credential, expected audience, configured trust profile and transport evidence | Verified issuer, opaque source subject, verified audience, expiry and authentication evidence | Invalid or expired credentials return 401. Unavailable required verification returns 503 |
| Resolve identity | Verified issuer and source subject, configured identity bindings | Stable internal subject and server-determined principal kind | No automatic linking. Reject unknown or ambiguous bindings |
| Resolve membership | Internal subject, requested tenant and namespace, current directory revision | Active membership, permitted assignments and effective delegation chain | Deny missing membership. Defer a protected decision if authoritative state is unavailable |
| Authorize | Resolved actor, action, scoped resource, current policy, release restrictions and applicable grants | Request-scoped decision and audit reference | Deny unless all applicable checks pass. No privilege gain from provider claims |
| Project principal | Verified identity plus permitted scope and effective permissions | Exactly the closed object in contracts/principal.schema.json | Never accept an externally supplied principal object as authentication evidence |

These are logical boundaries. They impose no additional network service or deployment topology. A deployment may satisfy them in process. A provider outage cannot silently activate a fallback identity or broaden access.

## Mapping rules

1. Choose a configured trust profile using trusted request context. Verify the credential under that profile before using any claims. OIDC authorization code with PKCE remains the browser profile. The HTTP bearer and mutual TLS requirements for nonhuman callers remain unchanged.
2. Resolve the exact pair of verified issuer and opaque subject. The external subject may contain characters outside the internal token grammar. Map it to an internal stable identifier without lossy normalization. Never link identities by email, name or matching provider subject alone.
3. In the principal object, issuer is the verified source issuer, subject is the canonical Tessora actor ID, and audience is the internal service identifier mapped from a verified audience. The path selects a requested scope. Tessora establishes tenant and namespace only after verifying membership. Map groups or roles through reviewed, versioned bindings. Never copy a provider permission list directly.
4. Effective permissions are restricted by current policy, membership, delegation, resource scope and applicable release or grant ceilings. A principal is a request projection. A task grant, approval or protected disposition still requires its own checks. Bound expires by the earliest relevant credential or session expiry.
5. Resolve manager, reviewer seat, employment and delegation through the membership contract. The identity provider need not own the directory. Recheck authority on assignment, decision, claim and protected execution. Fail closed on revoked access. A directory outage leaves a waiting approval unresolved, with no vote or effect.
6. Keep actor ID, issuer, binding and policy revisions, effective scope and decision reason in protected audit evidence. Preserve historical actor identity through provider migration. Never persist raw credentials in the workflow or broker.

## Substitution and acceptance

| ID | Scenario | Oracle |
|---|---|---|
| ID-01 | Replace the identity source and explicitly bind a verified new identity to the same internal actor | Actor and authorized scope remain stable. Issuer and binding revision reflect the new source. No graph, manifest or release change |
| ID-02 | Two issuers present the same subject or email without approved linkage | No shared identity, assignment or inherited approval |
| ID-03 | A valid credential claims an unauthorized namespace or reviewer role | The request cannot enter the scope or acquire that permission |
| ID-04 | The directory becomes unavailable during approval, then reports a revoked assignment | No approval while unavailable. Revoked actor denied after recovery |
| ID-05 | A caller supplies a principal object or a workload omits its required certificate | Reject before mutation, even if the supplied JSON validates |
| ID-06 | A deployment has no proprietary integration installed | The configured standard profile completes identity resolution without product-specific calls |

These design oracles supplement F04 and B01. They are independent of the numbered T and C runtime suites.
