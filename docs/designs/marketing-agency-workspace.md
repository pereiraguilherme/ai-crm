# Marketing Agency Workspace with MCP

**Author** Guilherme Silva  
**Status** Approved  
**Date** 2026-12-03  
**Source** [Approved concepts brief](../../concepts_brief.md)

## Overview

The workspace helps marketing agencies turn client meetings into briefs and assigned work, produce content, collect customer decisions, and track deliveries. Managers oversee the work, contributors produce and revise it, and customers review the exact versions shared with them. Managers and contributors work in the web app. The first release also offers access through the Model Context Protocol (MCP) if the end-to-end Codex integration passes validation.

## The Problem

A change communicated in a meeting can affect a brief, an assignment, or a content draft. When those records are updated separately, contributors can lose track of which instructions apply, customers can review the wrong version, and managers can have trouble seeing where work is late. Agent access adds another place where a change can be made. The agency needs consistent permissions and an audit history across the app and MCP.

## Goals

- Let managers enter or update a client brief in the web app, create or update assignments, and set due dates. When MCP validation passes, managers can also use a connected agent to turn a transcript into a brief and save it. An update to the shared brief changes assigned work only when a manager updates the task.
- Give staff separate Task and Content Kanban boards. Customer tasks identify the client directly, internal tasks can stand alone, and task cards can link to related content. Contributors can edit assigned task content and status, relevant visual identity data, and linked creative work. Managers control assignments and deadlines.
- Let managers share one or several pieces through a link valid for 10 minutes. The customer page shows the exact submitted versions as feed posts, carousels, Reels, or Stories using supported images and videos, including Drive-backed media. The accepted file formats are JPEG, PNG, WebP, MP4, and MOV. Preserve the intended aspect ratio and carousel order. Managers choose what to include when replacing a link, and the earlier link expires immediately. Keep prepared previews for up to 15 minutes before sharing and retain them while an active link needs them. Delete unneeded copies through background cleanup.
- Record approval or a request for changes separately for each piece. Generating a link moves selected pieces to In Review. A customer decision moves each piece to Approved or Changes Requested. Each piece sent back creates one follow-up task for the manager who generated the link.
- Give managers an executive dashboard for task progress and customer deliveries. Require managers to create each content card and set a separate approval deadline and publishing deadline before contributors start work. Customer approval completes the review milestone. Managers record publication manually, and the recorded time feeds the dashboard.
- Apply agency and role permissions consistently in the app and through authenticated MCP when enabled. Authorized changes take effect immediately with an audit record. Give each agency its own tenant and each staff account one agency in the first release.

## Non-Goals

- Multi-contributor editing of the same piece, staff accounts that span agencies, and agency-specific layouts or branding.
- Standalone team chat, structured onboarding, advanced reporting, training and document hubs, and gamification. Task comments support discussion within assignments.
- Building an identity provider that ships with the platform. That is a future release feature.
- Automated Instagram and Facebook publishing, Google Calendar integration, and built-in transcript processing. Drive is the first integration. Social publishing follows it.

## Open Questions

