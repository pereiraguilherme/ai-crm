# EGM Stage 8

## Zoom Out

## EGM Stage 8 · Mode REVIEW

I reviewed all 193 lines of the approved design, including the implementation plan, against the Zoom-Out Standard and the Stage 5–7 reports. All eight required reads were available. This was a direct, read-only review because the session lacked a fresh-context subagent. No files were edited.

The design addresses the coordination problem through a shared Go write path, stable task instructions, and version-specific reviews. The approved design adds explicit media formats, aspect ratio, and carousel order to the draft. Those requirements match the concepts brief. The lifecycle issues raised in earlier reviews remain open. The workspace contains only design and review documents, so the reuse search found no local implementation components.

### Blockers

1. **Define which review governs each piece.** Lines 72–85 and 135–137 attach decisions to versions but apply board transitions and dashboard milestones to the piece. Overlapping links, a replacement that omits a piece, or a newer submission can leave a card stranded in In Review or let an older approval complete the current milestone. Define one governing review and version per piece, specify when that authority changes, and serialize decisions with replacement against it. Manual moves should have an explicit effect on decision eligibility and should never count as approval evidence. Verify subset replacement, a decision racing replacement, and approval followed by resubmission. [Review records](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:72) · [Transitions](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:82) · [Dashboard query](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:137)

2. **Choose a tenant-scoped Drive access model.** Lines 62, 90, 132, and 174 require authorized Drive reads but leave credential ownership and the tenant boundary implicit. The core sharing journey can fail on private files, and a broadly privileged worker could fetch files outside the submitting agency’s scope. Define whose credentials the worker uses, which sources a tenant may submit, and how the worker verifies the fetched media against the submitted version. Verify a private agency file, a denied cross-agency reference, and a source that changed after submission. [Preview worker](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:62) · [Drive adapter](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:132)

### Major

3. **Give prepared previews a bounded lifetime before sharing.** Line 20 protects only copies needed by an active link, while lines 90 and 134 require previews to be stored before activation. Cleanup can delete a ready preview before sharing or leave abandoned objects behind. Define a short preparation window, transfer retention to the active review on activation, and coordinate activation with cleanup. Customer access still ends at expiry or replacement. [Retention goal](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:20) · [Preview delivery](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:90)

4. **Put the MCP identity proof first in the implementation order.** Lines 34 and 187 make provider validation a prerequisite, but lines 61 and 140 prescribe Auth0 and the ordered plan builds the Go authorization layer before the MCP integration. A late compatibility failure could force changes to that interface. Keep Auth0 conditional and make the first implementation milestone prove web and Codex sign-in, delegated Go API access, and an audited write attributed to the same staff membership. [Open question](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:34) · [MCP plan](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:140) · [Validation gate](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:187)

5. **Carry feedback and version context into follow-up tasks.** Lines 71, 83, and 135 guarantee task creation and assignment but omit the feedback and exact reviewed version required by the brief. After resubmission, the manager may have to reconstruct what the customer saw and requested. Persist the feedback and an immutable reference to the reviewed version or decision in the same transaction that creates the task. [Task record](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:71) · [Decision transaction](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:83) · [Concepts brief](/home/guilh/ai-crm/concepts_brief.md:18)

6. **Define contributor access through current assignments.** Lines 69–77 and 124–129 leave “relevant” visual identity and “linked” creative work open to interpretation. Contributors could retain access after reassignment or unlinking. State which current assignment grants each read or write, when that grant ends, and which rule Go applies across both entry points. [Authorization model](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:69) · [Access implementation](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:124)

7. **Bound first-release media work and move worker mechanics into the implementation plan.** Lines 62 and 74 put lease fields, backoff, container topology, and storage endpoints in the architecture, while lines 92–93 leave conversion and streaming capacity open. Concurrent video work can delay staff operations and consume part of the customer’s review window. Keep durable preparation, readiness, and cleanup in the architecture. Put lease and deployment mechanics in the detailed plan, set initial limits for conversion and streaming, and use measured staff API degradation as the trigger to revisit CDN delivery. [Worker architecture](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:62) · [Delivery trade-off](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:92)

### Nits

- **Line 6.** The source link resolves inside `docs/designs/` and prevents readers from following the approved requirements. Change it to `../../concepts_brief.md`. [Source link](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:6)
- **Lines 115 and 154–174.** State that the plan starts from a workspace containing design documents, and place identity configuration and seed mapping before the first authenticated dashboard step. A fresh-checkout reader can then tell what needs building and when staff sign-in should work. [Implementation baseline](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:115) · [Local workflow](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:154)

No false compromise detected.
