# First-release pull request sequence

Each PR builds on the previous one. The implementation author hands off the diff and test commands to an independent reviewer. The reviewer runs the relevant checks, reports findings with file references, and verifies any fixes before the next task begins. Open one PR per row.

| PR | Deliverable | Verification |
| --- | --- | --- |
| 1 | Delivery sequence and web identity contract | Check design references, scope, and acceptance criteria |
| 2 | Compose and Makefile foundation, React sign-in, Go membership lookup, and MongoDB bootstrap | Compose readiness, repeatable seed, membership scoping, and real Auth0 sign-in when configured |
| 3 | Clients, brief revisions, tasks, and audit transactions | Manager and contributor journeys, reassignment, denied cross-tenant reads and writes, and write retries |
| 4 | Content drafts, immutable submissions with Drive source version identifiers, deadlines, and separate Kanban boards | Workflow and permission tests, including deadline ordering and task-to-content access |
| 5 | Drive ingestion, leased preview worker, and private SeaweedFS storage | Verify submitted Drive source version identifiers, tenant scope, media limits, lease recovery, and cleanup |
| 6 | Customer review links, preview streaming, and per-piece decisions | Expiry, replacement, concurrent decisions, seeking, and manager follow-ups |
| 7 | Manager dashboard and full local demo | Date modes, local time zones, milestone reporting, and end-to-end web flow |
| 8 | Conditional Python MCP service and tools | Codex sign-in and token exchange, role parity, and audit attribution |

Draft each feature contract in its PR before wiring its clients. After PR 2, validate Auth0 web sign-in, then run a separate Codex compatibility checkpoint using a minimal test endpoint before provider-specific MCP implementation. The checkpoint requires Codex browser sign-in, token exchange for the Go audience, Go authorization, and audit attribution to the same staff membership as the web app. Record pass or fail before starting PR 8. If Codex validation fails, defer PR 8 and proceed with the web release path. Keep the checkpoint evidence with the relevant PR notes.

[Approved design](../designs/marketing-agency-workspace.md)