- Validate Auth0 web sign-in independently of Codex sign-in and delegated token exchange. Working web sign-in is required for release. If Codex sign-in or exchange fails validation, ship web-only and defer MCP.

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
- **Go service.** One application owns tenant access, client records, briefs, tasks, content, reviews, audit, and reporting. Staff API operations cover client and brand updates, brief revisions, task assignment and edits, content drafts and submissions, review preparation and sharing, and manual publication. Customer operations load the review, stream media for submitted versions included in a valid link, and record one decision for a piece in the link. Reporting reads operational records and links counts back to the records they represent. Display dashboard dates, deadlines, and publication times in the signed-in staff member's local time zone. Use the browser time zone in the first release. When setting a task due date, approval deadline, or publication deadline, managers enter both the date and time in their local time zone. Go stores deadlines and event timestamps as UTC instants. A completion at the exact deadline counts as on time. Resolve local date filter boundaries using the viewer's time zone and share the resulting bounds between summary counts and drill-downs. Timeliness compares the same stored instants for every viewer.
- **Python MCP service.** Expose a hosted HTTPS endpoint that uses Streamable HTTP. Provide staff tools for reading and updating clients, briefs, tasks, and creative work within each role’s permissions. Codex opens browser sign-in through the identity provider. Python checks the token issued for MCP. Python uses Auth0 token exchange to obtain a delegated access token intended for the Go API. The token identifies the staff user and the MCP service acting on their behalf. Go checks the token issuer, audience, expiry, and delegation, then resolves the user's current tenant and role and applies record-level checks. Validate that the Auth0 tenant supports this flow. [Auth0 delegated token exchange guidance](https://auth0.com/blog/securing-ai-agents-with-auth0-cimd-token-exchange/)
- **Preview worker.** Fetch files from the agency's single connected Google Workspace Shared drive, verify source identity, prepare playable previews, and track readiness before sharing. The worker claims preview and cleanup jobs from MongoDB using time-limited leases. Expired leases let another attempt recover work after a crash. Failed attempts are retried with backoff, and repeated cleanup attempts safely handle already-deleted objects. Object storage holds temporary media. MongoDB holds references and state. Run the worker as a separate Go process from the same repository and deploy it as its own Compose service. Deploy a private object store alongside the app in both local Compose and the first-release deployment. Keep object access internal to Go and the worker. Use SeaweedFS through its S3-compatible API. Start with its single-node container for local Compose. Keep its S3, admin, and WebDAV endpoints off the public network. [SeaweedFS quick start](https://github.com/seaweedfs/seaweedfs#quick-start)

### Data and authorization

| Record | Responsibility |
| --- | --- |
| Agency, user, membership | One tenant per agency and one agency per staff account. Membership determines staff role and tenant. |
| Client and visual identity | Client details and brand data. Contributor access follows their assigned work. |
| Brief and brief revision | Current brief and saved revisions. A task retains its own instructions and the brief revision used by the manager. |
| Task and comment | Work instructions, assignee, due date, status, client when applicable, and optional content links. Comments carry author and time. A linked content piece must belong to the task’s client and tenant. |
| Content piece and version | A manager creates the piece with required approval and publishing deadlines. On creation and any deadline edit, Go rejects a publishing deadline earlier than the approval deadline. Both deadlines may be the same instant. After the piece is linked to an assigned task, the contributor can edit its creative fields and submit versions. The piece can store a recorded publication time. A submitted version preserves the caption, layout, ordered media references, and source version identifiers. |
| Review and decision | The review records its creator, exact selected versions, activation, and expiry. Decisions identify the reviewed piece and version. |
| Agency Drive connection | Stores one Google Workspace Shared drive ID per tenant and a reference to its connection credentials. A Workspace administrator grants the dedicated worker identity read access to the configured Shared drive. The worker uses its own credentials, independent of staff sign-in. Go and the worker check that every submitted file belongs to the tenant's configured Shared drive. |
| Background job | Tracks preview and cleanup work, readiness time, lease owner and expiry, attempt count, and retry status. Only the current lease holder can complete the job. |
| Audit entry | Actor, tenant, time, entry point, affected record, and changed fields. A customer action refers to the review link record without storing its secret. |

Managers control assignments, deadlines, briefs, and approval links. Contributors can read and edit tasks currently assigned to them, the visual identity of clients referenced by those tasks, and creative work linked to those tasks. Reassignment immediately removes the task from the previous contributor's backlog and ends their ability to open or edit it through the app or MCP. Their access to the client visual identity and linked content continues only where another current assignment grants that access. Customers gain access only to the versions in a valid link. Tenant and record checks apply to reads as well as writes.

### Writes, conflicts, and expiry

