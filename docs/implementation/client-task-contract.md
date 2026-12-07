# Phase 3 — Clients, briefs, tasks, and audit

This contract covers the clients, briefs, tasks, and audit stage of the [first-release sequence](./first-release-prs.md). All routes use the PR 2 bearer-token flow. Go resolves current membership on every request and derives `agencyId`, `userId`, and role from it. Apply tenant and record permissions to reads, writes, and retries. Staff responses use `Cache-Control: no-store`.

## Endpoints and field permissions

All paths are relative to `/api/staff`. Managers operate within their agency. Contributors operate on tasks currently assigned to them and on visual identity for clients referenced by those tasks.

| Method and path | Contract |
|---|---|
| `GET /members` | Manager reads active agency staff IDs and roles for assignment. |
| `GET /clients`, `GET /clients/{clientId}` | Manager reads client details and visual identity. |
| `POST /clients`, `PATCH /clients/{clientId}` | Manager writes `name` and `details`. Create initializes visual identity. |
| `GET /clients/{clientId}/visual-identity`, `PATCH /clients/{clientId}/visual-identity` | Manager or eligible contributor reads or replaces `visualIdentity` as plain text. Return the client ID, visual identity, and client version. |
| `GET /clients/{clientId}/brief` | Manager reads the current revision and brief version. |
| `GET /clients/{clientId}/brief/revisions`, `GET /clients/{clientId}/brief/revisions/{revisionId}` | Manager reads revision history or an exact revision. |
| `POST /clients/{clientId}/brief/revisions` | Manager supplies `body` and the expected brief `version`. Creates the brief on first save. |
| `GET /tasks`, `GET /tasks/{taskId}` | Manager reads agency tasks. Contributor reads their assigned tasks. List supports `clientId` and `status` filters within that scope. List and detail responses include the client ID and display name for customer tasks. Internal tasks return no client summary. The task response includes its due date. |
| `POST /tasks`, `PATCH /tasks/{taskId}` | Manager writes `title`, `instructions`, `status`, `kind`, `clientId`, `assigneeId`, `dueAt`, `briefRevisionId`, and `links`. Contributor may patch only `title`, `instructions`, `links`, and `status` on an assigned task. |
| `GET /tasks/{taskId}/comments`, `POST /tasks/{taskId}/comments` | Anyone who can read the task can list comments or append a comment with `body`. Go sets author and timestamp. |
| `GET /audit` | Manager lists agency audit entries, optionally filtered by `recordType` and `recordId`. |

Use opaque cursors for lists. Reject an entire write containing unknown or protected fields. Customer tasks require `clientId`. Internal tasks may stand alone. Assignees must be active agency staff. Brief revisions must match the task’s client and tenant. Ordinary task links are URLs and grant no record access. This phase rejects `contentIds` in every task write. When the Content board is implemented, managers alone can set content references, which must match the task’s client and tenant. Verify that contributors cannot use a task edit to gain access to another content piece. Validate the resulting record on every patch, including when `clientId` changes. Store `dueAt` as a UTC instant from an offset-qualified input. Reassignment revokes the previous contributor’s task and comment access on the next request. Visual identity access persists only through another current assignment.

## IDs, versions, and retries

- Go generates opaque, immutable IDs for clients, briefs, revisions, tasks, comments, and audit entries. Return IDs in saved records and use them for all references. Seeded records retain their IDs across seed runs.
- Mutable records start at integer `version: 1`. Each `PATCH` requires the last observed `version` and increments it atomically. Visual identity writes use the client’s version. Brief saves compare the brief’s version, using `0` for the first save. A stale version returns `409 version_conflict` with the current version after authorization. The caller must reload and reconcile before submitting a new edit.
- Require `Idempotency-Key` on every mutation. Use a unique `(agencyId, userId, key)` index and store a fingerprint of the method, target, and normalized payload, including the expected version. After checking current permissions, an identical retry returns the original status and response before checking the version. Reuse for a different request returns `409 idempotency_conflict`. Concurrent identical requests commit once. Return `201` for creates and `200` for reads and successful patches.
- Use stable error codes with `400` for malformed or invalid input, `401` for invalid credentials, `403` for inactive membership or forbidden operations on visible records, `404` for missing or inaccessible records, and `503` when a dependency prevents safe completion. Cross-tenant lookups and references reveal no record details.

## Brief revisions and audit

Each save appends an immutable revision with its ID, brief ID, body, author, UTC timestamp, and sequential revision number. Advance the current revision pointer in the same transaction. Tasks store their own instructions and optional exact `briefRevisionId`. A new revision leaves existing tasks intact. Only a manager can change the pinned revision.

Commit the business change, audit entry, and idempotency result in one MongoDB transaction. Audit entries are append-only and contain the audit ID, agency, actor, UTC timestamp, trusted entry point, operation, affected record IDs, and changed field names. Brief saves identify both the brief and the new revision. Failed writes and replays produce no additional audit entry. Keep tokens and meeting text out of operational logs.

## Acceptance tests

- Use the PR 2 fixtures to exercise manager and contributor permissions, cross-tenant reads and references, protected-field rejection, and immediate access revocation after reassignment. Verify that an old assignee loses list, direct read, write, and comment access after reassignment, and that another assignment preserves visual identity access. Create a task from a saved brief and verify the assignee sees its instructions, deadline, and client summary but cannot read manager-only client details or the brief or edit `dueAt`, `assigneeId`, or `briefRevisionId`.
- Race writes at the same version and verify one succeeds. Retry successful writes sequentially and concurrently, verify stable IDs and one audit entry, and verify changed payloads with the same key conflict. Revoke access before a replay and verify the replay is denied.
- Save successive brief revisions and verify their contents remain immutable, existing task instructions and revision pins stay intact, and a manager can explicitly repin a task.
- On transaction-capable MongoDB, inject a failure before commit and verify that the business record, audit entry, and idempotency result all roll back. Verify a subsequent retry succeeds and the audit entry records the correct actor, tenant, entry point, record IDs, and changed fields.
