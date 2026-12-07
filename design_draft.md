# Marketing Agency Workspace with MCP

**Author** Guilherme Silva  
**Status** Draft  
**Date** 2026-12-03  
**Source** [Approved concepts brief](./concepts_brief.md)

## Overview

The workspace helps marketing agencies turn client meetings into briefs and assigned work, produce content, collect customer decisions, and track deliveries. Managers oversee the work, contributors produce and revise it, and customers review the exact versions shared with them. Managers and contributors can work in the app or use a connected agent such as Codex through the Model Context Protocol (MCP).

## The Problem

A change communicated in a meeting can affect a brief, an assignment, or a content draft. When those records are updated separately, contributors can lose track of which instructions apply, customers can review the wrong version, and managers can have trouble seeing where work is late. Agent access adds another place where a change can be made. The agency needs consistent permissions and an audit history across the app and MCP.

## Goals

- Let managers turn a meeting transcript into a client brief with a connected agent, create or update assignments, and set due dates. An update to the shared brief changes assigned work only when a manager updates the task.
- Give staff separate Task and Content Kanban boards. Customer tasks identify the client directly, internal tasks can stand alone, and task cards can link to related content. Contributors can edit assigned task content and status, relevant visual identity data, and linked creative work. Managers control assignments and deadlines.
- Let managers share one or several pieces through a link valid for 10 minutes. The customer page shows the exact submitted versions as feed posts, carousels, Reels, or Stories using supported images and videos, including Drive-backed media. Managers choose what to include when replacing a link, and the earlier link expires immediately. Keep private media copies only while an active link needs them.
- Record approval or a request for changes separately for each piece. Generating a link moves selected pieces to In Review. A customer decision moves each piece to Approved or Changes Requested. Each piece sent back creates one follow-up task for the manager who generated the link.
- Give managers an executive dashboard for task progress and customer deliveries. Track approval and publishing deadlines separately. Customer approval completes the review milestone. Managers record publication manually, and the recorded time feeds the dashboard.
- Apply agency and role permissions consistently across the app and authenticated MCP. Authorized changes take effect immediately with an audit record. Give each agency its own tenant and each staff account one agency in the first release.

## Non-Goals

- Multi-contributor editing of the same piece, staff accounts that span agencies, and agency-specific layouts or branding.
- Standalone team chat, structured onboarding, advanced reporting, training and document hubs, and gamification. Task comments support discussion within assignments.
- Building an identity provider that ships with the platform. That is a future release feature.
- Automated Instagram and Facebook publishing, Google Calendar integration, and built-in transcript processing. Drive is the first integration. Social publishing follows it.

## Open Questions

- Will Auth0 support the web and MCP sign-in flows with the target Codex client? Validate both before treating the provider choice as final.

## Critical User Journeys

- **Meeting to assignment.** Given a manager with a meeting transcript and a client record, when the manager uses Codex to save a brief and assign a task, the contributor sees the client and task instructions in My Tasks. Later brief revisions leave the task instructions intact until a manager updates the task.
- **Draft to customer decision.** Given submitted pieces with previews ready, when a manager shares a selected set, the pieces move to In Review. The customer can approve one piece and request changes to another. Each decision updates the reviewed piece, and each revision request creates one follow-up task for the manager who generated the link.
- **Replacement and expiry.** Given an active link, when a manager issues a replacement, the old link stops accepting new media requests and decisions, even from an already-open page. The replacement has its own selected versions and 10-minute window.
- **Delivery reporting.** Given a piece with approval and publication deadlines, when the customer approves it and a manager later records its publication time, the dashboard evaluates each milestone against its own deadline.

## Technical Plan (Architecture)

```text
React staff app ---------------------> Go API ------> MongoDB
Codex --> Python MCP service ---------^   |
Customer review page -----------------^   +---------> Private preview storage
                                          |
                                  Preview worker <--> Google Drive
                                          |
                                          +---------> Private preview storage

Browser sign-in --> Identity provider --> app session or MCP access token
```

### Components and interfaces

