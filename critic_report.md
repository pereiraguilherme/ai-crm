# EGM Stage 7

## Design Critic

## EGM Stage 7 · Mode REVIEW

Reviewed lines 1–112 of [marketing-agency-workspace.md](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:1) against the feature-spec standard. **Missing required reads: none.** All five were available. This is a direct, read-only design-critic review. The session lacked the fresh-context subagent required for an isolated EGM Goldfish review. No files were edited.

### Blockers

1. **Link replacement and customer decisions lack a shared concurrency rule.** [Lines 73, 82–83](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:73). The uniqueness key prevents duplicate decisions within a link. The spec leaves open which links can cover the same piece and how a decision racing with replacement is ordered. An old link could change the board stage or create a follow-up after a replacement takes effect. **Fix:** Define the replacement scope and whether a piece can belong to multiple active links. Order decision acceptance and invalidation through a shared transactional guard, and specify the outcome when either operation wins.

2. **The dashboard has no rule for which version’s approval completes the milestone.** [Lines 72–73, 84–85](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:84). Decisions identify a submitted version, while deadlines and publication time belong to the piece. If v1 is approved and v2 is later shared or sent back, the dashboard could keep counting v1’s approval and hide an overdue review. **Fix:** Define which version supplies approval evidence for each delivery, when a new review reopens the milestone, and how historical approvals remain visible.

### Major

3. **Preview readiness and cleanup have conflicting retention rules.** [Lines 20, 62, 74, 90](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:90). Previews must exist before activation, while the retention rule only protects copies needed by an active link. Cleanup can race with activation or replacement and leave a valid review with missing media. **Fix:** Define a bounded retention window for ready previews, protect objects through activation and replacement, and require cleanup to confirm an object cannot be referenced before deleting it.

4. **Drive authorization and source verification are underspecified.** [Lines 62, 72, 90](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:62). The worker is told to fetch authorized files and verify source identity, but the spec leaves the credential owner, tenant binding, and verification evidence open. A file can become inaccessible or change between submission and preparation, leaving the manager unable to share the exact submitted version. **Fix:** Define the worker’s credential scope, the evidence it checks against the downloaded bytes, and the manager-visible recovery path when access or source verification fails.

5. **The first-release media path has no operating limits.** [Lines 62, 90–93, 109–111](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:92). The design acknowledges that streaming competes with staff API traffic, but gives no bounds for media size, conversion concurrency, review size, or concurrent streams. A burst of video work could slow staff operations and consume a meaningful part of the 10-minute customer window. **Fix:** Set initial limits, define how media work is isolated or throttled, and identify a measurable threshold for revisiting Go streaming.

6. **Follow-up tasks omit required feedback and version context.** [Lines 71–73, 83](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:83). The concepts brief requires the task to contain the piece’s feedback and reference the exact version reviewed. The spec guarantees task creation and assignment, but leaves that payload implicit. The manager could receive a task without enough context to act on it. **Fix:** Require the per-piece feedback and an immutable reference to the reviewed version or decision in the same transaction that creates the task. [Concepts brief](/home/guilh/ai-crm/concepts_brief.md:18)

### Nit

7. **The source link resolves to the wrong directory.** [Line 6](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:6). `./concepts_brief.md` points inside `docs/designs/`, so readers cannot follow it to the approved brief. **Fix:** Use `../../concepts_brief.md`.

No false compromise detected.

## Structural

## EGM Stage 7 · Structural review · Lines 1–112

I read all five required files. Fresh-context delegation was unavailable, so I performed the structural audit directly. No files were edited.

1. **Major · Lines 88–95 · Risks and mitigations are hard to locate and incomplete.** Drive Preview Delivery identifies Go bandwidth contention, but gives no first-release limit or mitigation. Other safeguards are scattered across the architecture. A reviewer cannot tell what load the release is designed to handle or when to revisit Go streaming. Add a top-level **Risks & Mitigations** section that collects or cross-references the existing safeguards and states the first-release media limits, overload behavior, and threshold for revisiting CDN delivery. [Design spec, line 88](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:88)

2. **Major · Lines 34, 54, and 61 · The Auth0 validation gate is narrower than the proposed architecture.** The open question names web and MCP sign-in, while the Python-to-Go flow also depends on delegated token exchange. Sign-in could pass while authenticated MCP writes remain blocked. Expand the open question to cover both sign-in flows and delegated exchange, with a success condition that Go resolves the same staff membership and attributes the MCP write to that user. [Design spec, line 34](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:34)

