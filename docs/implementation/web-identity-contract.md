# PR 2 — Web identity and tenant operation contract

Production staff sign-in uses Auth0, current membership lookup in Go, and a local React, Go, and MongoDB bootstrap. For local demos, `make up` enables a development-only manager session and seeds the sample workspace automatically. No Auth0 account or configuration is needed locally. Set `DEV_AUTH=false` to use Auth0. Never enable development authentication in a public deployment.

## Auth0 subject binding

React signs staff in through Auth0 and sends the Go API access token as `Authorization: Bearer <token>`. Go validates the signature against the configured issuer’s signing keys and checks issuer, API audience, expiry, and a nonempty `sub`.

Bind each staff user to a unique `(issuer, subject)` pair. Bootstrap creates the binding explicitly. Email and display name are profile data. Sign-in never creates a staff user or membership. Go resolves the current membership from MongoDB on each authenticated request and derives the tenant and role from that record. Enforce one membership per staff user with a unique index. Browser parameters and token claims cannot select the tenant or role.

## Go membership response

`GET /api/staff/me` returns `200 OK` with `Cache-Control: no-store` and the signed-in staff context.

```json
{
  "userId": "demo-manager",
  "agencyId": "demo-agency",
  "role": "manager"
}
```

`role` is `manager` or `contributor`. React uses the response to render the staff shell. Go owns access decisions. Return `401` for a missing or invalid token, `403` for a valid identity without an active staff membership, and `503` when a dependency failure prevents membership resolution. Error responses expose a stable code and omit account and tenant details.

## Bootstrap and health

`make up` starts React, Go, and a single-node MongoDB replica set with a named volume, then seeds the local demo workspace. `make seed` can be rerun safely. In development-auth mode, the workspace opens as the demo manager. With `DEV_AUTH=false`, seed the manager, contributor, and second manager using their Auth0 subjects before signing in.

| Endpoint | Behavior |
| --- | --- |
| `GET /healthz` | Returns `200` while Go can serve HTTP, including during a MongoDB outage. |
| `GET /readyz` | Returns `200` after initialization when MongoDB is reachable and the transaction-capable replica set and required indexes are ready. Otherwise returns `503`. |

Both health endpoints are unauthenticated and return only status. Compose uses `/readyz` for Go readiness.

## Parity boundary

Go owns the identity-to-membership lookup that web and future delegated MCP requests will share. PR 2 validates the web credential path. Codex sign-in, delegated token exchange, MCP authorization and audit parity, and agency business operations are outside this PR. A token issued solely for MCP fails the Go API audience check. Real Auth0 web sign-in is a web release gate independent of Codex validation.

## Acceptance tests

- Start from fresh Compose volumes. Verify readiness, run `make seed` twice, and confirm stable IDs and one membership per fixture user. Verify duplicate subjects and conflicting bindings fail without changing existing fixtures.
- Use local signed test tokens to verify each fixture’s exact membership response. Verify `401` for missing, expired, or invalid tokens, wrong issuer or audience, and missing subject. Verify `403` for an unbound subject with a matching email and for a bound user without an active membership.
- Present a valid token while supplying another agency ID or role in the request. Confirm the response still reflects the caller’s stored membership. Change the stored role or revoke membership and verify the next call with the same valid token reflects the change.
- Interrupt MongoDB and verify `/healthz` stays at `200`, `/readyz` returns `503`, and membership lookup returns `503`. Restore MongoDB and verify recovery.
- For release validation, sign in through configured Auth0 in React as the manager and contributor and verify that Go resolves their seeded roles and agency. Run this check independently of Codex.