- **React web app.** Staff routes cover the dashboard, client workspace, Task board, and Content board. The customer route opens a focused review page. The app displays capabilities returned by Go and refreshes records after writes. Go enforces the same rules regardless of which UI action or MCP tool initiated the write.
- **Go service.** One application owns tenant access, client records, briefs, tasks, content, reviews, audit, and reporting. Staff API operations cover client and brand updates, brief revisions, task assignment and edits, content drafts and submissions, review preparation and sharing, and manual publication. Customer operations load the review, stream approved-to-view media, and record one decision for a piece in the link. Reporting reads operational records and links counts back to the records they represent.
- **Python MCP service.** Expose a hosted HTTPS endpoint that uses Streamable HTTP. Provide staff tools for reading and updating clients, briefs, tasks, and creative work within each role’s permissions. Codex opens browser sign-in through the identity provider. Python checks the token issued for MCP. Python uses Auth0 token exchange to obtain a delegated access token intended for the Go API. The token identifies the staff user and the MCP service acting on their behalf. Go checks the token issuer, audience, expiry, and delegation, then resolves the user's current tenant and role and applies record-level checks. Validate that the Auth0 tenant supports this flow. [Auth0 delegated token exchange guidance](https://auth0.com/blog/securing-ai-agents-with-auth0-cimd-token-exchange/)
- **Preview worker.** Fetch authorized Drive files, verify source identity, prepare playable previews, and track readiness before sharing. The worker claims preview and cleanup jobs from MongoDB using time-limited leases. Expired leases let another attempt recover work after a crash. Failed attempts are retried with backoff, and repeated cleanup attempts safely handle already-deleted objects. Object storage holds temporary media. MongoDB holds references and state. Run the worker as a separate Go process from the same repository and deploy it as its own Compose service. Deploy a private object store alongside the app in both local Compose and the first-release deployment. Keep object access internal to Go and the worker. Use SeaweedFS through its S3-compatible API. Start with its single-node container for local Compose. Keep its S3, admin, and WebDAV endpoints off the public network. [SeaweedFS quick start](https://github.com/seaweedfs/seaweedfs#quick-start)

### Data and authorization

| Record | Responsibility |
| --- | --- |
| Agency, user, membership | One tenant per agency and one agency per staff account. Membership determines staff role and tenant. |
| Client and visual identity | Client details and brand data. Contributor access follows their assigned work. |
| Brief and brief revision | Current brief and saved revisions. A task retains its own instructions and the brief revision used by the manager. |
| Task and comment | Work instructions, assignee, due date, status, client when applicable, and optional content links. Comments carry author and time. A linked content piece must belong to the task’s client and tenant. |
| Content piece and version | The piece has review and publication deadlines and a recorded publication time. A submitted version preserves the caption, layout, ordered media references, and source version identifiers. |
| Review and decision | The review records its creator, exact selected versions, activation, and expiry. Decisions identify the reviewed piece and version. |
| Background job | Tracks preview and cleanup work, readiness time, lease owner and expiry, attempt count, and retry status. Only the current lease holder can complete the job. |
| Audit entry | Actor, tenant, time, entry point, affected record, and changed fields. A customer action refers to the review link record without storing its secret. |

Managers control assignments, deadlines, briefs, and approval links. Contributors edit their assigned tasks, relevant client visual identity, and linked creative work. Customers gain access only to the versions in a valid link. Tenant and record checks apply to reads as well as writes.

### Writes, conflicts, and expiry

- Save an authorized edit and its audit entry in one MongoDB transaction. Use record versions when edits could overwrite each other and a stable request key for operations that may be retried, such as creating tasks from a transcript.
- Activate a replacement review, invalidate its predecessor, and move selected content to In Review in one transaction. The old review stops accepting new decisions immediately. Expiry and replacement also block new media requests.
- Save each customer decision and its content transition together. For a request for changes, save the follow-up task in that transaction and assign it to the review link creator. A unique key on the review and piece prevents duplicate decisions and follow-ups when a request is retried.
- Authorized users can manually move a content card to any Content board column, including Draft, In Review, Changes Requested, Approved, Scheduled, and Published. Audit manual stage changes. The automatic review transitions still apply when a link is generated or a customer responds. Dashboard milestones use recorded customer decisions and publication timestamps as their evidence.
- An approval satisfies the review milestone. A changes request leaves that milestone open. Manual publication records the actual time for the dashboard and leaves the card in its current column.
- Preserve open review links and submitted records across deployments. Log request identifiers, failed operations, and cleanup status while keeping review secrets and meeting text out of operational logs.

## Drive Preview Delivery

The first release streams previews through Go from private, temporary object storage. A background worker reads the selected Drive files, verifies that they match the submitted version, creates browser-playable previews as needed, and makes the review ready to share. The 10-minute window starts at sharing, once previews are ready. Go checks whether the link is active for each new media request. Expiry or replacement blocks new access immediately. A cleanup job deletes copies no active review needs, with retries and a storage lifecycle rule as a fallback for abandoned files. Media already downloaded to a device cannot be recalled. [Google Drive download documentation](https://developers.google.com/workspace/drive/api/guides/manage-downloads)

**First release.** The browser requests media from Go, which checks the review and streams bytes from private storage, including range requests for video seeking. This keeps authorization and revocation on one path. Large videos or many concurrent viewers can use substantial network capacity on the Go service and compete with normal API requests.
**Future option.** A CDN serves bytes from a private origin after checking the review with Go on every viewer request, including cache hits. This reduces media traffic through Go and can improve delivery to distant reviewers. It adds CDN configuration and an authorization lookup on each request. If that lookup is unavailable, protected media requests must fail closed. A signed CDN URL alone keeps working until its own expiration and cannot meet immediate replacement revocation. [CloudFront signed URL behavior](https://docs.aws.amazon.com/AmazonCloudFront/latest/DeveloperGuide/private-content-signed-urls.html)

## Alternatives Considered

### Resolve task instructions from the current brief

This keeps task views synchronized with the latest client information and avoids maintaining a record of which brief revision was used. A briefing edit could also change work that a manager already assigned. The approved brief calls for task instructions to change when the manager updates the task. Store the task instructions and their brief revision together.

### Give the web app and MCP independent write paths

Separate write paths let each interface shape its operations independently. They also duplicate permission checks, validation, and audit behavior. The approved brief calls for one Go write path so each entry point applies the same business rules and records changes the same way.

### Open the latest draft from the customer link

Resolving the latest draft makes it easier to update a piece while a review is open. It can also change the media between the time the customer opens the page and the time they respond. The approved brief instead ties the customer decision to the precise version shared.

### Deliver previews through an access-checking CDN in the first release

A CDN can reduce Go's bandwidth use and improve delivery to distant viewers. Immediate invalidation on link replacement still requires checking the link on each viewer request. That adds CDN configuration and an authorization dependency. The author chose Go streaming for the first release. A CDN remains a future delivery option if media traffic warrants it.

## Detailed Implementation Plan

Use one monorepo with `backend/` for Go, `mcp/` for Python, and `web/` for React. Keep Docker Compose and local configuration at the root. Provider-specific adapters and production deployment manifests depend on the choices listed at the end of this section.

| Order | Proposed file | Change and purpose |
| --- | --- | --- |
| 1 | `backend/go.mod` and `backend/go.sum` | Declare and lock dependencies for the API, MongoDB, and integration adapters. |
| 1 | `backend/cmd/api/main.go` | Start Go, connect MongoDB, load configuration, register routes, and shut down API requests cleanly. |
| 1 | `backend/cmd/preview-worker/main.go` | Start the separate Go worker. Claim preview and cleanup jobs, retry recoverable failures, and shut down without losing claimed work. |
| 1 | `backend/internal/config/config.go` | Validate application URLs, database and storage settings, OAuth configuration, and media limits at startup. |
| 1 | `backend/internal/httpapi/router.go` | Mount staff, customer review, media, and dashboard endpoints with the appropriate authentication and request tracing. |
| 1 | `backend/internal/auth/access.go` | Resolve staff roles and tenant membership, verify API credentials, and enforce agency, role, and record access. Review access uses the validated link and its selected versions. |
| 1 | `backend/internal/db/mongo.go` | Provide MongoDB session and transaction handling. Ensure unique membership, request key, and review decision indexes plus indexes for tenant-scoped queues, deadlines, and preview cleanup queries. Index job eligibility and lease expiry for atomic worker claims. |
| 1 | `backend/internal/audit/audit.go` | Persist the actor, tenant, entry point, affected record, and changed fields in the same transaction as the write. Omit review secrets and transcript contents from operational logs. |
| 2 | `backend/internal/client/client.go` | Store client details and visual identity. Scope contributor access to clients linked to assigned work. |
| 2 | `backend/internal/brief/brief.go` | Save immutable brief revisions and an updated current revision pointer. Expose an operation to save agent-generated brief content. |
| 2 | `backend/internal/task/task.go` | Store assignments, instructions, comments, links, brief revision references, and status. Require a client for customer work. Validate content references against the tenant and client. Enforce manager control of due dates and assignment, and deduplicate creation retries. |
| 2 | `backend/internal/httpapi/staff.go` | Map staff HTTP inputs to client, brief, task, and content operations. Return saved records and explicit permission, validation, or version conflict errors. |
| 3 | `backend/internal/content/content.go` | Manage drafts, immutable submitted versions, review and publishing deadlines, and manual publication timestamps. Retain layout, caption, media order, and source identity per submitted version. |
| 3 | `backend/internal/media/drive.go` | Read authorized media from Drive and verify it matches the submitted source. Surface changed or unavailable files before sharing. |
| 3 | `backend/internal/media/storage.go` | Use the SeaweedFS S3 endpoint to write private preview objects, read video byte ranges, and delete individual objects. |
| 3 | `backend/internal/media/preview.go` | Prepare image and browser-playable video previews, store temporary copies privately, and track readiness and pending deletion. Cleanup retries must converge after partial failures. |
| 3 | `backend/internal/review/review.go` | Generate high-entropy link tokens, store token digests, and scope links to selected versions and the creating manager. Activate sharing for 10 minutes. Replace the prior link and move selected pieces to In Review in one transaction. Save each decision and resulting stage together, creating exactly one manager task per piece sent back. |
| 3 | `backend/internal/httpapi/customer.go` | Render review data through JSON endpoints, accept one decision per piece, and validate link access on every media request. Stream authorized private previews with range support. Return a clear expired or replaced state. |
| 4 | `backend/internal/report/dashboard.go` and `backend/internal/httpapi/dashboard.go` | Query tenant-scoped task counts and delivery milestone status with client and date filters. Use customer approval time and recorded publication time against their respective deadlines. Return filters for drill-down lists. |
| 5 | `mcp/pyproject.toml` and `mcp/uv.lock` | Declare and lock the Python service dependencies, including MCP, HTTP, and token verification. |
| 5 | `mcp/src/agency_mcp/server.py` | Expose Streamable HTTP, publish authorization discovery information, and verify incoming MCP access tokens. |
| 5 | `mcp/src/agency_mcp/api.py` | Exchange the MCP token for a Go API token through Auth0 and call Go with the delegated token. Carry request keys across retried writes and translate API errors into actionable tool responses. |
| 5 | `mcp/src/agency_mcp/tools.py` | Expose client, brief, task, visual identity, and creative operations using the same Go permissions as the web app. Keep review and publication actions aligned with their staff role gates. |
| 6 | `web/package.json`, `web/package-lock.json`, `web/tsconfig.json`, `web/vite.config.ts`, and `web/index.html` | Describe and lock frontend dependencies, configure the TypeScript build, and provide the React entry page. |
| 6 | `web/src/main.tsx`, `web/src/routes.tsx`, `web/src/styles.css`, and `web/src/api.ts` | Mount React, route staff and customer views in the same app, define shared layout styles, and handle request transport and error states. |
| 6 | `web/src/staff/StaffLayout.tsx` and `web/src/staff/Dashboard.tsx` | Provide role-aware staff navigation, task and delivery charts, filters, and drill-downs. |
| 6 | `web/src/staff/ClientWorkspace.tsx` | Display client details, brief revisions, visual identity, tasks, content, and record history. |
| 6 | `web/src/staff/TaskBoard.tsx` and `web/src/staff/TaskDetail.tsx` | Provide separate task queues and My Tasks with role-scoped actions, comments, due dates, and links to related content cards. |
| 6 | `web/src/staff/ContentBoard.tsx` and `web/src/staff/ContentDetail.tsx` | Edit and submit creative work, prepare previews, select pieces for review, generate and replace links, move cards manually to any Content board column under role permissions, and record publication. |
| 6 | `web/src/review/ReviewPage.tsx` and `web/src/review/ContentPreview.tsx` | Render the exact submitted feed post, carousel, Reel, or Story. Show expiry and decision state per piece. Support approval and feedback on mobile and desktop. |
| 7 | `backend/internal/review/review_test.go` and `backend/internal/httpapi/access_test.go` | Verify tenant and role checks, link replacement, expiry, per-piece decisions, and transaction and retry behavior against a MongoDB test deployment. |
| 7 | `mcp/tests/test_tools.py` and `web/e2e/review.spec.ts` | Verify MCP permission parity and the browser path from a manager sharing multiple pieces to independent decisions, stage changes, and follow-ups. |
| 7 | `compose.yaml` | Run React, Go, Python MCP, MongoDB, and a private object store for previews together. Run SeaweedFS with a named volume on the internal Compose network. Configure a private preview bucket and service credentials. Wire service URLs and health checks. Start Go after MongoDB is ready for transactions. Run the preview worker as a separate service using the backend build, with its own command and health check. |
| 7 | `backend/Dockerfile`, `mcp/Dockerfile`, and `web/Dockerfile` | Build the three application services from their locked dependencies and run them with Compose. Include video conversion tooling in the image that runs the preview worker. |
| 7 | `dev/mongo-init.js` | Initialize the single-node MongoDB replica set used by Compose so local writes can use the same transaction semantics as production. |
| 7 | `dev/seed.json` | Provide a demo agency, client, tasks, and content metadata for checking the dashboard and both Kanban boards. |
| 7 | `dev/seed.go` | Define an idempotent demo seed command that creates local records and maps manager and contributor identities after the authentication provider is configured. |
| 7 | `.env.example` and `.gitignore` | Document local ports, service URLs, identity and Drive configuration, and preview settings. Keep local secrets and generated files out of Git. |
| 7 | `Makefile` | Provide root commands for starting, stopping, inspecting, seeding, and testing the Compose stack. Print available commands with `make help`. |
| 7 | `README.md` | Document the Makefile commands, underlying Compose invocation, and the steps to exercise review and MCP. Explain how to configure real OAuth and Drive access for integration testing. |

### Local Compose workflow

Run `make up` from the repository root, then `make seed` and open the React app to inspect the dashboard and boards. Compose uses named volumes for MongoDB and preview storage.

| Command | Behavior |
| --- | --- |
| `make help` | List the available commands. |
| `make up` | Build and start the Compose stack in the background. |
| `make ps` | Show container status and health. |
| `make logs` | Follow logs from the Compose services. |
| `make seed` | Load demo records. Running it again reuses the same demo data. |
| `make test` | Run the Go, Python, and React verification commands using the local test services. |
| `make down` | Stop the stack and preserve named volumes. |

Configure the selected identity provider for authenticated staff use and real Drive credentials for end-to-end Drive review. Testing the hosted-style Codex sign-in flow also needs a reachable HTTPS MCP endpoint and the corresponding OAuth configuration. Compose is the local development and demo entry point.

### Verification plan

- From a fresh checkout, start the stack with Compose and confirm that all services are healthy, demo data loads, and MongoDB transactions work. Build Go, Python, and React from locked dependencies and run component and integration tests.
- Use a manager and a contributor in one agency and a staff user in another. Confirm equivalent app and MCP behavior, including denied cross-tenant reads and manager-only due date changes.
- Run a real Codex sign-in and create tasks from a transcript. Retry the request and verify that each task and audit entry appears once.
- Share several pieces, play and seek video, approve one piece, and request changes to another. Verify separate content stages and one manager follow-up per piece sent back. Replace the link and verify that an open old page cannot request more media or submit decisions.
- Move a card manually through every Content board column and verify that each move is audited. Verify that the dashboard uses customer approvals and recorded publication times for milestone completion.
- Let a review expire and verify customer access stops immediately. Confirm temporary objects are deleted from SeaweedFS and decision history remains. Verify that browser clients cannot reach the object store directly. Verify the dashboard against known approval and manual publication timestamps.

### Decisions needed before implementation

- Validate Auth0 for web and MCP sign-in. Configure the MCP client registration approach and an access token for the MCP endpoint. Sign in to React and Codex with the same staff account, then verify that Go resolves the same membership and records that actor on an MCP write. Verify that Auth0 token exchange preserves user and service identity and that Go rejects a token intended for MCP when presented directly to the API. [Auth0 MCP client registration guidance](https://auth0.com/blog/registering-mcp-clients-with-cimd-in-auth0/)

### Roadmap

- Evaluate a dedicated queue for preview and cleanup jobs as workload grows. The first release stores jobs in MongoDB and requires no separate queue service.

*Drafted with EGM*