3. **Major · Lines 39, 71–73, and 83 · The follow-up task omits two required fields.** The concepts brief requires each task created from a changes request to carry the customer’s feedback and a reference to the exact reviewed version. The spec defines the assignee and deduplication rule, but leaves those fields out of the task contract. A manager could receive a task without enough context to act on it. Add both fields to the task record and the customer-decision transaction. [Design spec, line 71](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:71) · [Concepts brief, line 19](/home/guilh/ai-crm/concepts_brief.md:19)

4. **Nit · Line 6 · The source link is broken.** `./concepts_brief.md` resolves inside `docs/designs/`, while the brief is at the repository root. Use `../../concepts_brief.md` so readers can verify the requirements against their source. [Design spec, line 6](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:6)

5. **Nit · Lines 92–93 and 109–111 · The CDN comparison is split across two sections.** The adjacent bold labels render as one paragraph, and the technical rationale is repeated in Alternatives Considered. Keep the Go streaming design under Drive Preview Delivery and put the CDN trade-off under Alternatives Considered. The concrete authorization and configuration costs there are enough to explain the decision. [Design spec, line 92](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:92)

No false compromise detected.

## Style

## EGM Stage 7 · Style review

Reviewed lines 1–112 of `marketing-agency-workspace.md` in REVIEW mode. All four required reads were available. I applied the Style persona directly because this session has no fresh-context reviewer tool. No files were edited.

### Major

1. **Auth0 reads as selected while compatibility is open — lines 34 and 61.** The open question makes provider selection conditional, but the component description states that Python uses Auth0 token exchange. An implementer could treat that integration as settled before verifying it with the target Codex client. **CALIBRATE:** Describe the delegated token flow as required and Auth0 as the candidate. Make successful web sign-in, Codex sign-in, and delegated Go API access the acceptance criteria for selecting it. [Open question](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:34) · [MCP service](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:61)

2. **Preview retention conflates access with storage — lines 20 and 90.** “Keep private media copies only while an active link needs them” excludes both copies prepared before sharing and copies awaiting cleanup after expiry. That wording gives implementers conflicting retention rules. **CALIBRATE:** State that copies may exist during preparation, customer access ends at expiry or replacement, and asynchronous cleanup deletes copies once no pending preparation or active review needs them. [Goals](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:20) · [Drive preview delivery](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:90)

3. **The follow-up task loses the context needed for revisions — lines 71 and 83.** The design specifies the assignee and retry behavior but omits the brief’s requirement to include the customer’s feedback and a reference to the exact reviewed version. The manager could receive a task that leaves them to reconstruct what the customer saw and requested. **Fix:** Specify both fields in the transaction that creates the follow-up task. [Task record](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:71) · [Decision transaction](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:83) · [Concepts brief](/home/guilh/ai-crm/concepts_brief.md:18)

4. **Manual column moves leave the next customer decision ambiguous — lines 83–85.** The design permits staff to move a card out of In Review while a link is active, and it also says customer decisions trigger automatic transitions. It leaves open whether the next customer decision overrides the manual column and whether that decision depends on the card still being In Review. Implementations could handle the same valid review differently. **Fix:** Define decision eligibility and the resulting column for an active review whose card was moved manually. Use “customer approval” at line 85 to distinguish the dashboard milestone from a manual move to Approved. [Content transitions](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:83)

### Nit

5. **The source link resolves to a missing file — line 6.** Readers following it cannot reach the concepts brief. **Fix:** Change `./concepts_brief.md` to `../../concepts_brief.md`, which resolves to the required background file. [Source link](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:6)

6. **“Approved-to-view media” blurs access and approval — line 60.** The phrase can suggest that the customer must approve a piece before seeing its media. **Fix:** Use “stream media for the submitted versions included in a valid review link.” [Go service](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:60)

7. **The CDN alternative repeats the delivery section and leaves the trigger vague — lines 92–93 and 111.** “If media traffic warrants it” gives maintainers no basis for reopening the decision. **Fix:** Keep the delivery mechanics in the Drive section. In Alternatives Considered, record the first-release choice and name the observation that would prompt reconsideration, such as preview traffic degrading staff API latency. [Delivery options](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:92) · [CDN alternative](/home/guilh/ai-crm/docs/designs/marketing-agency-workspace.md:111)

No false compromise detected.