- Save an authorized edit and its audit entry in one MongoDB transaction. Use record versions when edits could overwrite each other and a stable request key for operations that may be retried, such as creating tasks from a transcript.
- Allow multiple live review links with disjoint sets of content pieces. Block generation of the entire link if any selected piece belongs to another live link, even if the new selection uses a different version of that piece. Return the conflicting pieces so the manager can adjust the selection.
- Activate a replacement review, invalidate its predecessor, and move selected content to In Review in one transaction. Pieces on the predecessor are eligible for the replacement. An undecided piece omitted from the replacement stays In Review and is eligible for a new link. Serialize activation, replacement, and decisions so concurrent requests preserve the one-live-link rule. The old review stops accepting new decisions immediately. Expiry and replacement also block new media requests.
- Save each customer decision and its content transition together. For a request for changes, save one follow-up task in that transaction. Assign it to the review link creator and store the client's reference, the customer's feedback, the content piece, the exact reviewed version, and the review decision ID. Retain that context after preview deletion or resubmission. Use a unique key on the review and piece. While the link is live, repeating the same decision and feedback returns the existing result. A different decision or feedback for the same piece returns a conflict. Decision and replacement writes contend on the same review record. If the decision commits first, it remains in history. If replacement commits first, the old link cannot accept the decision or create a task.
- Managers can manually move content cards in their agency. Contributors can manually move cards linked to their currently assigned tasks. Both roles can move eligible cards to any Content board column, including Draft, In Review, Changes Requested, Approved, Scheduled, and Published. Audit manual stage changes. Generating a review link still moves the selected pieces to In Review. A manual move leaves a live review eligible for a decision. When the customer submits a valid decision, move the card to Approved or Changes Requested regardless of its current column. Dashboard milestones use recorded customer decisions and publication timestamps as their evidence.
- The most recently shared version governs the review milestone. Sharing a newer version reopens the milestone until the customer approves that version. A request for changes leaves the milestone open. Prior approvals remain in the history of the versions reviewed. Manual publication records the actual time for the dashboard and leaves the card in its current column.
- Preserve open review links and submitted records across deployments. Log request identifiers, failed operations, and cleanup status while keeping review secrets and meeting text out of operational logs.

## Drive Preview Delivery

