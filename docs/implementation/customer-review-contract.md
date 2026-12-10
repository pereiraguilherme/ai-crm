# Customer review links

Managers select ready versions in a preparation and create a review. One piece can be present in one live review at a time. A replacement invalidates the previous link in the same transaction that activates its successor. A replacement can include a subset. Undecided pieces left out stay in review and are eligible for another link.

Staff operations use the [staff API conventions](./client-task-contract.md).

| Method and path | Behavior |
| --- | --- |
| `POST /api/staff/reviews` | Accepts the preparation ID, selected version IDs, and optional review ID to replace. Returns review metadata. |
| `GET /api/staff/reviews` | Lists agency reviews. Accepts a client filter and cursor. |
| `GET /api/staff/reviews/{id}/link` | Returns the share URL for a live review to a manager in the agency. |
| `POST /api/review/{id}/session` | Exchanges the fragment secret, from the configured app origin, for a review-scoped cookie. |
| `GET /api/review/{id}` | Returns the exact submitted versions, recorded decisions, expiry, and current server time. |
| `GET /api/review/{id}/media/{contentId}/{index}` | Streams one allowed preview, including a single video byte range. |
| `POST /api/review/{id}/decisions/{contentId}` | Accepts approval or a request for changes and updates the content stage. A request for changes creates one manager follow-up. |

Reviews are valid for 10 minutes from activation. Every review API request checks expiry and replacement. A decision records the exact reviewed version. An identical retry returns the existing decision while the link is live. A conflicting retry returns an error. Sharing a different version updates the version that governs approval reporting.

## Local setup

Set `APP_ORIGIN` to the exact web origin and set `REVIEW_SIGNING_KEY` to at least 32 random bytes encoded as hex. Generate a key with `openssl rand -hex 32` and keep it in local or deployment configuration. Compose passes the public origin and the private SeaweedFS configuration to Go. Use localhost during local development and HTTPS in deployment.

Use the browser's ASCII origin for internationalized domain names. Go normalizes hostname case, IPv6 spelling, and default ports before comparing the request origin.

`REVIEW_STREAMS_PER_LINK` defaults to four concurrent media requests. `REVIEW_STREAMS_PER_INSTANCE` defaults to eight. Both accept positive integers. A request above either limit receives a retryable HTTP 429. A stalled socket write times out after 30 seconds.

The server derives each link secret from the server key and the review ID, so the stored write result contains no reusable link credential. Customer session tokens are random and stored as digests. On rotation, a new link signature requires a new share URL. Active cookies expire according to their existing review.

[Test and media configuration](./preview-contract.md) · [Approved design](../designs/marketing-agency-workspace.md)
