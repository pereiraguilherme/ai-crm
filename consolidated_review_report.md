# Consolidated EGM review

**Target** [Marketing Agency Workspace](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md)  
**Verdict** Resolve the blockers before committing to implementation. The selected stack can remain in place.

## Blockers

1. **Define which review owns each piece.** Specify overlapping review eligibility, what happens to undecided pieces omitted from a replacement, and which version supplies dashboard approval evidence. Serialize replacement and decision acceptance so an invalidated link cannot update a card or create follow-up work. Define how a valid decision interacts with a manual move. Verify concurrent replacement and decisions, a reduced replacement selection, and a new submission after approval.
2. **Choose the Google Drive access model.** Specify whose credential the worker uses, how it is bound to the agency and file selection, and how downloaded media is checked against the submitted version. Define recovery when a file changes or becomes unavailable, and verify private-file access and cross-tenant denial.
3. **Define preview ownership and cleanup.** Give prepared objects a bounded pre-share lifetime. Specify how activation protects them, how cleanup claims objects, and how failed uploads, lease expiry, retry, and cleanup races recover. Keep customer access cutoff immediate and run deletion separately. Verify that abandoned preparations are removed and that cleanup cannot delete media needed by an active link.
4. **Prove Auth0 delegation before building against it.** Run the web and Codex browser sign-ins and token exchange early. Verify the Go token's audience, user and service identity, scoped authorization, and audit attribution. Record the configuration and what to do if the target Auth0 tenant or Codex client cannot complete the flow.

## Major findings

5. **Specify the follow-up payload.** Store the feedback and an immutable reviewed-version or decision reference in the same transaction as the follow-up. Verify the metadata survives preview deletion and resubmission.
6. **Document staff and customer authorization contracts.** Give each staff operation an explicit role and record relationship, including when contributor access ends after reassignment or unlinking. Specify how customer link credentials reach the page, API, and media requests without appearing in operational logs.
7. **Bound media workload and define release checks.** Set initial file, batch, conversion, storage, and streaming limits. Measure staff and customer decision latency during playback. Record the condition that would justify revisiting CDN delivery.
8. **Make the implementation and local demo reproducible.** Describe the greenfield baseline, exact bootstrap and credential prerequisites, provider configuration, API and tool contracts, verification commands, and failure-path tests.

9. **Define dashboard filters and deadline boundaries.** Set the reporting unit, time zone, deadline equality rule, missing-deadline handling, and date field per filter. Share the same predicates between counts and drill-downs.
10. **Make the operation contracts a prerequisite for parallel implementation.** The readiness reviewers treat this as a blocker for building UI, MCP, and API in parallel. Specify routes and tool schemas, errors, MongoDB field types and compound indexes, version predicates, retry keys and replay behavior, and transaction boundaries.

## Nits

11. Fix the source brief link to resolve from the design folder. Consolidate the repeated CDN comparison and dashboard verification. Clarify that a valid link grants access to included media.

## Traceability matrix

The stage reports contain the original findings and design line references. Numbers below are the consolidated actions above.

| Stage and lens | Actions |
| --- | --- |
| [5 · Zoom Out and Inventive Catalyst](./zoom_out_report.md) | 1–5, 7, 11 |
| [6 · Comprehension](./comprehension_report.md) | 1, 3, 6, 8, 9 |
| [7 · Design Critic, Structural, and Style](./critic_report.md) | 1–5, 7, 11 |
| [8 · Intermediate Zoom Out](./intermediate_zoom_out_report.md) | 1–8, 11 |
| [9 · Implementation Readiness, Codebase Details, and Style](./implementation_readiness_report.md) | 1–10, 11 |

The review used the three workspace documents as its baseline. The comprehension stage read the approved design alone. External references were outside the reading list. The reviewers were dispatched directly into separate contexts. No review stage modified the approved design or ran the application.