The first release streams previews through Go from private, temporary object storage. A background worker reads the selected Drive files, verifies that they match the submitted version, creates browser-playable previews as needed, and makes the review ready to share. Accept source media files up to 500 MB each (500,000,000 bytes) and up to 2,500 MB total (2,500,000,000 bytes) across the versions selected for one review link. Enforce the total during preparation, including for replacement links, and report when the manager needs to remove or replace media before sharing. Check the size before downloading when available and stop reading if the stream exceeds the limit. Show preparation status per piece and identify the failed file. Let the manager remove only the affected piece from the pending selection and share the remaining pieces once their previews are ready and within the size limits. Share and move to In Review only the pieces in the final selection. Start a 15-minute preparation window when all previews are ready. The manager can share during that window. Sharing starts the separate 10-minute customer window. If preparation expires before sharing, queue cleanup and prepare the previews again when the manager retries. Go checks whether the link is active for each new media request. Expiry or replacement blocks new access immediately. Activation and cleanup use conditional MongoDB writes on the same preview records. Activation can attach only ready, unexpired previews that have not been claimed for deletion. Cleanup claims a preview only when no unexpired preparation or active link needs it. Once claimed, deletion can be retried safely. Track uploads under their job attempt so that a worker crash or lost lease leaves objects discoverable for cleanup. Use a storage lifecycle rule as a fallback for abandoned files. Media already downloaded to a device cannot be recalled. [Google Drive download documentation](https://developers.google.com/workspace/drive/api/guides/manage-downloads)

The first-release load assumption is one simultaneous customer reviewer. Start with one video conversion per worker and configurable caps of four concurrent media responses per review and eight per Go API instance. A browser can fetch several assets or video ranges for the same review. When the cap is reached, return a retryable media response and keep staff and customer decision endpoints outside the streaming cap. Verify playback, seeking, and decision submission while media responses are active.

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
| 3 | `backend/internal/media/drive.go` | Read media from the agency's connected Shared drive and verify it matches the submitted source. Reject My Drive files and files from any other Shared drive, including cross-tenant references. Surface changed or unavailable files before sharing. If the worker loses access, keep the review unshared and tell the manager that the Drive connection needs attention. |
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
- Use a manager and a contributor in one agency and a staff user in another. Confirm equivalent app and MCP behavior, including denied cross-tenant reads and manager-only due date changes. Reassign a task and verify it disappears from the previous contributor's backlog on the next fetch. Verify that direct reads and writes are denied immediately and that access to linked content and visual identity survives only through another current assignment.
- Run a real Codex sign-in and create tasks from a transcript. Retry the request and verify that each task and audit entry appears once.
- Share several pieces, play and seek video, approve one piece, and request changes to another. Verify separate content stages and one manager follow-up per piece sent back. Replace the link and verify that an open old page cannot request more media or submit decisions.
- Move a card manually through every Content board column and verify that each move is audited. While a review is live, move a selected card out of In Review, then submit a valid customer decision and verify that it sets the column. Verify that a contributor can move linked content to Scheduled or Published, and that Go denies the same move on content outside their current assignments. Verify that the dashboard uses customer approvals and manager-recorded publication times for milestone completion.
- Verify that a source file at the 500 MB limit passes the size check and that a larger file is rejected, including when the reported size is missing or inaccurate. Verify that a review totaling 2,500 MB passes the aggregate size check and that a review exceeding it stays unshared even when each file is under 500 MB. Fail preparation for one of several pieces, remove that piece, and verify that the link includes only the remaining pieces.
- Let a prepared review sit unshared for 15 minutes and verify it must be prepared again before sharing. Race cleanup against activation and verify that cleanup cannot delete a preview an active link needs. Let a shared review expire and verify customer access stops immediately. Confirm temporary objects are deleted from SeaweedFS and decision history remains. Verify that browser clients cannot reach the object store directly. Verify the dashboard against known approval and manual publication timestamps. Use two staff browsers in different time zones and verify that displayed times and local date filter boundaries follow each viewer, while the same deadline and completion instant yield the same on-time result. Verify that Go rejects content creation without both deadlines or by a contributor. Verify that a publishing deadline earlier than the approval deadline is rejected on creation and edit, and that equal deadlines are accepted. Verify that a contributor with a current linked assignment can edit the manager-created draft. Verify that completion at the deadline counts as on time and completion after it counts as late.

### Remaining design contracts

- Specify staff HTTP routes and MCP tool inputs and outputs, editable fields by role, and persistence constraints and transaction boundaries. Complete these before building the app, Go, and MCP in parallel.
- Validate the initial worker and streaming limits with a full-sized review. Revisit CDN delivery if media traffic measurably degrades staff API or customer decision latency despite bounded streaming.
- Define the evidence used to verify Drive source versions and the exact local bootstrap and test commands.

### Customer review session

The shared URL contains a public review ID in the path and the secret in the fragment. React posts the secret once per browser session to a same-origin exchange endpoint. Go verifies the stored secret digest and the active review, then issues an opaque review-session cookie with Secure, HttpOnly, and SameSite=Strict attributes, scoped to that review's API path. Its expiration cannot exceed the approval link's expiration. React removes the fragment after the exchange succeeds. Reloading uses the cookie while it remains valid.

Place review data, decisions, and media beneath the same review-specific API path. Go checks the session, the active review, and the requested piece or media on each request. Replacing or expiring the link rejects all subsequent requests using its sessions. Require the app origin on state-changing requests. Keep secrets, cookies, and exchange bodies out of logs and serve review and media responses with private, no-store caching. Verify that media playback works after exchange and that a browser with an existing cookie loses access when its link is replaced.

### Dashboard date filters

Provide two date modes. **Due in period** is the default and matches the task due time or the approval or publishing deadline for the selected metric. **Completed in period** matches the task completion time, qualifying customer approval time, or manager-recorded publication time. A record without the timestamp for the selected mode does not match that date filter. With no date filter, show records according to the selected status and client filters.

Interpret the start and end dates in the viewer's local time zone. Use an inclusive start and an exclusive start-of-day boundary after the end date. Reuse the same tenant, client, status, and date predicates for counts and drill-downs. Test both modes with a piece due in one period and approved in another.

### Release validation

- Validate Auth0 web sign-in first. Run the Codex compatibility check before building provider-specific MCP integration. A Codex sign-in, token exchange, authorization, or audit-attribution failure defers MCP and does not block the web release. In a web-only deployment, omit the MCP service and its dedicated OAuth configuration. Managers enter briefs and assign tasks in React. Customer review links work as designed. Configure the MCP client registration approach and an access token for the MCP endpoint. Sign in to React and Codex with the same staff account, then verify that Go resolves the same membership and records that actor on an MCP write. Verify that Auth0 token exchange preserves user and service identity and that Go rejects a token intended for MCP when presented directly to the API. [Auth0 MCP client registration guidance](https://auth0.com/blog/registering-mcp-clients-with-cimd-in-auth0/)

### Roadmap

- Evaluate a dedicated queue for preview and cleanup jobs as workload grows. The first release stores jobs in MongoDB and requires no separate queue service.

*Drafted with EGM*
